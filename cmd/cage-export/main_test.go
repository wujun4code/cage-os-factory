package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/exporter"
)

func TestCLI_HelpVersionDoctor(t *testing.T) {
	var out, errBuf bytes.Buffer
	if code := run([]string{"--help"}, &out, &errBuf); code != 0 {
		t.Fatalf("--help exit=%d, stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "cage-export") {
		t.Fatalf("expected usage text, got: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"version"}, &out, &errBuf); code != 0 {
		t.Fatalf("version exit=%d", code)
	}
	if !strings.Contains(out.String(), "cage-export") {
		t.Fatalf("unexpected version output: %s", out.String())
	}

	out.Reset()
	errBuf.Reset()
	if code := run([]string{"doctor", "--json"}, &out, &errBuf); code != 0 {
		t.Fatalf("doctor --json exit=%d, stderr=%s", code, errBuf.String())
	}
	var rep exporter.DoctorReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid doctor JSON: %v\n%s", err, out.String())
	}
	if rep.HostOS == "" || len(rep.Checks) == 0 {
		t.Fatalf("incomplete doctor report: %+v", rep)
	}
}

func TestCLI_DryRunJSONAndValidation(t *testing.T) {
	dir := t.TempDir()
	limaDir := filepath.Join(dir, "claude-cage")
	if err := os.MkdirAll(limaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	hdr := make([]byte, 512)
	copy(hdr[0:4], []byte{'Q', 'F', 'I', 0xfb})
	if err := os.WriteFile(filepath.Join(limaDir, "disk"), hdr, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(limaDir, "ha.pid"), []byte("9999\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Without --force, running Lima VM must fail
	var out, errBuf bytes.Buffer
	if code := run([]string{"--input", limaDir, "--format", "vhdx,ova", "--dry-run"}, &out, &errBuf); code != 1 {
		t.Fatalf("expected exit 1 for running VM without --force, got %d", code)
	}

	// With --force + --dry-run --json, must emit valid Plan JSON
	out.Reset()
	errBuf.Reset()
	code := run([]string{
		"export",
		"--input", limaDir,
		"--format", "vhdx,ova,qcow2",
		"--mode", "clean",
		"--network", "cage-os",
		"--force",
		"--dry-run",
		"--json",
	}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0 for --force --dry-run --json, got %d, stderr=%s", code, errBuf.String())
	}

	var plan exporter.Plan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil {
		t.Fatalf("invalid plan JSON: %v\n%s", err, out.String())
	}
	if len(plan.Outputs) != 3 {
		t.Fatalf("expected 3 planned outputs, got %v", plan.Outputs)
	}

	// Unsupported format must fail with exit code 2
	out.Reset()
	errBuf.Reset()
	if code := run([]string{"--input", limaDir, "--format", "bogus", "--dry-run"}, &out, &errBuf); code != 2 {
		t.Fatalf("expected exit 2 for invalid format, got %d", code)
	}
}
