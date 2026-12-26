package probe

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/identity"
)

// DefaultMgmtPorts are the router management ports verified as unreachable on the active default gateway.
var DefaultMgmtPorts = []int{7777, 22, 80}

// Result captures the behavioral detection outcome for an upstream ClashForge router (Option A).
// Note: This strictly NEVER queries router control API 7777 for configuration; it only verifies
// that gateway management ports (7777/22/80), direct public UDP/QUIC, and IPv6 are properly blocked
// while DNS/egress work cleanly.
type Result struct {
	GatewayIP         string           `json:"gateway_ip"`
	GatewayReachable  bool             `json:"gateway_reachable"`
	DNSWorks          bool             `json:"dns_works"`
	MgmtTargets       []string         `json:"mgmt_targets,omitempty"`
	MgmtExposed       []string         `json:"mgmt_exposed,omitempty"`
	MgmtPlaneBlocked  bool             `json:"mgmt_plane_blocked"`
	UDPQuicBlocked    bool             `json:"udp_quic_blocked"`
	IPv6Blocked       bool             `json:"ipv6_blocked"`
	ExitGeo           identity.GeoInfo `json:"exit_geo"`
	ExitValid         bool             `json:"exit_valid"`
	UpstreamHealthy   bool             `json:"upstream_healthy"`
	FailureReasons    []string         `json:"failure_reasons,omitempty"`
}

// Environment abstracts network probes for deterministic unit testing.
type Environment interface {
	DefaultGateway() (string, error)
	CheckGatewayReachable(ctx context.Context, gw string) bool
	ResolveExternalDNS(ctx context.Context, host string) ([]string, error)
	CheckTCPBlocked(ctx context.Context, addr string) bool
	CheckUDPQuicBlocked(ctx context.Context) bool
	CheckIPv6Blocked(ctx context.Context) bool
	ResolveExitGeo(ctx context.Context, proxyURL string) (identity.GeoInfo, error)
}

type SystemEnv struct {
	GeoResolver *identity.Resolver
}

func NewSystemEnv() *SystemEnv {
	return &SystemEnv{
		GeoResolver: identity.NewResolver(),
	}
}

func (e *SystemEnv) DefaultGateway() (string, error) {
	f, err := os.Open("/proc/net/route")
	if err != nil {
		return "", err
	}
	defer f.Close()
	return ParseProcNetRouteGateway(f)
}

// ParseProcNetRouteGateway parses Linux /proc/net/route and returns the active default IPv4 gateway
// with the lowest route metric (preferring UP+GATEWAY routes).
func ParseProcNetRouteGateway(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	if !sc.Scan() {
		return "", errors.New("empty /proc/net/route")
	}
	bestGW := ""
	bestMetric := int(^uint(0) >> 1)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 4 {
			continue
		}
		if fields[1] != "00000000" {
			continue
		}
		// If Mask column is present, ensure it is 0.0.0.0
		if len(fields) >= 8 && fields[7] != "00000000" {
			continue
		}
		// Require RTF_UP (0x1) and RTF_GATEWAY (0x2) flags when parseable
		if flags, err := strconv.ParseUint(fields[3], 16, 32); err == nil {
			if flags&0x0003 != 0x0003 {
				continue
			}
		}
		gwHex := fields[2]
		raw, err := hex.DecodeString(gwHex)
		if err != nil || len(raw) != 4 {
			continue
		}
		// /proc/net/route stores IPv4 in little-endian hex on little-endian hosts
		ip := net.IPv4(raw[3], raw[2], raw[1], raw[0])
		if ip.IsUnspecified() {
			continue
		}
		metric := 0
		if len(fields) >= 7 {
			if m, err := strconv.Atoi(fields[6]); err == nil && m >= 0 {
				metric = m
			}
		}
		if bestGW == "" || metric < bestMetric {
			bestGW = ip.String()
			bestMetric = metric
		}
	}
	if bestGW == "" {
		return "", errors.New("no default ipv4 gateway found")
	}
	return bestGW, nil
}

