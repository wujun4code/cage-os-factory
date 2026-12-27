package gate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/wujun4code/cage-os-factory/internal/config"
	"github.com/wujun4code/cage-os-factory/internal/doh"
	"github.com/wujun4code/cage-os-factory/internal/firewall"
	"github.com/wujun4code/cage-os-factory/internal/identity"
	"github.com/wujun4code/cage-os-factory/internal/mihomo"
	"github.com/wujun4code/cage-os-factory/internal/probe"
)

type GateState string

const (
	GateClosed   GateState = "closed"
	GateChecking GateState = "checking"
	GateOpen     GateState = "open"
)

type ActiveBackend string

const (
	BackendNone     ActiveBackend = "none"
	BackendUpstream ActiveBackend = "upstream"
	BackendLocal    ActiveBackend = "local"
)

type CheckItem struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Details string `json:"details"`
}

type CheckReport struct {
	Timestamp     time.Time          `json:"timestamp"`
	Mode          config.NetworkMode `json:"mode"`
	ActiveBackend ActiveBackend      `json:"active_backend"`
	GateState     GateState          `json:"gate_state"`
	PassedCount   int                `json:"passed_count"`
	TotalCount    int                `json:"total_count"`
	AllPassed     bool               `json:"all_passed"`
	Checks        []CheckItem        `json:"checks"`
}

type Status struct {
	UpdatedAt     time.Time          `json:"updated_at"`
	ConfiguredMode config.NetworkMode `json:"configured_mode"`
	ActiveBackend ActiveBackend      `json:"active_backend"`
	GateState     GateState          `json:"gate_state"`
	LeaseExpiresAt *time.Time        `json:"lease_expires_at,omitempty"`
	ExitGeo       *identity.GeoInfo  `json:"exit_geo,omitempty"`
	Identity      *identity.Profile  `json:"identity,omitempty"`
	LastError     string             `json:"last_error,omitempty"`
	LastReport    *CheckReport       `json:"last_report,omitempty"`
	MihomoRunning bool               `json:"mihomo_running"`
	DoHRunning    bool               `json:"doh_running"`
}

// DoHController abstracts the local DoH proxy lifecycle for testing.
type DoHController interface {
	Start(ctx context.Context) error
	Stop() error
	Running() bool
}

// ResolvConfManager updates /etc/resolv.conf when switching between local DoH and upstream DHCP DNS.
type ResolvConfManager interface {
	SetLocalDoH() error
	RestoreUpstream(gatewayIP string) error
}

type SystemResolvConf struct {
	Path string
}

func (s SystemResolvConf) filePath() string {
	if s.Path == "" {
		return "/etc/resolv.conf"
	}
	return s.Path
}

func (s SystemResolvConf) SetLocalDoH() error {
	content := "# Managed by cage-netd (local tunneled DoH mode)\nnameserver 127.0.0.1\noptions edns0 trust-ad\n"
	return os.WriteFile(s.filePath(), []byte(content), 0644)
}

func (s SystemResolvConf) RestoreUpstream(gatewayIP string) error {
	if gatewayIP == "" {
		return nil
	}
	content := fmt.Sprintf("# Managed by cage-netd (upstream ClashForge mode)\nnameserver %s\n", gatewayIP)
	return os.WriteFile(s.filePath(), []byte(content), 0644)
}

type Dependencies struct {
	Firewall    *firewall.Manager
	Mihomo      mihomo.Controller
	DoH         DoHController
	ProbeEnv    probe.Environment
	IdentityApp identity.Applier
	ResolvConf  ResolvConfManager
	Clock       func() time.Time
}

type Engine struct {
	mu     sync.Mutex
	cfg    config.Config
	deps   Dependencies
	status Status
	lastGW string
	// verifiedGW is the gateway that passed the last upstream probe. A different default gateway is a
	// different network and must be verified with the gate closed.
	verifiedGW string
}

