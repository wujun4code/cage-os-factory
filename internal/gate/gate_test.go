package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/config"
	"github.com/wujun4code/cage-os-factory/internal/firewall"
	"github.com/wujun4code/cage-os-factory/internal/identity"
)

type mockFWExec struct {
	lastRules string
	history   []string
}

func (m *mockFWExec) ApplyRuleset(_ context.Context, ruleset string) error {
	m.lastRules = ruleset
	m.history = append(m.history, ruleset)
	return nil
}
func (m *mockFWExec) ListTable(_ context.Context, _ string) (string, error) {
	return m.lastRules, nil
}

type mockMihomo struct {
	running  bool
	startErr error
	stops    int
}

func (m *mockMihomo) Start(_ context.Context, _ string) error {
	if m.startErr != nil {
		return m.startErr
	}
	m.running = true
	return nil
}
func (m *mockMihomo) Stop() error                     { m.running = false; m.stops++; return nil }
func (m *mockMihomo) Running() bool                   { return m.running }
func (m *mockMihomo) WaitReady(context.Context) error { return nil }

type mockDoH struct {
	running bool
}

func (m *mockDoH) Start(context.Context) error { m.running = true; return nil }
func (m *mockDoH) Stop() error                 { m.running = false; return nil }
func (m *mockDoH) Running() bool               { return m.running }

type mockProbeEnv struct {
	gw           string
	upstreamOK   bool
	exposedAddrs map[string]bool // reachable on the router itself (marked probes)
	vmExposed    map[string]bool // reachable by ordinary processes in the VM
	dnsAddr      string
	domesticIP   string
	domesticCC   string
	probedTCP    *[]string
	localGeo     identity.GeoInfo
	localErr     error
}

func (m mockProbeEnv) DefaultGateway() (string, error) {
	if m.gw != "" {
		return m.gw, nil
	}
	return "192.168.10.1", nil
}
func (m mockProbeEnv) CheckGatewayReachable(context.Context, string) bool { return m.upstreamOK }
func (m mockProbeEnv) ResolveViaGateway(context.Context, string, string) ([]string, error) {
	if !m.upstreamOK {
		return nil, errors.New("dns down")
	}
	if m.dnsAddr != "" {
		return []string{m.dnsAddr}, nil
	}
	return []string{"1.1.1.1"}, nil
}
func (m mockProbeEnv) CheckTCPBlocked(_ context.Context, addr string) bool { return !m.vmExposed[addr] }
func (m mockProbeEnv) CheckUpstreamTCPBlocked(_ context.Context, addr string) bool {
	if m.probedTCP != nil {
		*m.probedTCP = append(*m.probedTCP, addr)
	}
	if m.exposedAddrs != nil {
		return !m.exposedAddrs[addr]
	}
	return true
}
func (m mockProbeEnv) CheckUDPQuicBlocked(context.Context) bool { return true }
func (m mockProbeEnv) CheckIPv6Blocked(context.Context) bool    { return true }
func (m mockProbeEnv) ResolveExitGeo(_ context.Context, proxyURL string) (identity.GeoInfo, error) {
	if proxyURL == "" {
		return identity.GeoInfo{}, errors.New("unproxied lookup not expected")
	}
	return m.localGeo, m.localErr
}
func (m mockProbeEnv) FetchUpstreamExitIP(context.Context, string, string) (string, error) {
	if m.domesticIP != "" {
		return m.domesticIP, nil
	}
	return "203.0.113.10", nil
}
func (m mockProbeEnv) LookupUpstreamIPGeo(_ context.Context, _, ip string) (identity.GeoInfo, error) {
	return identity.GeoInfo{IP: ip, CountryCode: m.domesticCC}, nil
}
func (m mockProbeEnv) ResolveUpstreamExitGeo(context.Context, string) (identity.GeoInfo, error) {
	if !m.upstreamOK {
		return identity.GeoInfo{}, errors.New("upstream unavailable")
	}
	return identity.GeoInfo{IP: "203.0.113.10", CountryCode: "JP", Timezone: "Asia/Tokyo", Source: "ipinfo.io"}, nil
}

type mockApplier struct {
	last identity.Profile
}

func (a *mockApplier) Apply(_ context.Context, p identity.Profile) error {
	a.last = p
	return nil
}

type mockResolv struct {
	mode string
	gw   string
}

func (r *mockResolv) SetLocalDoH() error            { r.mode = "local"; return nil }
func (r *mockResolv) RestoreUpstream(gw string) error { r.mode = "upstream"; r.gw = gw; return nil }

