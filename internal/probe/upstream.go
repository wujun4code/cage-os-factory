package probe

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/identity"
)

// dnsProbeHosts are resolved through the gateway. The Cage DNS gate returns real public addresses for
// all of them; the router's shared resolver returns fake-ip addresses.
var dnsProbeHosts = []string{"api.github.com", "cloudflare.com", "claude.ai"}

// fakeIPRanges are the fake-ip pools used by ClashForge/Mihomo shared DNS.
var fakeIPRanges = []netip.Prefix{
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("28.18.0.0/16"),
	netip.MustParsePrefix("29.18.0.0/16"),
}

// IsRealPublicIP reports whether addr is a genuine public address, not fake-ip, private, or invalid.
func IsRealPublicIP(addr string) bool {
	ip, err := netip.ParseAddr(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range fakeIPRanges {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// probeDialer opens sockets that bypass this VM's own drop rules (see firewall.ProbeMark).
func probeDialer(timeout time.Duration) *net.Dialer {
	return &net.Dialer{Timeout: timeout, Control: markSocket}
}

// gatewayResolver queries the router directly, never /etc/resolv.conf, which may point at the local DoH.
func gatewayResolver(gw string) *net.Resolver {
	return &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return probeDialer(2*time.Second).DialContext(ctx, network, net.JoinHostPort(gw, "53"))
		},
	}
}

func upstreamHTTPClient(gw string) *http.Client {
	d := probeDialer(5 * time.Second)
	d.Resolver = gatewayResolver(gw)
	return &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				return d.DialContext(ctx, "tcp4", addr)
			},
			TLSHandshakeTimeout: 5 * time.Second,
			DisableKeepAlives:   true,
		},
	}
}

func (e *SystemEnv) ResolveViaGateway(ctx context.Context, gw, host string) ([]string, error) {
	c, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// The trailing dot stops search-domain expansion.
	ips, err := gatewayResolver(gw).LookupNetIP(c, "ip4", strings.TrimSuffix(host, ".")+".")
	if err != nil {
		return nil, err
	}
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.Unmap().String()
	}
	return out, nil
}

// CheckUpstreamTCPBlocked reports whether the router itself blocks addr. Only a refusal, a timeout, or
// an unreachable error proves that; any other failure (such as not being allowed to set the probe mark)
// is inconclusive and counts as not blocked.
func (e *SystemEnv) CheckUpstreamTCPBlocked(ctx context.Context, addr string) bool {
	conn, err := probeDialer(1500*time.Millisecond).DialContext(ctx, "tcp4", addr)
	if err == nil {
		_ = conn.Close()
		return false
	}
	return ctx.Err() == nil && provesBlocked(err)
}

func provesBlocked(err error) bool {
	var ne net.Error
	return errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, syscall.EHOSTUNREACH) ||
		errors.Is(err, syscall.ENETUNREACH) ||
		(errors.As(err, &ne) && ne.Timeout())
}

func (e *SystemEnv) ResolveUpstreamExitGeo(ctx context.Context, gw string) (identity.GeoInfo, error) {
	res := e.GeoResolver
	if res == nil {
		res = identity.NewResolver()
	}
	return res.ResolveWithClient(ctx, upstreamHTTPClient(gw))
}

func (e *SystemEnv) LookupUpstreamIPGeo(ctx context.Context, gw, ip string) (identity.GeoInfo, error) {
	return identity.LookupIP(ctx, upstreamHTTPClient(gw), ip)
}

func (e *SystemEnv) FetchUpstreamExitIP(ctx context.Context, gw, url string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "cage-netd/1.0")
	resp, err := upstreamHTTPClient(gw).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return "", err
	}
	return parseExitIP(string(body))
}

var ipv4Pattern = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}\b`)

func parseExitIP(body string) (string, error) {
	for _, candidate := range ipv4Pattern.FindAllString(body, -1) {
		if IsRealPublicIP(candidate) {
			return candidate, nil
		}
	}
	return "", errors.New("no public ipv4 address in response")
}

// checkGatewayDNS fills the DNS fields of res. Every probe host must resolve to real public addresses.
func checkGatewayDNS(ctx context.Context, env Environment, res *Result) {
	res.DNSWorks = true
	for _, host := range dnsProbeHosts {
		addrs, err := env.ResolveViaGateway(ctx, res.GatewayIP, host)
		if err != nil || len(addrs) == 0 {
			res.DNSWorks = false
			res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("upstream port-53 DNS resolution of %s failed: %v", host, err))
			return
		}
		for _, addr := range addrs {
			if !IsRealPublicIP(addr) {
				res.FakeIPDetected = true
				res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("upstream DNS returned fake-ip/private address %s for %s (not a Cage DNS gate)", addr, host))
				return
			}
		}
	}
}

// checkDomesticExit verifies that a mainland-China site sees the same exit as foreign sites. A different
// IP is accepted only when it geolocates to the same allowed country (nodes with several egress IPs).
func checkDomesticExit(ctx context.Context, env Environment, urls, disallowedCCs []string, res *Result) {
	var errs []string
	for _, url := range urls {
		ip, err := env.FetchUpstreamExitIP(ctx, res.GatewayIP, url)
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", url, err))
			continue
		}
		res.DomesticExitIP = ip
		if ip == res.ExitGeo.IP {
			res.DomesticExitConsistent = true
			return
		}
		geo, err := env.LookupUpstreamIPGeo(ctx, res.GatewayIP, ip)
		if err != nil {
			res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("domestic site sees exit %s, not %s, and its country is unknown: %v", ip, res.ExitGeo.IP, err))
			return
		}
		if isValidPublicExit(geo, disallowedCCs) && strings.EqualFold(geo.CountryCode, res.ExitGeo.CountryCode) {
			res.DomesticExitConsistent = true
			return
		}
		res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("domestic site sees exit %s (%s) but foreign sites see %s (%s): upstream sends domestic traffic DIRECT",
			ip, geo.CountryCode, res.ExitGeo.IP, res.ExitGeo.CountryCode))
		return
	}
	res.FailureReasons = append(res.FailureReasons, fmt.Sprintf("domestic exit check failed: %s", strings.Join(errs, "; ")))
}
