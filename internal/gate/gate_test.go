package gate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/config"
	"github.com/wujun4code/cage-os-factory/internal/firewall"
	"github.com/wujun4code/cage-os-factory/internal/identity"
)

type mockFWExec struct {
	lastRules string
}

func (m *mockFWExec) ApplyRuleset(_ context.Context, ruleset string) error {
	m.lastRules = ruleset
	return nil
}
func (m *mockFWExec) ListTable(_ context.Context, _ string) (string, error) {
	return m.lastRules, nil
}

type mockMihomo struct {
	running  bool
	startErr error
}

func (m *mockMihomo) Start(_ context.Context, _ string) error {
	if m.startErr != nil {
		return m.startErr
	}
	m.running = true
	return nil
}
func (m *mockMihomo) Stop() error                     { m.running = false; return nil }
func (m *mockMihomo) Running() bool                   { return m.running }
func (m *mockMihomo) WaitReady(context.Context) error { return nil }

type mockDoH struct {
	running bool
}

func (m *mockDoH) Start(context.Context) error { m.running = true; return nil }
func (m *mockDoH) Stop() error                 { m.running = false; return nil }
func (m *mockDoH) Running() bool               { return m.running }

type mockProbeEnv struct {
	upstreamOK bool
	localGeo   identity.GeoInfo
	localErr   error
}

func (m mockProbeEnv) DefaultGateway() (string, error)                { return "192.168.10.1", nil }
func (m mockProbeEnv) CheckGatewayReachable(context.Context, string) bool { return m.upstreamOK }
func (m mockProbeEnv) ResolveExternalDNS(context.Context, string) ([]string, error) {
	if !m.upstreamOK {
		return nil, errors.New("dns down")
	}
	return []string{"1.1.1.1"}, nil
}
func (m mockProbeEnv) CheckTCPBlocked(context.Context, string) bool { return true }
func (m mockProbeEnv) CheckUDPQuicBlocked(context.Context) bool     { return true }
func (m mockProbeEnv) CheckIPv6Blocked(context.Context) bool        { return true }
func (m mockProbeEnv) ResolveExitGeo(_ context.Context, proxyURL string) (identity.GeoInfo, error) {
	if proxyURL != "" {
		return m.localGeo, m.localErr
	}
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
}

func (r *mockResolv) SetLocalDoH() error            { r.mode = "local"; return nil }
func (r *mockResolv) RestoreUpstream(string) error  { r.mode = "upstream"; return nil }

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