func NewEngine(cfg config.Config, deps Dependencies) *Engine {
	cfg.ApplyDefaults()
	if deps.Firewall == nil {
		deps.Firewall = firewall.NewManager(nil)
	}
	if deps.Mihomo == nil {
		deps.Mihomo = mihomo.NewManager(cfg.MihomoBinary, cfg.MixedPort, cfg.ProxyUser)
	}
	if deps.DoH == nil {
		proxyURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.MixedPort)
		srv, _ := doh.NewServer(cfg.DoHListenAddr, cfg.DoHEndpoints, proxyURL)
		deps.DoH = srv
	}
	if deps.ProbeEnv == nil {
		deps.ProbeEnv = probe.NewSystemEnv()
	}
	if deps.IdentityApp == nil {
		deps.IdentityApp = identity.NewSystemApplier()
	}
	if deps.ResolvConf == nil {
		deps.ResolvConf = SystemResolvConf{}
	}
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	return &Engine{
		cfg:  cfg,
		deps: deps,
		status: Status{
			UpdatedAt:      deps.Clock(),
			ConfiguredMode: cfg.Mode,
			ActiveBackend:  BackendNone,
			GateState:      GateClosed,
		},
	}
}

func (e *Engine) Config() config.Config {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.snapshotLocked()
}

func (e *Engine) snapshotLocked() Status {
	st := e.status
	st.MihomoRunning = e.deps.Mihomo != nil && e.deps.Mihomo.Running()
	st.DoHRunning = e.deps.DoH != nil && e.deps.DoH.Running()
	return st
}

// announceLocked publishes the backend that is about to carry traffic. It runs before the firewall
// lets that traffic through, so state.json never says "closed" while packets are already flowing.
func (e *Engine) announceLocked(backend ActiveBackend) {
	e.status.ActiveBackend = backend
	e.status.GateState = GateChecking
	e.status.UpdatedAt = e.deps.Clock()
	e.persistStateLocked()
}

// CloseGate enforces Fail-Closed immediately and stops local proxy services if requested.
func (e *Engine) CloseGate(ctx context.Context, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closeGateLocked(ctx, reason)
}

func (e *Engine) closeGateLocked(ctx context.Context, reason string) error {
	// Locking must succeed even when the triggering request was cancelled or timed out.
	ctx = context.WithoutCancel(ctx)
	e.stopLocalStackLocked()
	err := e.deps.Firewall.Apply(ctx, e.fwOpts(firewall.StateClosed, ""))
	e.status.GateState = GateClosed
	e.status.ActiveBackend = BackendNone
	e.status.LeaseExpiresAt = nil
	e.status.UpdatedAt = e.deps.Clock()
	if reason != "" {
		e.status.LastError = reason
	}
	e.persistStateLocked()
	return err
}

func (e *Engine) stopLocalStackLocked() {
	if e.deps.DoH != nil && e.deps.DoH.Running() {
		_ = e.deps.DoH.Stop()
	}
	if e.deps.Mihomo != nil && e.deps.Mihomo.Running() {
		_ = e.deps.Mihomo.Stop()
	}
}

func (e *Engine) fwOpts(state firewall.State, gatewayIP string) firewall.Options {
	gw := strings.TrimSpace(gatewayIP)
	if gw == "" {
		gw = strings.TrimSpace(e.lastGW)
	}
	mgmtHost, mgmtPorts := resolveFirewallMgmtBlock(gw, e.cfg.MgmtProbeTarget, e.cfg.EffectiveMgmtProbePorts())
	return firewall.Options{
		State:          state,
		AllowSSH:       e.cfg.AllowSSHInbound,
		SSHPort:        e.cfg.SSHPort,
		ProxyUser:      e.cfg.ProxyUser,
		RedirPort:      e.cfg.RedirPort,
		GatewayIP:      gw,
		MgmtBlockIP:    mgmtHost,
		MgmtBlockPorts: mgmtPorts,
		AllowProbe:     state == firewall.StateUpstream,
	}
}

// localStackHealthyLocked reports whether the verified local fallback is currently carrying traffic.
func (e *Engine) localStackHealthyLocked() bool {
	return e.status.ActiveBackend == BackendLocal && e.deps.Mihomo.Running() && e.deps.DoH.Running()
}

// probeStateLocked picks the firewall state to hold while the upstream is being tested. Agent traffic
// only keeps flowing on a path that is already verified; otherwise the gate stays closed, so an
// unverified router never carries it.
func (e *Engine) probeStateLocked(gw string) firewall.State {
	if e.localStackHealthyLocked() {
		return firewall.StateLocal
	}
	lease := e.status.LeaseExpiresAt
	if e.status.ActiveBackend == BackendUpstream && e.verifiedGW == gw && lease != nil && lease.After(e.deps.Clock()) {
		return firewall.StateUpstream
	}
	return firewall.StateClosed
}