func writeValidFallback(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "fallback.yaml")
	data := "proxies:\n  - name: us-node\n    type: vless\n    server: 198.51.100.5\n    port: 443\n    uuid: 00000000-0000-0000-0000-000000000001\n"
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatalf("write fallback: %v", err)
	}
	return p
}

func TestEngine_AutoMode_UpstreamAtHome_ZeroDoubleMihomo(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeAuto
	cfg.FallbackPath = writeValidFallback(t, tmp)
	cfg.RuntimeMihomoPath = filepath.Join(tmp, "mihomo.yaml")
	cfg.StatePath = filepath.Join(tmp, "state.json")

	mh := &mockMihomo{running: true} // simulate running prior to switching home
	dh := &mockDoH{running: true}
	ap := &mockApplier{}
	rs := &mockResolv{}

	eng := NewEngine(cfg, Dependencies{
		Firewall:    firewall.NewManager(&mockFWExec{}),
		Mihomo:      mh,
		DoH:         dh,
		ProbeEnv:    mockProbeEnv{upstreamOK: true},
		IdentityApp: ap,
		ResolvConf:  rs,
		Clock:       func() time.Time { return time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC) },
	})

	st, err := eng.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile failed: %v", err)
	}
	if st.GateState != GateOpen || st.ActiveBackend != BackendUpstream {
		t.Fatalf("expected OPEN + upstream, got %+v", st)
	}
	if mh.Running() || dh.Running() {
		t.Fatalf("expected local Mihomo and DoH STOPPED in upstream mode (zero double-Mihomo)")
	}
	if ap.last.Timezone != "Asia/Tokyo" || ap.last.LCTime != "ja_JP.UTF-8" || ap.last.Lang != "en_US.UTF-8" {
		t.Fatalf("unexpected synced identity: %+v", ap.last)
	}
	if st.LastReport == nil || !st.LastReport.AllPassed || st.LastReport.TotalCount != 11 {
		t.Fatalf("expected 11/11 checks passed, got %+v", st.LastReport)
	}
}

func TestEngine_AutoMode_AwayFromHome_FailoverToLocalFallback(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeAuto
	cfg.FallbackPath = writeValidFallback(t, tmp)
	cfg.RuntimeMihomoPath = filepath.Join(tmp, "mihomo.yaml")
	cfg.StatePath = filepath.Join(tmp, "state.json")

	mh := &mockMihomo{}
	dh := &mockDoH{}
	ap := &mockApplier{}
	rs := &mockResolv{}

	eng := NewEngine(cfg, Dependencies{
		Firewall: firewall.NewManager(&mockFWExec{}),
		Mihomo:   mh,
		DoH:      dh,
		ProbeEnv: mockProbeEnv{
			upstreamOK: false,
			localGeo:   identity.GeoInfo{IP: "198.51.100.99", CountryCode: "US", Timezone: "America/Los_Angeles", Source: "ipinfo.io"},
		},
		IdentityApp: ap,
		ResolvConf:  rs,
		Clock:       func() time.Time { return time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC) },
	})

	st, err := eng.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("expected smooth failover to local fallback, got err: %v", err)
	}
	if st.GateState != GateOpen || st.ActiveBackend != BackendLocal {
		t.Fatalf("expected OPEN + local, got %+v", st)
	}
	if !mh.Running() || !dh.Running() {
		t.Fatalf("expected local Mihomo and DoH running in local fallback mode")
	}
	if rs.mode != "local" {
		t.Fatalf("expected resolv.conf switched to local DoH, got %q", rs.mode)
	}
	if st.LastReport == nil || !st.LastReport.AllPassed || st.LastReport.PassedCount != 11 {
		t.Fatalf("expected 11/11 checks passed in local mode, got %+v", st.LastReport)
	}
}

func TestEngine_FailClosed_WhenBothUpstreamAndFallbackFail(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeAuto
	cfg.FallbackPath = writeValidFallback(t, tmp)
	cfg.RuntimeMihomoPath = filepath.Join(tmp, "mihomo.yaml")
	cfg.StatePath = filepath.Join(tmp, "state.json")

	mh := &mockMihomo{}
	dh := &mockDoH{}
	eng := NewEngine(cfg, Dependencies{
		Firewall: firewall.NewManager(&mockFWExec{}),
		Mihomo:   mh,
		DoH:      dh,
		ProbeEnv: mockProbeEnv{
			upstreamOK: false,
			localErr:   errors.New("fallback proxy unreachable"),
		},
		IdentityApp: &mockApplier{},
		ResolvConf:  &mockResolv{},
	})

	st, err := eng.Reconcile(context.Background())
	if err == nil {
		t.Fatalf("expected error when both upstream and fallback fail")
	}
	if st.GateState != GateClosed || st.ActiveBackend != BackendNone {
		t.Fatalf("Fail-Closed violated! expected GateClosed, got %+v", st)
	}
	if mh.Running() || dh.Running() {
		t.Fatalf("expected local stack stopped after Fail-Closed lock")
	}
}

