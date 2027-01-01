package probe

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/identity"
)

type fakeEnv struct {
	gw            string
	gwReachable   bool
	dnsAddrs      []string
	dnsErr        error
	mgmtBlocked   bool
	exposedAddrs  map[string]bool
	probedTCP     *[]string
	quicBlocked   bool
	ipv6Blocked   bool
	geo           identity.GeoInfo
	geoErr        error
	domesticIP    string // empty: same exit as geo.IP
	domesticErr   error
	domesticCC    string
	exitLookups   *int
}

func (f fakeEnv) DefaultGateway() (string, error) {
	if f.gw == "" {
		return "", errors.New("no gw")
	}
	return f.gw, nil
}
func (f fakeEnv) CheckGatewayReachable(context.Context, string) bool { return f.gwReachable }
func (f fakeEnv) ResolveViaGateway(context.Context, string, string) ([]string, error) {
	return f.dnsAddrs, f.dnsErr
}

// The upstream verdict must never rest on an ordinary socket: this VM's own firewall blocks it.
func (f fakeEnv) CheckTCPBlocked(context.Context, string) bool {
	panic("upstream probe used an unmarked socket")
}
func (f fakeEnv) CheckUpstreamTCPBlocked(_ context.Context, addr string) bool {
	if f.probedTCP != nil {
		*f.probedTCP = append(*f.probedTCP, addr)
	}
	if f.exposedAddrs != nil {
		return !f.exposedAddrs[addr]
	}
	return f.mgmtBlocked
}
func (f fakeEnv) CheckUDPQuicBlocked(context.Context) bool { return f.quicBlocked }
func (f fakeEnv) CheckIPv6Blocked(context.Context) bool    { return f.ipv6Blocked }
func (f fakeEnv) ResolveExitGeo(context.Context, string) (identity.GeoInfo, error) {
	panic("upstream probe used an unmarked socket")
}
func (f fakeEnv) ResolveUpstreamExitGeo(context.Context, string) (identity.GeoInfo, error) {
	if f.exitLookups != nil {
		*f.exitLookups++
	}
	return f.geo, f.geoErr
}
func (f fakeEnv) FetchUpstreamExitIP(context.Context, string, string) (string, error) {
	if f.domesticIP == "" {
		return f.geo.IP, f.domesticErr
	}
	return f.domesticIP, f.domesticErr
}
func (f fakeEnv) LookupUpstreamIPGeo(_ context.Context, _, ip string) (identity.GeoInfo, error) {
	return identity.GeoInfo{IP: ip, CountryCode: f.domesticCC}, nil
}

func TestParseProcNetRouteGateway_DynamicGateways(t *testing.T) {
	// 192.168.77.1 -> little-endian hex 014DA8C0
	// 192.168.10.1 -> little-endian hex 010AA8C0
	table := strings.Join([]string{
		"Iface\tDestination\tGateway\tFlags\tRefCnt\tUse\tMetric\tMask\tMTU\tWindow\tIRTT",
		"eth0\t004DA8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0",
		"eth1\t00000000\t010AA8C0\t0003\t0\t0\t200\t00000000\t0\t0\t0",
		"eth0\t00000000\t014DA8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0",
	}, "\n")

	gw, err := ParseProcNetRouteGateway(strings.NewReader(table))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gw != "192.168.77.1" {
		t.Fatalf("expected lowest-metric gateway 192.168.77.1, got %q", gw)
	}
}

func TestResolveMgmtTargets_DynamicNoHardcodedGateway(t *testing.T) {
	got := ResolveMgmtTargets("192.168.77.1", "auto", nil)
	want := []string{"192.168.77.1:7777", "192.168.77.1:22", "192.168.77.1:80"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for _, target := range got {
		if strings.Contains(target, "192.168.10.1") {
			t.Fatalf("must not contain hardcoded 192.168.10.1: %v", got)
		}
	}
}

func TestRunUpstreamBehaviorProbe_HyperVLabGateway192168771(t *testing.T) {
	var probed []string
	labEnv := fakeEnv{
		gw:           "192.168.77.1",
		gwReachable:  true,
		dnsAddrs:     []string{"140.82.121.6"},
		exposedAddrs: map[string]bool{},
		probedTCP:    &probed,
		quicBlocked:  true,
		ipv6Blocked:  true,
		geo:          identity.GeoInfo{IP: "203.0.113.77", CountryCode: "US", Timezone: "America/Los_Angeles", Source: "ipinfo.io"},
	}

	res := RunUpstreamBehaviorProbe(context.Background(), labEnv, "auto", []string{"CN"})
	if !res.UpstreamHealthy {
		t.Fatalf("expected healthy upstream on 192.168.77.1, got reasons: %v", res.FailureReasons)
	}
	wantTargets := []string{"192.168.77.1:7777", "192.168.77.1:22", "192.168.77.1:80"}
	if !reflect.DeepEqual(probed, wantTargets) {
		t.Fatalf("expected dynamic probes %v, got %v", wantTargets, probed)
	}

	// Any single exposed management port (7777, 22, or 80) on 192.168.77.1 must fail upstream check
	for _, exposedPort := range wantTargets {
		bad := labEnv
		bad.probedTCP = nil
		bad.exposedAddrs = map[string]bool{exposedPort: true}
		r := RunUpstreamBehaviorProbe(context.Background(), bad, "auto", []string{"CN"})
		if r.UpstreamHealthy || r.MgmtPlaneBlocked {
			t.Fatalf("expected failure when %s is exposed on lab router, got %+v", exposedPort, r)
		}
	}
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

	res := RunUpstreamBehaviorProbe(context.Background(), good, "auto", []string{"CN"})
	if !res.UpstreamHealthy {
		t.Fatalf("expected healthy upstream, got reasons: %v", res.FailureReasons)
	}

	// Exposed 7777 must fail
	exposed := good
	exposed.mgmtBlocked = false
	if r := RunUpstreamBehaviorProbe(context.Background(), exposed, "auto", []string{"CN"}); r.UpstreamHealthy {
		t.Fatal("expected failure when gateway management plane is exposed")
	}

	// Direct CN leak must fail
	cnLeak := good
	cnLeak.geo.CountryCode = "CN"
	if r := RunUpstreamBehaviorProbe(context.Background(), cnLeak, "auto", []string{"CN"}); r.UpstreamHealthy {
		t.Fatal("expected failure when exit country is disallowed CN")
	}

	// QUIC leak must fail
	quicLeak := good
	quicLeak.quicBlocked = false
	if r := RunUpstreamBehaviorProbe(context.Background(), quicLeak, "auto", []string{"CN"}); r.UpstreamHealthy {
		t.Fatal("expected failure when UDP/443 QUIC is not blocked")
	}
}
