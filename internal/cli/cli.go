package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/wujun4code/cage-os-factory/internal/config"
	"github.com/wujun4code/cage-os-factory/internal/gate"
)

const Version = "1.0.0"

func Run(args []string, defaultToDaemon bool, stdout, stderr io.Writer) int {
	configPath := config.DefaultConfigPath
	// Extract optional global --config flag before subcommand
	if len(args) >= 2 && (args[0] == "--config" || args[0] == "-c") {
		configPath = args[1]
		args = args[2:]
	}

	if len(args) == 0 {
		if defaultToDaemon {
			args = []string{"daemon"}
		} else {
			printUsage(stdout)
			return 0
		}
	}

	cmd := args[0]
	subArgs := args[1:]

	switch cmd {
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "cage-net %s\n", Version)
		return 0
	case "help", "--help", "-h":
		printUsage(stdout)
		return 0
	case "daemon":
		return runDaemon(configPath, stdout, stderr)
	case "status":
		return runStatus(configPath, subArgs, stdout, stderr)
	case "mode":
		return runMode(configPath, subArgs, stdout, stderr)
	case "check":
		return runCheck(configPath, subArgs, stdout, stderr)
	case "sync-identity":
		return runSyncIdentity(configPath, subArgs, stdout, stderr)
	case "gate":
		return runGate(configPath, subArgs, stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n", cmd)
		printUsage(stderr)
		return 2
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, `cage-net — Fail-Closed EgressGate & ClashForge 1:1 Network Guardian

Usage:
  cage-net [--config /etc/cage-net/config.yaml] <command> [flags]

Commands:
  status [--json]             Show current EgressGate state, backend, exit IP, and identity
  mode <auto|local|upstream>  Switch egress mode and reconcile immediately
  check [--json]              Run the 11-point Cage security self-check
  sync-identity [--json]      Sync OS timezone and regional locale habits to active exit IP
  gate <open|close>           Force-open (reconcile + verify) or Fail-Closed lock the gate
  daemon                      Run the cage-netd guardian loop (90s lease renewal)
  version                     Print version`)
}

func runDaemon(configPath string, stdout, stderr io.Writer) int {
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "load config failed: %v\n", err)
		return 1
	}
	engine := gate.NewEngine(cfg, gate.Dependencies{})
	ctrl := NewControlServer(cfg.SocketPath, configPath, engine)
	if err := ctrl.Start(); err != nil {
		fmt.Fprintf(stderr, "warning: control socket unavailable: %v\n", err)
	}
	defer ctrl.Stop()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(stdout, "cage-netd %s starting (mode=%s policy=%s lease=%ds)\n",
		Version, cfg.Mode, cfg.IdentityPolicy, cfg.LeaseSeconds)

	if err := engine.RunDaemonLoop(ctx); err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "daemon exited with error: %v\n", err)
		return 1
	}
	return 0
}

func runStatus(configPath string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, _ := config.Load(configPath)
	var st gate.Status
	if data, code, err := callDaemon(cfg.SocketPath, "GET", "/status", nil); err == nil && code == 200 {
		_ = json.Unmarshal(data, &st)
	} else if raw, err := os.ReadFile(cfg.StatePath); err == nil {
		_ = json.Unmarshal(raw, &st)
	} else {
		st = gate.Status{
			ConfiguredMode: cfg.Mode,
			ActiveBackend:  gate.BackendNone,
			GateState:      gate.GateClosed,
			LastError:      "cage-netd not running or state not yet initialized",
		}
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(st)
		return 0
	}

	fmt.Fprintf(stdout, "Gate State     : %s\n", strings.ToUpper(string(st.GateState)))
	fmt.Fprintf(stdout, "Configured Mode: %s\n", st.ConfiguredMode)
	fmt.Fprintf(stdout, "Active Backend : %s\n", st.ActiveBackend)
	fmt.Fprintf(stdout, "Local Mihomo   : %v\n", st.MihomoRunning)
	fmt.Fprintf(stdout, "Local DoH      : %v\n", st.DoHRunning)
	if st.LeaseExpiresAt != nil {
		fmt.Fprintf(stdout, "Lease Expires  : %s\n", st.LeaseExpiresAt.Format("2006-01-02 15:04:05 MST"))
	}
	if st.ExitGeo != nil {
		fmt.Fprintf(stdout, "Exit IP        : %s (%s / %s, via %s)\n",
			st.ExitGeo.IP, st.ExitGeo.CountryCode, st.ExitGeo.City, st.ExitGeo.Source)
	}
	if st.Identity != nil {
		fmt.Fprintf(stdout, "Identity Sync  : TZ=%s LANG=%s LC_TIME=%s (%s)\n",
			st.Identity.Timezone, st.Identity.Lang, st.Identity.LCTime, st.Identity.Policy)
	}
	if st.LastReport != nil {
		fmt.Fprintf(stdout, "Security Check : %d/%d passed\n", st.LastReport.PassedCount, st.LastReport.TotalCount)
	}
	if st.LastError != "" {
		fmt.Fprintf(stdout, "Last Notice    : %s\n", st.LastError)
	}
	return 0
}