func TestEngine_AutoMode_HyperVVirtualRouterGateway192168771(t *testing.T) {
	tmp := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeAuto
	cfg.FallbackPath = writeValidFallback(t, tmp)
	cfg.RuntimeMihomoPath = filepath.Join(tmp, "mihomo.yaml")
	cfg.StatePath = filepath.Join(tmp, "state.json")

	var probed []string
	fwExec := &mockFWExec{}
	mh := &mockMihomo{running: true} // verify auto-upstream shuts down local Mihomo
	dh := &mockDoH{running: true}    // verify auto-upstream shuts down local DoH
	ap := &mockApplier{}
	rs := &mockResolv{}

	eng := NewEngine(cfg, Dependencies{
		Firewall: firewall.NewManager(fwExec),
		Mihomo:   mh,
		DoH:      dh,
		ProbeEnv: mockProbeEnv{
			gw:           "192.168.77.1",
			upstreamOK:   true,
			exposedAddrs: map[string]bool{},
			probedTCP:    &probed,
		},
		IdentityApp: ap,
		ResolvConf:  rs,
		Clock:       func() time.Time { return time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC) },
	})

	st, err := eng.Reconcile(context.Background())
	if err != nil {
		t.Fatalf("Reconcile on 192.168.77.1 failed: %v", err)
	}
	if st.GateState != GateOpen || st.ActiveBackend != BackendUpstream {
		t.Fatalf("expected OPEN + upstream on 192.168.77.1, got %+v", st)
	}
	if mh.Running() || dh.Running() {
		t.Fatalf("expected local Mihomo & DoH stopped in upstream mode")
	}
	if rs.mode != "upstream" || rs.gw != "192.168.77.1" {
		t.Fatalf("expected resolv.conf restored to 192.168.77.1, got %+v", rs)
	}

	wantProbed := []string{"192.168.77.1:7777", "192.168.77.1:22", "192.168.77.1:80"}
	if !reflect.DeepEqual(probed, wantProbed) {
		t.Fatalf("expected dynamic management probes %v, got %v", wantProbed, probed)
	}
	if !strings.Contains(fwExec.lastRules, "ip daddr 192.168.77.1 tcp dport { 7777, 22, 80 } drop") {
		t.Fatalf("expected nftables rule blocking 192.168.77.1:{7777,22,80}, got:\n%s", fwExec.lastRules)
	}
	if strings.Contains(fwExec.lastRules, "192.168.10.1") {
		t.Fatalf("nftables ruleset for 192.168.77.1 must never contain hardcoded 192.168.10.1:\n%s", fwExec.lastRules)
	}
	if st.LastReport == nil || !st.LastReport.AllPassed || st.LastReport.PassedCount != 11 || st.LastReport.TotalCount != 11 {
		t.Fatalf("expected 11/11 checks passed on 192.168.77.1, got %+v", st.LastReport)
	}

	// Standalone RunCheck() must also pass 11/11 using dynamic gateway 192.168.77.1
	probed = nil
	report := eng.RunCheck(context.Background())
	if !report.AllPassed || report.PassedCount != 11 {
		t.Fatalf("expected standalone RunCheck 11/11 passed on 192.168.77.1, got %+v", report)
	}
	if !reflect.DeepEqual(probed, wantProbed) {
		t.Fatalf("expected standalone RunCheck to probe %v, got %v", wantProbed, probed)
	}
}

const agentDirectRule = "meta l4proto tcp accept"

func newLabEngine(t *testing.T, env *mockProbeEnv) (*Engine, *mockFWExec, *mockMihomo, *mockDoH) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.DefaultConfig()
	cfg.Mode = config.ModeAuto
	cfg.FallbackPath = writeValidFallback(t, tmp)
	cfg.RuntimeMihomoPath = filepath.Join(tmp, "mihomo.yaml")
	cfg.StatePath = filepath.Join(tmp, "state.json")
	env.localGeo = identity.GeoInfo{IP: "198.51.100.77", CountryCode: "US", Timezone: "America/Los_Angeles", Source: "ipinfo.io"}
	fw, mh, dh := &mockFWExec{}, &mockMihomo{}, &mockDoH{}
	return NewEngine(cfg, Dependencies{
		Firewall:    firewall.NewManager(fw),
		Mihomo:      mh,
		DoH:         dh,
		ProbeEnv:    env,
		IdentityApp: &mockApplier{},
		ResolvConf:  &mockResolv{},
		Clock:       func() time.Time { return time.Date(2026, 12, 27, 6, 0, 0, 0, time.UTC) },
	}), fw, mh, dh
}

