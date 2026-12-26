package firewall

import (
	"strings"
	"testing"
)

func TestBuildRuleset_AllStatesFailClosed(t *testing.T) {
	closed := BuildRuleset(Options{State: StateClosed, AllowSSH: true, SSHPort: 22})
	for _, want := range []string{
		"table inet cage_egress",
		"type filter hook output priority 0; policy drop;",
		"tcp sport 22 ct state established,related accept",
		"meta nfproto ipv6 drop",
		"udp dport 443 drop",
		"ip protocol icmp drop",
	} {
		if !strings.Contains(closed, want) {
			t.Errorf("closed ruleset missing %q:\n%s", want, closed)
		}
	}

	local := BuildRuleset(Options{
		State:         StateLocal,
		AllowSSH:      true,
		ProxyUser:     "cage-proxy",
		RedirPort:     7892,
		MgmtBlockIP:   "192.168.10.1",
		MgmtBlockPort: 7777,
	})
	for _, want := range []string{
		`meta skuid "cage-proxy" accept`,
		"meta l4proto tcp redirect to :7892",
		"ip daddr 192.168.10.1 tcp dport 7777 drop",
		"192.168.0.0/16",
		"meta nfproto ipv6 drop",
		"udp dport 443 drop",
	} {
		if !strings.Contains(local, want) {
			t.Errorf("local ruleset missing %q:\n%s", want, local)
		}
	}

	upstream := BuildRuleset(Options{
		State:         StateUpstream,
		AllowSSH:      true,
		GatewayIP:     "192.168.10.1",
		MgmtBlockIP:   "192.168.10.1",
		MgmtBlockPort: 7777,
	})
	for _, want := range []string{
		"ip daddr 192.168.10.1 tcp dport 7777 drop",
		"ip daddr 192.168.10.1 udp dport 53 accept",
		"meta nfproto ipv6 drop",
		"udp dport 443 drop",
		"meta l4proto tcp accept",
	} {
		if !strings.Contains(upstream, want) {
			t.Errorf("upstream ruleset missing %q:\n%s", want, upstream)
		}
	}
}