func runMode(configPath string, args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: cage-net mode <auto|local|upstream>")
		return 2
	}
	mode := config.NetworkMode(strings.ToLower(strings.TrimSpace(args[0])))
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(stderr, "load config failed: %v\n", err)
		return 1
	}
	cfg.Mode = mode
	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "%v\n", err)
		return 2
	}

	if data, code, err := callDaemon(cfg.SocketPath, "POST", "/mode", map[string]any{"mode": mode}); err == nil {
		fmt.Fprintf(stdout, "%s\n", string(data))
		if code >= 400 {
			return 1
		}
		return 0
	}

	if err := config.Save(configPath, cfg); err != nil {
		fmt.Fprintf(stderr, "save config failed: %v\n", err)
		return 1
	}
	engine := gate.NewEngine(cfg, gate.Dependencies{})
	st, err := engine.Reconcile(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "reconcile failed (gate remains CLOSED): %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "mode=%s active_backend=%s gate=%s\n", st.ConfiguredMode, st.ActiveBackend, st.GateState)
	return 0
}

func runCheck(configPath string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, _ := config.Load(configPath)
	var report gate.CheckReport
	if data, code, err := callDaemon(cfg.SocketPath, "GET", "/check", nil); err == nil && code == 200 {
		_ = json.Unmarshal(data, &report)
	} else {
		// Fall back to cached report if non-root, or run directly
		if os.Geteuid() != 0 {
			if raw, err := os.ReadFile(cfg.StatePath); err == nil {
				var st gate.Status
				if json.Unmarshal(raw, &st) == nil && st.LastReport != nil {
					report = *st.LastReport
				}
			}
		}
		if report.TotalCount == 0 {
			engine := gate.NewEngine(cfg, gate.Dependencies{})
			report = engine.RunCheck(context.Background())
		}
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
	} else {
		fmt.Fprintf(stdout, "Cage 11-Point Security Self-Check (%d/%d passed | gate=%s backend=%s)\n",
			report.PassedCount, report.TotalCount, report.GateState, report.ActiveBackend)
		for i, c := range report.Checks {
			mark := "PASS"
			if !c.Passed {
				mark = "FAIL"
			}
			fmt.Fprintf(stdout, "  [%2d] %-4s %-42s %s\n", i+1, mark, c.Name, c.Details)
		}
	}
	if !report.AllPassed {
		return 1
	}
	return 0
}

func runSyncIdentity(configPath string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("sync-identity", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "output JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	cfg, _ := config.Load(configPath)
	if data, code, err := callDaemon(cfg.SocketPath, "POST", "/sync-identity", nil); err == nil {
		if code >= 400 {
			fmt.Fprintf(stderr, "sync-identity failed: %s\n", string(data))
			return 1
		}
		fmt.Fprintf(stdout, "%s\n", string(data))
		return 0
	}

	engine := gate.NewEngine(cfg, gate.Dependencies{})
	prof, geo, err := engine.SyncIdentity(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "sync-identity failed: %v\n", err)
		return 1
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(map[string]any{"profile": prof, "geo": geo})
	} else {
		fmt.Fprintf(stdout, "Exit=%s (%s) -> TZ=%s LANG=%s LC_TIME=%s\n",
			geo.IP, geo.CountryCode, prof.Timezone, prof.Lang, prof.LCTime)
	}
	return 0
}

func runGate(configPath string, args []string, stdout, stderr io.Writer) int {
	if len(args) < 1 {
		fmt.Fprintln(stderr, "usage: cage-net gate <open|close>")
		return 2
	}
	action := strings.ToLower(strings.TrimSpace(args[0]))
	if action != "open" && action != "close" {
		fmt.Fprintln(stderr, "usage: cage-net gate <open|close>")
		return 2
	}
	cfg, _ := config.Load(configPath)
	if data, code, err := callDaemon(cfg.SocketPath, "POST", "/gate", map[string]any{"action": action}); err == nil {
		fmt.Fprintf(stdout, "%s\n", string(data))
		if code >= 400 {
			return 1
		}
		return 0
	}

	engine := gate.NewEngine(cfg, gate.Dependencies{})
	if action == "close" {
		if err := engine.CloseGate(context.Background(), "manual close"); err != nil {
			fmt.Fprintf(stderr, "gate close failed: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, "Gate is now CLOSED (Fail-Closed locked).")
		return 0
	}
	st, err := engine.Reconcile(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "gate open failed (remains CLOSED): %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Gate is OPEN (backend=%s exit=%v)\n", st.ActiveBackend, st.ExitGeo)
	return 0
}