func TestEngine_AutoMode_NonCageRouter_FallsBackToLocalWithoutLeaking(t *testing.T) {
	for name, env := range map[string]mockProbeEnv{
		"management port reachable": {exposedAddrs: map[string]bool{"192.168.77.1:7777": true}},
		"fake-ip DNS":               {dnsAddr: "28.18.0.10"},
		"domestic site sees CN":     {domesticIP: "114.114.114.114", domesticCC: "CN"},
	} {
		t.Run(name, func(t *testing.T) {
			env.gw, env.upstreamOK = "192.168.77.1", true
			eng, fw, mh, dh := newLabEngine(t, &env)
			st, err := eng.Reconcile(context.Background())
			if err != nil {
				t.Fatalf("expected local fallback, got %v", err)
			}
			if st.ActiveBackend != BackendLocal || st.GateState != GateOpen || !mh.Running() || !dh.Running() {
				t.Fatalf("expected OPEN + local, got %+v", st)
			}
			if !st.LastReport.AllPassed {
				t.Fatalf("expected 11/11 in local mode, got %+v", st.LastReport)
			}
			for i, rules := range fw.history {
				if strings.Contains(rules, agentDirectRule) {
					t.Fatalf("ruleset %d let agent traffic out through an unverified router:\n%s", i, rules)
				}
			}
			if !strings.Contains(fw.history[0], "meta skuid 0 meta mark 0x1c0") {
				t.Fatalf("probe ruleset must admit marked probes:\n%s", fw.history[0])
			}
		})
	}
}

func TestEngine_AutoMode_SwitchesWhenRouterCageModeChanges(t *testing.T) {
	env := &mockProbeEnv{gw: "192.168.77.1", upstreamOK: true, exposedAddrs: map[string]bool{"192.168.77.1:7777": true}}
	eng, fw, mh, dh := newLabEngine(t, env)
	reconcile := func(want ActiveBackend) {
		t.Helper()
		fw.history = nil
		st, err := eng.Reconcile(context.Background())
		if err != nil || st.ActiveBackend != want {
			t.Fatalf("expected %s, got %s (err=%v)", want, st.ActiveBackend, err)
		}
	}

	reconcile(BackendLocal)
	stops := mh.stops
	reconcile(BackendLocal)
	if mh.stops != stops {
		t.Fatal("renewing a healthy local fallback must not restart Mihomo")
	}

	env.exposedAddrs = nil // Cage mode ON
	reconcile(BackendUpstream)
	if mh.Running() || dh.Running() {
		t.Fatal("local stack must stop in upstream mode")
	}

	// Roaming: another default gateway is unverified, so its probe must start from a closed gate.
	env.gw, env.exposedAddrs = "192.168.1.1", map[string]bool{"192.168.1.1:80": true}
	reconcile(BackendLocal)
	for _, rules := range fw.history {
		if strings.Contains(rules, agentDirectRule) {
			t.Fatalf("agent traffic was allowed through a new, unverified gateway:\n%s", rules)
		}
	}
}

func TestEngine_LocalMode_FailsClosedWhenVMCanReachRouterMgmt(t *testing.T) {
	eng, _, _, _ := newLabEngine(t, &mockProbeEnv{gw: "192.168.77.1", vmExposed: map[string]bool{"192.168.77.1:7777": true}})
	st, err := eng.SetMode(context.Background(), config.ModeLocal)
	if err == nil || st.GateState != GateClosed {
		t.Fatalf("expected closed gate when the VM's own isolation is broken, got %+v (err=%v)", st, err)
	}
}

type ctxFWExec struct{ mockFWExec }

func (m *ctxFWExec) ApplyRuleset(ctx context.Context, ruleset string) error {
	if ctx.Err() != nil {
		return ctx.Err() // exec.CommandContext refuses to start nft
	}
	return m.mockFWExec.ApplyRuleset(ctx, ruleset)
}

func TestEngine_CloseGate_LocksEvenWhenRequestWasCancelled(t *testing.T) {
	eng, _, _, _ := newLabEngine(t, &mockProbeEnv{})
	fw := &ctxFWExec{}
	eng.deps.Firewall = firewall.NewManager(fw)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := eng.CloseGate(ctx, "test"); err != nil || fw.lastRules == "" {
		t.Fatalf("closed ruleset not applied: %v", err)
	}
}