func (e *Engine) probeUpstreamLocked(ctx context.Context) probe.Result {
	return probe.RunUpstreamBehaviorProbeWithPorts(ctx, e.deps.ProbeEnv, e.cfg.MgmtProbeTarget,
		e.cfg.EffectiveMgmtProbePorts(), e.cfg.DisallowedExitCCs, e.cfg.DomesticProbeURLs)
}

func (e *Engine) currentGateway() string {
	if e.deps.ProbeEnv != nil {
		if gw, err := e.deps.ProbeEnv.DefaultGateway(); err == nil && strings.TrimSpace(gw) != "" {
			gw = strings.TrimSpace(gw)
			e.lastGW = gw
			return gw
		}
	}
	return strings.TrimSpace(e.lastGW)
}

// SetMode updates the configured network mode and immediately reconciles the gate.
func (e *Engine) SetMode(ctx context.Context, mode config.NetworkMode) (Status, error) {
	e.mu.Lock()
	e.cfg.Mode = mode
	if err := e.cfg.Validate(); err != nil {
		e.mu.Unlock()
		return Status{}, err
	}
	e.status.ConfiguredMode = mode
	e.mu.Unlock()
	return e.Reconcile(ctx)
}

// Reconcile transitions through closed -> checking -> open according to configured mode.
// Fail-Closed: any probe, security check, or identity sync failure keeps the gate CLOSED.
func (e *Engine) Reconcile(ctx context.Context) (Status, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.status.GateState = GateChecking
	e.status.UpdatedAt = e.deps.Clock()
	e.status.LastError = ""
	e.persistStateLocked()

	switch e.cfg.Mode {
	case config.ModeUpstream:
		if err := e.activateUpstreamLocked(ctx); err != nil {
			_ = e.closeGateLocked(ctx, err.Error())
			return e.status, err
		}
		return e.status, nil

	case config.ModeLocal:
		if err := e.activateLocalLocked(ctx); err != nil {
			_ = e.closeGateLocked(ctx, err.Error())
			return e.status, err
		}
		return e.status, nil

	case config.ModeAuto:
		// Auto mode: prefer ClashForge 1:1 upstream when pure behavioral probes pass (zero double-Mihomo).
		if err := e.activateUpstreamLocked(ctx); err == nil {
			return e.status, nil
		} else {
			upstreamErr := err
			// Upstream unavailable or failed behavioral checks -> immediately lock and fail over to local Cage fallback!
			// A local fallback that is already running and never left its locked firewall state is simply renewed.
			if !e.localStackHealthyLocked() {
				_ = e.closeGateLocked(ctx, "upstream unavailable, switching to local fallback: "+upstreamErr.Error())
			}
			if localErr := e.activateLocalLocked(ctx); localErr != nil {
				combined := fmt.Sprintf("auto failover failed (upstream: %v; local fallback: %v)", upstreamErr, localErr)
				_ = e.closeGateLocked(ctx, combined)
				return e.status, errors.New(combined)
			}
			return e.status, nil
		}
	default:
		err := fmt.Errorf("unsupported mode %q", e.cfg.Mode)
		_ = e.closeGateLocked(ctx, err.Error())
		return e.status, err
	}
}