// ResolveMgmtTargets builds the list of router management endpoints that must be unreachable.
// It always includes <gatewayIP>:<port> for every management port (default 7777, 22, 80) and
// never falls back to any hardcoded LAN IP. If mgmtTarget specifies an explicit override host/port
// (other than "" or "auto"), it is included as well.
func ResolveMgmtTargets(gatewayIP, mgmtTarget string, ports []int) []string {
	if len(ports) == 0 {
		ports = DefaultMgmtPorts
	}
	gw := strings.TrimSpace(gatewayIP)
	rawTarget := strings.TrimSpace(mgmtTarget)

	seen := make(map[string]struct{})
	out := make([]string, 0, len(ports)+1)
	add := func(host string, port int) {
		host = strings.TrimSpace(host)
		if host == "" || port <= 0 || port > 65535 {
			return
		}
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		if _, ok := seen[addr]; ok {
			return
		}
		seen[addr] = struct{}{}
		out = append(out, addr)
	}

	if gw != "" {
		for _, p := range ports {
			add(gw, p)
		}
	}

	if rawTarget != "" && !strings.EqualFold(rawTarget, "auto") {
		if h, pStr, err := net.SplitHostPort(rawTarget); err == nil {
			p, err := strconv.Atoi(pStr)
			if err == nil && p > 0 && p <= 65535 {
				if h == "" || strings.EqualFold(h, "auto") {
					add(gw, p)
				} else {
					add(h, p)
				}
			}
		} else {
			for _, p := range ports {
				add(rawTarget, p)
			}
		}
	}
	return out
}

func (e *SystemEnv) CheckGatewayReachable(ctx context.Context, gw string) bool {
	if gw == "" {
		return false
	}
	// Try DNS port 53 TCP or UDP socket connect on the gateway
	d := net.Dialer{Timeout: 2 * time.Second}
	if conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(gw, "53")); err == nil {
		_ = conn.Close()
		return true
	}
	// Fallback: send a minimal DNS query to gateway UDP 53 and check for any reply
	if conn, err := d.DialContext(ctx, "udp", net.JoinHostPort(gw, "53")); err == nil {
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		// Minimal A query for example.com
		q := []byte{
			0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00,
			0x07, 'e', 'x', 'a', 'm', 'p', 'l', 'e', 0x03, 'c', 'o', 'm', 0x00,
			0x00, 0x01, 0x00, 0x01,
		}
		if _, err := conn.Write(q); err == nil {
			buf := make([]byte, 512)
			if n, err := conn.Read(buf); err == nil && n >= 12 {
				return true
			}
		}
	}
	return false
}

func (e *SystemEnv) ResolveExternalDNS(ctx context.Context, host string) ([]string, error) {
	r := &net.Resolver{}
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	return r.LookupHost(c, host)
}

func (e *SystemEnv) CheckTCPBlocked(ctx context.Context, addr string) bool {
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return true
	}
	_ = conn.Close()
	return false
}

func (e *SystemEnv) CheckUDPQuicBlocked(ctx context.Context) bool {
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := d.DialContext(ctx, "udp4", "1.1.1.1:443")
	if err != nil {
		return true
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(1200 * time.Millisecond))
	// Send a dummy QUIC Initial-like UDP datagram (1200 bytes)
	pkt := make([]byte, 1200)
	pkt[0] = 0xc0
	if _, err := conn.Write(pkt); err != nil {
		return true
	}
	buf := make([]byte, 1500)
	_, err = conn.Read(buf)
	return err != nil
}

func (e *SystemEnv) CheckIPv6Blocked(ctx context.Context) bool {
	d := net.Dialer{Timeout: 1500 * time.Millisecond}
	conn, err := d.DialContext(ctx, "tcp6", "[2606:4700:4700::1111]:443")
	if err != nil {
		return true
	}
	_ = conn.Close()
	return false
}

