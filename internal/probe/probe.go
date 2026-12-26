package probe

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/identity"
)

// Result captures the behavioral detection outcome for an upstream ClashForge router (Option A).
// Note: This strictly NEVER queries router control API 7777 for configuration; it only verifies
// that port 7777, direct public UDP/QUIC, and IPv6 are properly blocked while DNS/egress work cleanly.
type Result struct {
	GatewayIP         string           `json:"gateway_ip"`
	GatewayReachable  bool             `json:"gateway_reachable"`
	DNSWorks          bool             `json:"dns_works"`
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
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return "", errors.New("empty /proc/net/route")
	}
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		if fields[1] != "00000000" {
			continue
		}
		gwHex := fields[2]
		raw, err := hex.DecodeString(gwHex)
		if err != nil || len(raw) != 4 {
			continue
		}
		// /proc/net/route stores IPv4 in little-endian hex on little-endian hosts
		ip := net.IPv4(raw[3], raw[2], raw[1], raw[0])
		if !ip.IsUnspecified() {
			return ip.String(), nil
		}
	}
	return "", errors.New("no default ipv4 gateway found")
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

// RunUpstreamBehaviorProbe executes the Option-A behavioral detection against the LAN gateway.
func RunUpstreamBehaviorProbe(ctx context.Context, env Environment, mgmtTarget string, disallowedCCs []string) Result {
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

	if mgmtTarget == "" {
		mgmtTarget = "192.168.10.1:7777"
	}
	res.MgmtPlaneBlocked = env.CheckTCPBlocked(ctx, mgmtTarget)
	if !res.MgmtPlaneBlocked {
		res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("router management plane %s is reachable (expected blocked)", mgmtTarget))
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