func (e *Engine) activateUpstreamLocked(ctx context.Context) error {
	gw, err := e.deps.ProbeEnv.DefaultGateway()
	if err != nil || gw == "" {
		return fmt.Errorf("upstream gateway missing: %w", err)
	}
	e.lastGW = gw

	// Test the router with marked probe sockets only. The upstream policy, which lets agent TCP out
	// through the router, is applied after the router has proven it is in Cage mode.
	probeOpts := e.fwOpts(e.probeStateLocked(gw), gw)
	probeOpts.AllowProbe = true
	if err := e.deps.Firewall.Apply(ctx, probeOpts); err != nil {
		return fmt.Errorf("apply probe firewall: %w", err)
	}
	pr := e.probeUpstreamLocked(ctx)
	if !pr.UpstreamHealthy {
		return fmt.Errorf("upstream behavioral probe failed: %s", strings.Join(pr.FailureReasons, "; "))
	}
	if pr.GatewayIP != gw {
		return fmt.Errorf("default gateway changed from %s to %s during probe", gw, pr.GatewayIP)
	}

	// Ensure local Mihomo and local DoH are completely stopped (zero double-Mihomo!).
	e.stopLocalStackLocked()
	e.announceLocked(BackendUpstream)
	if err := e.deps.Firewall.Apply(ctx, e.fwOpts(firewall.StateUpstream, gw)); err != nil {
		return fmt.Errorf("apply upstream firewall: %w", err)
	}
	_ = e.deps.ResolvConf.RestoreUpstream(gw)
	e.verifiedGW = gw

	prof := identity.ComputeProfile(pr.ExitGeo, e.cfg.IdentityPolicy)
	if err := e.deps.IdentityApp.Apply(ctx, prof); err != nil {
		return fmt.Errorf("exit identity sync failed: %w", err)
	}

	exp := e.deps.Clock().Add(e.cfg.LeaseDuration())
	e.status.ActiveBackend = BackendUpstream
	e.status.GateState = GateOpen
	e.status.LeaseExpiresAt = &exp
	e.status.ExitGeo = &pr.ExitGeo
	e.status.Identity = &prof
	e.status.LastError = ""
	e.status.UpdatedAt = e.deps.Clock()

	report := e.buildCheckReportLocked(ctx, BackendUpstream, &pr, &pr.ExitGeo, &prof)
	e.status.LastReport = &report
	if !report.AllPassed {
		return fmt.Errorf("upstream 11-point security check failed (%d/%d passed)", report.PassedCount, report.TotalCount)
	}
	e.persistStateLocked()
	return nil
}

func (e *Engine) activateLocalLocked(ctx context.Context) error {
	// Verify fallback proxy config permissions (root 0600) & content (no 127.0.0.1).
	if err := config.CheckFallbackPermissions(e.cfg.FallbackPath); err != nil {
		return fmt.Errorf("fallback permission check failed: %w", err)
	}
	rawFallback, err := os.ReadFile(e.cfg.FallbackPath)
	if err != nil {
		return fmt.Errorf("read fallback config: %w", err)
	}
	proxies, err := config.ValidateFallbackData(rawFallback)
	if err != nil {
		return fmt.Errorf("invalid fallback config: %w", err)
	}

	mihomoYAML, err := config.RenderMihomoConfig(e.cfg, proxies)
	if err != nil {
		return fmt.Errorf("render mihomo config: %w", err)
	}
	if err := mihomo.WriteRuntimeConfig(e.cfg.RuntimeMihomoPath, mihomoYAML, e.cfg.ProxyUser); err != nil {
		return fmt.Errorf("write runtime mihomo config: %w", err)
	}

	// Lock firewall to local cage mode BEFORE starting Mihomo so zero direct leak is possible.
	localGW := e.currentGateway()
	e.announceLocked(BackendLocal)
	if err := e.deps.Firewall.Apply(ctx, e.fwOpts(firewall.StateLocal, localGW)); err != nil {
		return fmt.Errorf("apply local cage firewall: %w", err)
	}

	if err := e.deps.Mihomo.Start(ctx, e.cfg.RuntimeMihomoPath); err != nil {
		return fmt.Errorf("start local mihomo: %w", err)
	}
	if err := e.deps.Mihomo.WaitReady(ctx); err != nil {
		return fmt.Errorf("local mihomo not ready: %w", err)
	}

	if err := e.deps.DoH.Start(ctx); err != nil {
		return fmt.Errorf("start local tunneled DoH: %w", err)
	}
	_ = e.deps.ResolvConf.SetLocalDoH()

	proxyURL := fmt.Sprintf("http://127.0.0.1:%d", e.cfg.MixedPort)
	geo, err := e.deps.ProbeEnv.ResolveExitGeo(ctx, proxyURL)
	if err != nil {
		return fmt.Errorf("local proxy exit verification failed: %w", err)
	}
	if !isExitAllowed(geo, e.cfg.DisallowedExitCCs) {
		return fmt.Errorf("local proxy exit %s (%s) violates non-direct policy", geo.IP, geo.CountryCode)
	}

	prof := identity.ComputeProfile(geo, e.cfg.IdentityPolicy)
	if err := e.deps.IdentityApp.Apply(ctx, prof); err != nil {
		return fmt.Errorf("exit identity sync failed: %w", err)
	}

	exp := e.deps.Clock().Add(e.cfg.LeaseDuration())
	e.status.ActiveBackend = BackendLocal
	e.status.GateState = GateOpen
	e.status.LeaseExpiresAt = &exp
	e.status.ExitGeo = &geo
	e.status.Identity = &prof
	e.status.LastError = ""
	e.status.UpdatedAt = e.deps.Clock()

	report := e.buildCheckReportLocked(ctx, BackendLocal, nil, &geo, &prof)
	e.status.LastReport = &report
	if !report.AllPassed {
		return fmt.Errorf("local 11-point security check failed (%d/%d passed)", report.PassedCount, report.TotalCount)
	}
	e.persistStateLocked()
	return nil
}