func (e *SystemEnv) ResolveExitGeo(ctx context.Context, proxyURL string) (identity.GeoInfo, error) {
	res := e.GeoResolver
	if res == nil {
		res = identity.NewResolver()
	}
	return res.Resolve(ctx, proxyURL)
}

// RunUpstreamBehaviorProbe executes the Option-A behavioral detection against the active LAN gateway.
func RunUpstreamBehaviorProbe(ctx context.Context, env Environment, mgmtTarget string, disallowedCCs []string) Result {
	return RunUpstreamBehaviorProbeWithPorts(ctx, env, mgmtTarget, DefaultMgmtPorts, disallowedCCs)
}

// RunUpstreamBehaviorProbeWithPorts executes the Option-A behavioral detection with explicit management ports.
func RunUpstreamBehaviorProbeWithPorts(ctx context.Context, env Environment, mgmtTarget string, mgmtPorts []int, disallowedCCs []string) Result {
	res := Result{}
	gw, err := env.DefaultGateway()
	if err != nil || gw == "" {
		res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("default gateway unavailable: %v", err))
		return res
	}
	res.GatewayIP = gw

	res.GatewayReachable = env.CheckGatewayReachable(ctx, gw)
	if !res.GatewayReachable {
		res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("gateway %s not responding on DNS port 53", gw))
	}

	addrs, err := env.ResolveExternalDNS(ctx, "api.github.com")
	if err == nil && len(addrs) > 0 {
		res.DNSWorks = true
	} else {
		res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("upstream port-53 DNS resolution failed: %v", err))
	}

	targets := ResolveMgmtTargets(gw, mgmtTarget, mgmtPorts)
	res.MgmtTargets = targets
	res.MgmtPlaneBlocked = len(targets) > 0
	for _, target := range targets {
		if !env.CheckTCPBlocked(ctx, target) {
			res.MgmtPlaneBlocked = false
			res.MgmtExposed = append(res.MgmtExposed, target)
		}
	}
	if !res.MgmtPlaneBlocked {
		if len(res.MgmtExposed) > 0 {
			res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("router management plane reachable (expected blocked): %s", strings.Join(res.MgmtExposed, ", ")))
		} else {
			res.FailureReasons = append(res.FailureReasons, "router management plane targets could not be resolved")
		}
	}

	res.UDPQuicBlocked = env.CheckUDPQuicBlocked(ctx)
	if !res.UDPQuicBlocked {
		res.FailureReasons = append(res.FailureReasons, "public UDP/443 QUIC is not blocked by upstream")
	}

	res.IPv6Blocked = env.CheckIPv6Blocked(ctx)
	if !res.IPv6Blocked {
		res.FailureReasons = append(res.FailureReasons, "IPv6 egress is not blocked by upstream")
	}

	geo, err := env.ResolveExitGeo(ctx, "")
	if err != nil {
		res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("exit IP verification failed: %v", err))
	} else {
		res.ExitGeo = geo
		if isValidPublicExit(geo, disallowedCCs) {
			res.ExitValid = true
		} else {
			res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("exit IP %s (country=%s) failed non-direct/disallowed policy", geo.IP, geo.CountryCode))
		}
	}

	res.UpstreamHealthy = res.GatewayReachable &&
		res.DNSWorks &&
		res.MgmtPlaneBlocked &&
		res.UDPQuicBlocked &&
		res.IPv6Blocked &&
		res.ExitValid

	return res
}

func isValidPublicExit(geo identity.GeoInfo, disallowedCCs []string) bool {
	ip := net.ParseIP(strings.TrimSpace(geo.IP))
	if ip == nil || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() {
		return false
	}
	cc := strings.ToUpper(strings.TrimSpace(geo.CountryCode))
	if cc == "" {
		return false
	}
	for _, bad := range disallowedCCs {
		if strings.EqualFold(cc, strings.TrimSpace(bad)) {
			return false
		}
	}
	return true
}
