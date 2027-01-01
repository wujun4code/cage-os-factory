package firewall

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

type State string

const (
	StateClosed   State = "closed"
	StateLocal    State = "local"
	StateUpstream State = "upstream"
)

// Options configures nftables rule generation.
type Options struct {
	State          State
	AllowSSH       bool
	SSHPort        int
	ProxyUser      string
	RedirPort      int
	GatewayIP      string
	MgmtBlockIP    string
	MgmtBlockPort  int
	MgmtBlockPorts []int
	AllowDNSServer string
	// AllowProbe lets cage-netd's own marked probe sockets (root + ProbeMark) reach the upstream
	// router, so the behavioral probe tests the router instead of this VM's own drop rules.
	AllowProbe bool
}

// ProbeMark is the SO_MARK carried only by cage-netd upstream probe sockets. Setting it requires
// CAP_NET_ADMIN, and the matching rules additionally require UID 0.
const ProbeMark = 0x1c0

// proxyConnMark (conntrack mark) tags connections opened by the local Mihomo user. Sockets lose their
// owner once closed, so their last packets are recognised by this mark instead of by UID.
const proxyConnMark = 0x1c2

const privateRanges = "{ 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 }"

// Executor runs nft commands; mocked in unit tests.
type Executor interface {
	ApplyRuleset(ctx context.Context, ruleset string) error
	ListTable(ctx context.Context, table string) (string, error)
}

type SystemExecutor struct{}