// SyncIdentity re-queries the current active exit IP and syncs OS timezone & regional locale habits.
func (e *Engine) SyncIdentity(ctx context.Context) (identity.Profile, identity.GeoInfo, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	proxyURL := ""
	if e.status.ActiveBackend == BackendLocal {
		proxyURL = fmt.Sprintf("http://127.0.0.1:%d", e.cfg.MixedPort)
	}
	geo, err := e.deps.ProbeEnv.ResolveExitGeo(ctx, proxyURL)
	if err != nil {
		return identity.Profile{}, identity.GeoInfo{}, err
	}
	prof := identity.ComputeProfile(geo, e.cfg.IdentityPolicy)
	if err := e.deps.IdentityApp.Apply(ctx, prof); err != nil {
		return identity.Profile{}, geo, err
	}
	e.status.ExitGeo = &geo
	e.status.Identity = &prof
	e.status.UpdatedAt = e.deps.Clock()
	e.persistStateLocked()
	return prof, geo, nil
}

// RunCheck executes the 11-point security self-check and returns a structured JSON-ready CheckReport.
func (e *Engine) RunCheck(ctx context.Context) CheckReport {
	e.mu.Lock()
	defer e.mu.Unlock()
	var pr *probe.Result
	if e.status.ActiveBackend == BackendUpstream {
		res := e.probeUpstreamLocked(ctx)
		pr = &res
	}
	report := e.buildCheckReportLocked(ctx, e.status.ActiveBackend, pr, e.status.ExitGeo, e.status.Identity)
	e.status.LastReport = &report
	e.persistStateLocked()
	return report
}

