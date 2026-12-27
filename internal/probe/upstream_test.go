package probe

import (
	"context"
	"errors"
	"net"
	"os"
	"syscall"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/identity"
)

func TestRunUpstreamBehaviorProbe_RejectsNonCageRouters(t *testing.T) {
	cage := fakeEnv{
		gw: "192.168.77.1", gwReachable: true, dnsAddrs: []string{"140.82.121.6"},
		mgmtBlocked: true, quicBlocked: true, ipv6Blocked: true,
		geo: identity.GeoInfo{IP: "203.0.113.88", CountryCode: "JP"},
	}
	cases := []struct {
		name          string
		change        func(*fakeEnv)
		healthy       bool
		noExitLookups bool // the router was rejected before contacting any public site
	}{
		{"cage router", func(*fakeEnv) {}, true, false},
		{"node with several egress IPs in one country", func(f *fakeEnv) { f.domesticIP, f.domesticCC = "203.0.113.89", "JP" }, true, false},
		{"management plane reachable", func(f *fakeEnv) { f.mgmtBlocked = false }, false, true},
		{"fake-ip 198.18/15", func(f *fakeEnv) { f.dnsAddrs = []string{"198.19.0.4"} }, false, true},
		{"fake-ip 28.18/16", func(f *fakeEnv) { f.dnsAddrs = []string{"28.18.0.10"} }, false, true},
		{"fake-ip 29.18/16", func(f *fakeEnv) { f.dnsAddrs = []string{"29.18.0.10"} }, false, true},
		{"private DNS answer", func(f *fakeEnv) { f.dnsAddrs = []string{"192.168.1.9"} }, false, true},
		{"DNS failure", func(f *fakeEnv) { f.dnsErr = errors.New("timeout") }, false, true},
		{"domestic site goes DIRECT", func(f *fakeEnv) { f.domesticIP, f.domesticCC = "114.114.114.114", "CN" }, false, false},
		{"domestic site leaves from another country", func(f *fakeEnv) { f.domesticIP, f.domesticCC = "198.51.100.4", "US" }, false, false},
		{"domestic site unreachable", func(f *fakeEnv) { f.domesticErr = errors.New("timeout") }, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, lookups := cage, 0
			env.exitLookups = &lookups
			tc.change(&env)
			res := RunUpstreamBehaviorProbe(context.Background(), env, "auto", []string{"CN"})
			if res.UpstreamHealthy != tc.healthy {
				t.Fatalf("healthy=%v, want %v (reasons: %v)", res.UpstreamHealthy, tc.healthy, res.FailureReasons)
			}
			if !tc.healthy && len(res.FailureReasons) == 0 {
				t.Fatal("rejection must carry a reason")
			}
			if tc.noExitLookups && lookups != 0 {
				t.Fatal("a rejected router must not cause direct requests to public exit-check sites")
			}
		})
	}
}

func TestProvesBlocked_OnlyRouterSideFailures(t *testing.T) {
	wrap := func(err error) error { return &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", err)} }
	for _, err := range []error{syscall.ECONNREFUSED, syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ETIMEDOUT} {
		if !provesBlocked(wrap(err)) {
			t.Errorf("%v should prove the router blocks the port", err)
		}
	}
	// EPERM means the probe never left this VM, for example because SO_MARK was refused.
	if provesBlocked(wrap(syscall.EPERM)) {
		t.Error("EPERM must be inconclusive, not proof of isolation")
	}
}

func TestParseExitIP(t *testing.T) {
	for body, want := range map[string]string{
		"当前 IP：34.97.0.3  来自于：日本 大阪府 大阪": "34.97.0.3",
		"<b>127.0.0.1</b> IP : 8.8.4.4": "8.8.4.4",
	} {
		if got, err := parseExitIP(body); err != nil || got != want {
			t.Errorf("parseExitIP(%q) = %q, %v; want %q", body, got, err, want)
		}
	}
	if _, err := parseExitIP("no address"); err == nil {
		t.Error("expected an error without an address")
	}
}