func (SystemExecutor) ApplyRuleset(ctx context.Context, ruleset string) error {
	cmd := exec.CommandContext(ctx, "nft", "-f", "-")
	cmd.Stdin = strings.NewReader(ruleset)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("nft apply failed: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func (SystemExecutor) ListTable(ctx context.Context, table string) (string, error) {
	cmd := exec.CommandContext(ctx, "nft", "list", "table", "inet", table)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("nft list table inet %s: %w: %s", table, err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

const TableName = "cage_egress"

// BuildRuleset renders an atomic nftables ruleset for the given Cage firewall state.
// Fail-Closed principle: default output/forward policy is ALWAYS drop in closed & local modes,
// IPv6/ICMP/QUIC/RFC1918 lateral probing are strictly dropped in all states.
func BuildRuleset(opts Options) string {
	if opts.SSHPort <= 0 {
		opts.SSHPort = 22
	}
	if opts.RedirPort <= 0 {
		opts.RedirPort = 7892
	}
	if opts.ProxyUser == "" {
		opts.ProxyUser = "cage-proxy"
	}
	mgmtBlockIP := strings.TrimSpace(opts.MgmtBlockIP)
	if mgmtBlockIP == "" {
		mgmtBlockIP = strings.TrimSpace(opts.GatewayIP)
	}
	mgmtPorts := normalizePorts(opts.MgmtBlockPorts, opts.MgmtBlockPort)

	var b strings.Builder
	b.WriteString(fmt.Sprintf("table inet %s\n", TableName))
	b.WriteString(fmt.Sprintf("delete table inet %s\n", TableName))
	b.WriteString(fmt.Sprintf("table inet %s {\n", TableName))

	// Input chain: loopback, established/related, inbound SSH only.
	b.WriteString("  chain input {\n")
	b.WriteString("    type filter hook input priority 0; policy drop;\n")
	b.WriteString("    iifname \"lo\" accept\n")
	b.WriteString("    ct state established,related accept\n")
	b.WriteString("    ip protocol icmp icmp type { destination-unreachable, time-exceeded } accept\n")
	b.WriteString("    udp sport 67 udp dport 68 accept\n")
	if opts.AllowSSH {
		b.WriteString(fmt.Sprintf("    tcp dport %d ct state new,established accept\n", opts.SSHPort))
	}
	b.WriteString("  }\n\n")

	// Forward chain: always drop (VM never routes).
	b.WriteString("  chain forward {\n")
	b.WriteString("    type filter hook forward priority 0; policy drop;\n")
	b.WriteString("  }\n\n")

	switch opts.State {
	case StateClosed:
		b.WriteString("  chain output {\n")
		b.WriteString("    type filter hook output priority 0; policy drop;\n")
		b.WriteString("    oifname \"lo\" accept\n")
		// Allow DHCP so the VM can obtain a LAN lease while still hard-locked.
		b.WriteString("    udp sport 68 udp dport 67 accept\n")
		// Allow one-way host SSH replies (established/related only) so operator is never locked out.
		if opts.AllowSSH {
			b.WriteString(fmt.Sprintf("    tcp sport %d ct state established,related accept\n", opts.SSHPort))
		}
		// Explicitly drop IPv6, QUIC, ICMP, and everything else (policy drop).
		b.WriteString("    meta nfproto ipv6 drop\n")
		b.WriteString("    udp dport 443 drop\n")
		b.WriteString("    ip protocol icmp drop\n")
		writeProbeAllowRules(&b, opts, mgmtBlockIP, mgmtPorts)
		b.WriteString("  }\n")

	case StateLocal:
		// Local Fallback Cage Mode:
		// - Only the dedicated proxy user (cage-proxy) may initiate external TCP/UDP proxy connections.
		// - All other outbound TCP is transparently redirected to Mihomo redir-port on loopback,
		//   while direct external TCP/UDP/QUIC/IPv6/ICMP/RFC1918 are hard-dropped.
		b.WriteString("  chain output {\n")
		b.WriteString("    type filter hook output priority 0; policy drop;\n")
		b.WriteString("    oifname \"lo\" accept\n")
		// nat_output rewrites the destination to 127.0.0.1, but within the same output hook oifname
		// still names the original NIC, so redirected connections must be matched by address.
		b.WriteString("    ip daddr 127.0.0.0/8 accept\n")
		b.WriteString("    udp sport 68 udp dport 67 accept\n")
		if opts.AllowSSH {
			b.WriteString(fmt.Sprintf("    tcp sport %d ct state established,related accept\n", opts.SSHPort))
		}
		// Hard drop IPv6 & ICMP & QUIC & router mgmt plane & RFC1918 lateral probes.
		b.WriteString("    meta nfproto ipv6 drop\n")
		b.WriteString("    ip protocol icmp drop\n")
		b.WriteString("    udp dport 443 drop\n")
		writeProbeAllowRules(&b, opts, mgmtBlockIP, mgmtPorts)
		writeMgmtDropRules(&b, opts.GatewayIP, mgmtBlockIP, mgmtPorts)
		b.WriteString("    ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } drop\n")
		// Permit ONLY the local Mihomo process (running as cage-proxy) to reach remote proxy servers.
		b.WriteString(fmt.Sprintf("    meta skuid \"%s\" ct mark set %#x accept\n", opts.ProxyUser, proxyConnMark))
		// Established connections pass only if Mihomo opened them. NAT applies to new connections alone, so
		// a connection the agent opened in upstream mode would otherwise keep going straight to the router.
		b.WriteString(fmt.Sprintf("    ct state established,related ct mark %#x accept\n", proxyConnMark))
		b.WriteString("  }\n\n")

		// NAT output redirect for non-proxy-user public TCP traffic -> local Mihomo redir-port
		b.WriteString("  chain nat_output {\n")
		b.WriteString("    type nat hook output priority -100; policy accept;\n")
		b.WriteString("    oifname \"lo\" return\n")
		if opts.AllowProbe {
			b.WriteString(fmt.Sprintf("    meta skuid 0 meta mark %#x return\n", ProbeMark))
		}
		b.WriteString(fmt.Sprintf("    meta skuid \"%s\" return\n", opts.ProxyUser))
		b.WriteString("    ip daddr { 127.0.0.0/8, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } return\n")
		b.WriteString(fmt.Sprintf("    meta l4proto tcp redirect to :%d\n", opts.RedirPort))
		b.WriteString("  }\n")

	case StateUpstream:
		// Upstream ClashForge 1:1 Managed Mode:
		// Local Mihomo & local DoH are stopped; ClashForge gateway performs transparent proxy + DNS.
		// VM still enforces host-level isolation against IPv6, QUIC, ICMP, router mgmt 7777, and RFC1918 lateral probes.
		b.WriteString("  chain output {\n")
		b.WriteString("    type filter hook output priority 0; policy drop;\n")
		b.WriteString("    oifname \"lo\" accept\n")
		b.WriteString("    ct state established,related accept\n")
		b.WriteString("    udp sport 68 udp dport 67 accept\n")
		if opts.AllowSSH {
			b.WriteString(fmt.Sprintf("    tcp sport %d ct state established,related accept\n", opts.SSHPort))
		}
		// Block IPv6, QUIC, ICMP, and router management plane unconditionally.
		b.WriteString("    meta nfproto ipv6 drop\n")
		b.WriteString("    udp dport 443 drop\n")
		b.WriteString("    ip protocol icmp drop\n")
		writeProbeAllowRules(&b, opts, mgmtBlockIP, mgmtPorts)
		writeMgmtDropRules(&b, opts.GatewayIP, mgmtBlockIP, mgmtPorts)
		// Allow DNS strictly to the detected upstream gateway / configured DHCP DNS server on port 53.
		if opts.GatewayIP != "" {
			b.WriteString(fmt.Sprintf("    ip daddr %s udp dport 53 accept\n", opts.GatewayIP))
			b.WriteString(fmt.Sprintf("    ip daddr %s tcp dport 53 accept\n", opts.GatewayIP))
		} else if opts.AllowDNSServer != "" {
			b.WriteString(fmt.Sprintf("    ip daddr %s udp dport 53 accept\n", opts.AllowDNSServer))
			b.WriteString(fmt.Sprintf("    ip daddr %s tcp dport 53 accept\n", opts.AllowDNSServer))
		}
		// Block all other RFC1918 / link-local lateral access (prevents LAN scanning & host probing).
		b.WriteString("    ip daddr { 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16 } drop\n")
		// Allow public TCP traffic to traverse the verified ClashForge default gateway.
		b.WriteString("    meta l4proto tcp accept\n")
		b.WriteString("  }\n")
	}

	b.WriteString("}\n")
	return b.String()
}

func normalizePorts(ports []int, legacyPort int) []int {
	seen := make(map[int]struct{})
	out := make([]int, 0, len(ports)+3)
	add := func(p int) {
		if p <= 0 || p > 65535 {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for _, p := range ports {
		add(p)
	}
	if len(out) == 0 {
		if legacyPort > 0 {
			add(legacyPort)
		} else {
			add(7777)
			add(22)
			add(80)
		}
	} else if legacyPort > 0 {
		add(legacyPort)
	}
	return out
}

func portSetExpr(ports []int) string {
	if len(ports) == 1 {
		return strconv.Itoa(ports[0])
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(p)
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

// writeProbeAllowRules admits only root-owned sockets carrying ProbeMark, and only to what the
// upstream probe needs: router management ports, router DNS, and public HTTP(S) exit checks.
func writeProbeAllowRules(b *strings.Builder, opts Options, mgmtBlockIP string, mgmtPorts []int) {
	if !opts.AllowProbe {
		return
	}
	match := fmt.Sprintf("    meta skuid 0 meta mark %#x", ProbeMark)
	gw := strings.TrimSpace(opts.GatewayIP)
	if gw != "" {
		b.WriteString(fmt.Sprintf("%s ip daddr %s tcp dport %s accept\n", match, gw, portSetExpr(mgmtPorts)))
		b.WriteString(fmt.Sprintf("%s ip daddr %s udp dport 53 accept\n", match, gw))
		b.WriteString(fmt.Sprintf("%s ip daddr %s tcp dport 53 accept\n", match, gw))
	}
	if mgmtBlockIP != "" && mgmtBlockIP != gw {
		b.WriteString(fmt.Sprintf("%s ip daddr %s tcp dport %s accept\n", match, mgmtBlockIP, portSetExpr(mgmtPorts)))
	}
	b.WriteString(fmt.Sprintf("%s ip daddr != %s tcp dport { 80, 443 } accept\n", match, privateRanges))
}

func writeMgmtDropRules(b *strings.Builder, gatewayIP, mgmtBlockIP string, ports []int) {
	if len(ports) == 0 {
		return
	}
	portExpr := portSetExpr(ports)
	emitted := make(map[string]struct{})
	emit := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		if _, ok := emitted[ip]; ok {
			return
		}
		emitted[ip] = struct{}{}
		b.WriteString(fmt.Sprintf("    ip daddr %s tcp dport %s drop\n", ip, portExpr))
	}
	emit(gatewayIP)
	emit(mgmtBlockIP)
}

// Manager wraps Executor to apply and inspect Cage nftables rules.
type Manager struct {
	Exec Executor
}

func NewManager(exec Executor) *Manager {
	if exec == nil {
		exec = SystemExecutor{}
	}
	return &Manager{Exec: exec}
}

func (m *Manager) Apply(ctx context.Context, opts Options) error {
	rules := BuildRuleset(opts)
	return m.Exec.ApplyRuleset(ctx, rules)
}

func (m *Manager) VerifyActive(ctx context.Context) (bool, error) {
	out, err := m.Exec.ListTable(ctx, TableName)
	if err != nil {
		return false, err
	}
	return strings.Contains(out, "policy drop"), nil
}