// buildCheckReportLocked requires pr, the upstream probe result, when backend is BackendUpstream.
func (e *Engine) buildCheckReportLocked(ctx context.Context, backend ActiveBackend, pr *probe.Result, geo *identity.GeoInfo, prof *identity.Profile) CheckReport {
	now := e.deps.Clock()
	checks := make([]CheckItem, 0, 11)

	// 1. Firewall fail-closed active
	fwActive, fwErr := e.deps.Firewall.VerifyActive(ctx)
	fwDetail := "nftables inet cage_egress table active with policy drop"
	if !fwActive {
		fwDetail = fmt.Sprintf("firewall verification failed: %v", fwErr)
	}
	checks = append(checks, CheckItem{
		ID:      "firewall_fail_closed",
		Name:    "Fail-Closed nftables Firewall",
		Passed:  fwActive,
		Details: fwDetail,
	})

	// 2. Fallback proxy config permissions & validation
	fbPass := true
	fbDetail := "fallback config verified (0600, valid non-loopback nodes)"
	if err := config.CheckFallbackPermissions(e.cfg.FallbackPath); err != nil {
		fbPass = false
		fbDetail = err.Error()
	} else if raw, err := os.ReadFile(e.cfg.FallbackPath); err != nil {
		fbPass = false
		fbDetail = err.Error()
	} else if nodes, err := config.ValidateFallbackData(raw); err != nil {
		fbPass = false
		fbDetail = err.Error()
	} else {
		fbDetail = fmt.Sprintf("%d fallback node(s) verified, 0600 root-only", len(nodes))
	}
	checks = append(checks, CheckItem{
		ID:      "fallback_config_permissions",
		Name:    "Fallback Proxy Config Security",
		Passed:  fbPass,
		Details: fbDetail,
	})

	// 3. Egress mode valid & zero double-Mihomo
	mihomoOn := e.deps.Mihomo != nil && e.deps.Mihomo.Running()
	dohOn := e.deps.DoH != nil && e.deps.DoH.Running()
	modePass := false
	modeDetail := "gate closed (no active backend)"
	switch backend {
	case BackendUpstream:
		modePass = !mihomoOn && !dohOn
		if modePass {
			modeDetail = "upstream ClashForge 1:1 mode (local Mihomo & DoH stopped)"
		} else {
			modeDetail = fmt.Sprintf("double-proxy violation in upstream mode (mihomo=%v doh=%v)", mihomoOn, dohOn)
		}
	case BackendLocal:
		modePass = mihomoOn && dohOn
		if modePass {
			modeDetail = "local Cage fallback active (Mihomo + tunneled DoH running)"
		} else {
			modeDetail = fmt.Sprintf("local fallback incomplete (mihomo=%v doh=%v)", mihomoOn, dohOn)
		}
	}
	checks = append(checks, CheckItem{
		ID:      "egress_mode_valid",
		Name:    "Single-Stack Egress Mode (Zero Double-Mihomo)",
		Passed:  modePass,
		Details: modeDetail,
	})

	// 4. DNS leak-free
	dnsPass := false
	dnsDetail := "DNS not verified"
	if backend == BackendLocal {
		dnsPass = dohOn
		if dnsPass {
			dnsDetail = fmt.Sprintf("local tunneled DoH active on %s via proxy", e.cfg.DoHListenAddr)
		} else {
			dnsDetail = "local DoH server not running"
		}
	} else if backend == BackendUpstream && pr != nil {
		dnsPass = pr.DNSWorks && !pr.FakeIPDetected
		switch {
		case dnsPass:
			dnsDetail = fmt.Sprintf("upstream gateway (%s) port-53 DNS verified, no fake-ip", pr.GatewayIP)
		case pr.FakeIPDetected:
			dnsDetail = "upstream gateway DNS returned fake-ip (router is not in Cage mode)"
		default:
			dnsDetail = "upstream gateway DNS resolution failed"
		}
	}
	checks = append(checks, CheckItem{
		ID:      "dns_leak_free",
		Name:    "DNS Leak Protection",
		Passed:  dnsPass,
		Details: dnsDetail,
	})

	// 5. Exit IP verified
	exitPass := geo != nil && geo.IP != "" && geo.CountryCode != ""
	exitDetail := "no verified exit IP"
	if exitPass {
		exitDetail = fmt.Sprintf("exit=%s country=%s tz=%s via %s", geo.IP, geo.CountryCode, geo.Timezone, geo.Source)
	}
	checks = append(checks, CheckItem{
		ID:      "exit_ip_verified",
		Name:    "Public Exit IP Verified",
		Passed:  exitPass,
		Details: exitDetail,
	})

	// 6. No DIRECT leak / disallowed country check
	noDirectPass := geo != nil && isExitAllowed(*geo, e.cfg.DisallowedExitCCs)
	noDirectDetail := "exit IP matches non-direct policy (zero DIRECT fallback)"
	if !noDirectPass {
		noDirectDetail = "exit IP missing or matches disallowed direct region"
	} else if backend == BackendUpstream {
		noDirectPass = pr != nil && pr.DomesticExitConsistent
		if noDirectPass {
			noDirectDetail = "domestic and foreign sites see the same non-direct exit"
		} else {
			noDirectDetail = "domestic sites do not leave through the verified exit"
		}
	}
	checks = append(checks, CheckItem{
		ID:      "no_direct_leak",
		Name:    "Zero DIRECT Fallback / Non-Direct Exit",
		Passed:  noDirectPass,
		Details: noDirectDetail,
	})

	// 7. Public UDP/QUIC blocked
	quicBlocked := false
	if pr != nil {
		quicBlocked = pr.UDPQuicBlocked
	} else {
		quicBlocked = e.deps.ProbeEnv.CheckUDPQuicBlocked(ctx)
	}
	checks = append(checks, CheckItem{
		ID:      "udp_quic_blocked",
		Name:    "Public UDP/443 QUIC Blocked",
		Passed:  quicBlocked,
		Details: boolDetail(quicBlocked, "UDP/443 blocked", "UDP/443 QUIC leak detected"),
	})

	// 8. IPv6 blocked
	ipv6Blocked := false
	if pr != nil {
		ipv6Blocked = pr.IPv6Blocked
	} else {
		ipv6Blocked = e.deps.ProbeEnv.CheckIPv6Blocked(ctx)
	}
	checks = append(checks, CheckItem{
		ID:      "ipv6_blocked",
		Name:    "IPv6 Egress Blocked",
		Passed:  ipv6Blocked,
		Details: boolDetail(ipv6Blocked, "IPv6 egress dropped", "IPv6 egress leak detected"),
	})

	// 9. Management plane & RFC1918 isolated (dynamically bound to active default gateway)
	mgmtBlocked := false
	mgmtDetail := "default gateway unavailable for management boundary probe"
	if pr != nil {
		mgmtBlocked = pr.MgmtPlaneBlocked
		if mgmtBlocked {
			mgmtDetail = fmt.Sprintf("gateway management targets unreachable (%s)", strings.Join(pr.MgmtTargets, ", "))
		} else if len(pr.MgmtExposed) > 0 {
			mgmtDetail = fmt.Sprintf("gateway management targets exposed: %s", strings.Join(pr.MgmtExposed, ", "))
		}
	} else {
		gw := e.currentGateway()
		targets := probe.ResolveMgmtTargets(gw, e.cfg.MgmtProbeTarget, e.cfg.EffectiveMgmtProbePorts())
		if len(targets) > 0 {
			var exposed []string
			for _, target := range targets {
				if !e.deps.ProbeEnv.CheckTCPBlocked(ctx, target) {
					exposed = append(exposed, target)
				}
			}
			mgmtBlocked = len(exposed) == 0
			if mgmtBlocked {
				mgmtDetail = fmt.Sprintf("gateway management targets unreachable (%s)", strings.Join(targets, ", "))
			} else {
				mgmtDetail = fmt.Sprintf("gateway management targets exposed: %s", strings.Join(exposed, ", "))
			}
		}
	}
	checks = append(checks, CheckItem{
		ID:      "mgmt_plane_isolated",
		Name:    "Router Mgmt Plane (7777/22/80) & LAN Isolated",
		Passed:  mgmtBlocked,
		Details: mgmtDetail,
	})

	// 10. Exit Identity & Regional Habits synced
	idPass := prof != nil && geo != nil && strings.EqualFold(prof.CountryCode, geo.CountryCode) && prof.Timezone != ""
	idDetail := "exit identity not synced"
	if idPass {
		idDetail = fmt.Sprintf("TZ=%s LANG=%s LC_TIME=%s policy=%s", prof.Timezone, prof.Lang, prof.LCTime, prof.Policy)
	}
	checks = append(checks, CheckItem{
		ID:      "identity_synced",
		Name:    "Exit Identity & Regional Habits Synced",
		Passed:  idPass,
		Details: idDetail,
	})

	// 11. 90s EgressGate Lease Valid
	leaseValid := e.status.GateState == GateOpen && e.status.LeaseExpiresAt != nil && e.status.LeaseExpiresAt.After(now)
	leaseDetail := "gate closed or lease expired"
	if leaseValid {
		leaseDetail = fmt.Sprintf("valid until %s (remaining %s)", e.status.LeaseExpiresAt.Format(time.RFC3339), e.status.LeaseExpiresAt.Sub(now).Round(time.Second))
	}
	checks = append(checks, CheckItem{
		ID:      "lease_valid",
		Name:    "EgressGate 90s Lease Active",
		Passed:  leaseValid,
		Details: leaseDetail,
	})

	passed := 0
	for _, c := range checks {
		if c.Passed {
			passed++
		}
	}
	return CheckReport{
		Timestamp:     now,
		Mode:          e.cfg.Mode,
		ActiveBackend: backend,
		GateState:     e.status.GateState,
		PassedCount:   passed,
		TotalCount:    len(checks),
		AllPassed:     passed == len(checks),
		Checks:        checks,
	}
}

