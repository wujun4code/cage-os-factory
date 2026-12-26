package probe

import (
	"context"
	"errors"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/identity"
)

type fakeEnv struct {
	gw            string
	gwReachable   bool
	dnsAddrs      []string
	dnsErr        error
	mgmtBlocked   bool
	quicBlocked   bool
	ipv6Blocked   bool
	geo           identity.GeoInfo
	geoErr        error
}

func (f fakeEnv) DefaultGateway() (string, error) {
	if f.gw == "" {
		return "", errors.New("no gw")
	}
	return f.gw, nil
}
func (f fakeEnv) CheckGatewayReachable(context.Context, string) bool { return f.gwReachable }
func (f fakeEnv) ResolveExternalDNS(context.Context, string) ([]string, error) {
	return f.dnsAddrs, f.dnsErr
}
func (f fakeEnv) CheckTCPBlocked(context.Context, string) bool { return f.mgmtBlocked }
func (f fakeEnv) CheckUDPQuicBlocked(context.Context) bool     { return f.quicBlocked }
func (f fakeEnv) CheckIPv6Blocked(context.Context) bool        { return f.ipv6Blocked }
func (f fakeEnv) ResolveExitGeo(context.Context, string) (identity.GeoInfo, error) {
	return f.geo, f.geoErr
}

func TestRunUpstreamBehaviorProbe_HealthyAndFailures(t *testing.T) {
	good := fakeEnv{
		gw:          "192.168.10.1",
		gwReachable: true,
		dnsAddrs:    []string{"140.82.121.6"},
		mgmtBlocked: true,
		quicBlocked: true,
		ipv6Blocked: true,
		geo:         identity.GeoInfo{IP: "203.0.113.88", CountryCode: "JP", Timezone: "Asia/Tokyo", Source: "ipinfo.io"},
	}

	res := RunUpstreamBehaviorProbe(context.Background(), good, "192.168.10.1:7777", []string{"CN"})
	if !res.UpstreamHealthy {
		t.Fatalf("expected healthy upstream, got reasons: %v", res.FailureReasons)
	}

	// Exposed 7777 must fail
	exposed := good
	exposed.mgmtBlocked = false
	if r := RunUpstreamBehaviorProbe(context.Background(), exposed, "192.168.10.1:7777", []string{"CN"}); r.UpstreamHealthy {
		t.Fatal("expected failure when 192.168.10.1:7777 is exposed")
	}

	// Direct CN leak must fail
	cnLeak := good
	cnLeak.geo.CountryCode = "CN"
	if r := RunUpstreamBehaviorProbe(context.Background(), cnLeak, "192.168.10.1:7777", []string{"CN"}); r.UpstreamHealthy {
		t.Fatal("expected failure when exit country is disallowed CN")
	}

	// QUIC leak must fail
	quicLeak := good
	quicLeak.quicBlocked = false
	if r := RunUpstreamBehaviorProbe(context.Background(), quicLeak, "192.168.10.1:7777", []string{"CN"}); r.UpstreamHealthy {
		t.Fatal("expected failure when UDP/443 QUIC is not blocked")
	}
}