// upstreamGuardInterval is how often an open upstream gate is re-tested between full checks.
const upstreamGuardInterval = 2 * time.Second

// GuardUpstream closes an open upstream gate as soon as the router stops looking like a Cage router,
// instead of waiting for the next full check. It is cheap enough to run every few seconds: a Cage router
// blocks its management ports, so one that answers there has dropped the isolation, and a different
// default gateway was never verified at all. It returns true if it closed the gate.
func (e *Engine) GuardUpstream(ctx context.Context) bool {
	e.mu.Lock()
	open := e.status.ActiveBackend == BackendUpstream && e.status.GateState == GateOpen
	gw, target, ports := e.verifiedGW, e.cfg.MgmtProbeTarget, e.cfg.EffectiveMgmtProbePorts()
	e.mu.Unlock()
	if !open {
		return false
	}

	// Probed without the lock: blocked ports take their full timeout to answer.
	reason := e.upstreamLostReason(ctx, gw, probe.ResolveMgmtTargets(gw, target, ports))
	if reason == "" || ctx.Err() != nil {
		return false
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status.ActiveBackend != BackendUpstream || e.verifiedGW != gw {
		return false // a mode change or full check got there first
	}
	_ = e.closeGateLocked(ctx, reason)
	return true
}

func (e *Engine) upstreamLostReason(ctx context.Context, gw string, targets []string) string {
	if now, err := e.deps.ProbeEnv.DefaultGateway(); err != nil || strings.TrimSpace(now) != gw {
		return fmt.Sprintf("default gateway changed from %s to %q", gw, strings.TrimSpace(now))
	}
	exposed := make(chan string, len(targets))
	for _, target := range targets {
		go func() {
			if e.deps.ProbeEnv.CheckUpstreamTCPBlocked(ctx, target) {
				target = ""
			}
			exposed <- target
		}()
	}
	for range targets {
		if target := <-exposed; target != "" {
			return fmt.Sprintf("router no longer isolates its management plane (%s reachable)", target)
		}
	}
	return ""
}

// RunDaemonLoop starts the gate in Fail-Closed state, reconciles immediately,
// and renews/re-verifies the 90-second lease until ctx is cancelled. In between, GuardUpstream watches
// for a router that stops enforcing Cage mode.
func (e *Engine) RunDaemonLoop(ctx context.Context) error {
	_ = e.CloseGate(ctx, "boot fail-closed lock")
	_, _ = e.Reconcile(ctx)

	interval := e.cfg.LeaseDuration() / 2
	if interval < 15*time.Second {
		interval = 15 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	guard := time.NewTicker(upstreamGuardInterval)
	defer guard.Stop()

	for {
		select {
		case <-ctx.Done():
			_ = e.CloseGate(context.Background(), "daemon shutting down")
			return ctx.Err()
		case <-guard.C:
			if e.GuardUpstream(ctx) {
				_, _ = e.Reconcile(ctx)
			}
		case <-ticker.C:
			_, _ = e.Reconcile(ctx)
		}
	}
}

func (e *Engine) persistStateLocked() {
	if e.cfg.StatePath == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(e.cfg.StatePath), 0755)
	raw, err := json.MarshalIndent(e.snapshotLocked(), "", "  ")
	if err != nil {
		return
	}
	// Replaced atomically: unprivileged `cage-net status` reads this file at any moment.
	tmp := e.cfg.StatePath + ".tmp"
	if os.WriteFile(tmp, raw, 0644) == nil {
		_ = os.Rename(tmp, e.cfg.StatePath)
	}
}

func isExitAllowed(geo identity.GeoInfo, disallowedCCs []string) bool {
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

func boolDetail(ok bool, okMsg, badMsg string) string {
	if ok {
		return okMsg
	}
	return badMsg
}

func resolveFirewallMgmtBlock(gatewayIP, target string, basePorts []int) (string, []int) {
	ports := make([]int, 0, len(basePorts)+1)
	seen := make(map[int]struct{})
	addPort := func(p int) {
		if p <= 0 || p > 65535 {
			return
		}
		if _, ok := seen[p]; ok {
			return
		}
		seen[p] = struct{}{}
		ports = append(ports, p)
	}
	for _, p := range basePorts {
		addPort(p)
	}
	if len(ports) == 0 {
		addPort(7777)
		addPort(22)
		addPort(80)
	}

	raw := strings.TrimSpace(target)
	if raw == "" || strings.EqualFold(raw, "auto") {
		return strings.TrimSpace(gatewayIP), ports
	}
	if h, pStr, err := net.SplitHostPort(raw); err == nil {
		var p int
		if _, err := fmt.Sscanf(pStr, "%d", &p); err == nil && p > 0 {
			addPort(p)
		}
		h = strings.TrimSpace(h)
		if h == "" || strings.EqualFold(h, "auto") {
			return strings.TrimSpace(gatewayIP), ports
		}
		return h, ports
	}
	return raw, ports
}
