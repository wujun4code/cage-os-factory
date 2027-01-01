package exporter

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestBuildPlan_AllFormatsAndModes(t *testing.T) {
	dir := t.TempDir()
	diskPath := filepath.Join(dir, "source.qcow2")
	writeFakeQCOW2(t, diskPath)

	linuxCaps := HostCapabilities{
		HostOS:     "linux",
		HasQemuImg: true,
		HasLosetup: true,
		HasBash:    true,
	}

	// Test every format individually and all 6 combined across clean/migrate & cage-os/plain & skip-clean.
	allFormats := AllFormats()
	for _, f := range allFormats {
		for _, mode := range []CleanMode{ModeClean, ModeMigrate} {
			for _, netMode := range []NetworkMode{NetworkCageOS, NetworkPlain} {
				plan, _, err := BuildPlanWithCapabilities(ExportOptions{
					InputPath: diskPath,
					OutputDir: filepath.Join(dir, "out-"+string(f)),
					Formats:   []Format{f},
					Mode:      mode,
					Network:   netMode,
					DryRun:    true,
				}, linuxCaps)
				if err != nil {
					t.Fatalf("BuildPlan(%s, %s, %s) failed: %v", f, mode, netMode, err)
				}
				if len(plan.Outputs) != 1 || plan.Outputs[0] != "source"+f.FileExtension() {
					t.Fatalf("unexpected outputs for %s: %v", f, plan.Outputs)
				}
				if len(plan.Steps) < 4 {
					t.Fatalf("expected >=4 plan steps for %s, got %d", f, len(plan.Steps))
				}
				var buf bytes.Buffer
				FormatPlan(&buf, plan, "")
				if !strings.Contains(buf.String(), "cage-export execution plan") {
					t.Fatalf("unexpected FormatPlan output")
				}
			}
		}
	}

	// Combined multi-format export with --skip-clean
	comboPlan, _, err := BuildPlanWithCapabilities(ExportOptions{
		InputPath: diskPath,
		OutputDir: filepath.Join(dir, "out-all"),
		Name:      "my-cage-vm",
		Formats:   allFormats,
		SkipClean: true,
		DryRun:    true,
	}, HostCapabilities{
		HostOS:     "windows",
		HasWSL:     true,
		WSLDistros: []string{"Ubuntu"},
	})
	if err != nil {
		t.Fatalf("combined BuildPlan failed: %v", err)
	}
	if len(comboPlan.Outputs) != 6 {
		t.Fatalf("expected 6 outputs, got %v", comboPlan.Outputs)
	}
	if len(comboPlan.Scaffolds) != 4 {
		t.Fatalf("expected 4 scaffold scripts (Hyper-V, VirtualBox, KVM, VMware), got %v", comboPlan.Scaffolds)
	}
	foundSkippedClean := false
	for _, s := range comboPlan.Steps {
		if s.Name == "offline-sysprep" && s.Skipped {
			foundSkippedClean = true
		}
	}
	if !foundSkippedClean {
		t.Fatalf("expected offline-sysprep step to be marked Skipped when --skip-clean is set")
	}
}

func TestAlignRawSizeMiBAndSHA256Sums(t *testing.T) {
	if got := AlignRawSizeMiB(0); got != oneMiB {
		t.Fatalf("AlignRawSizeMiB(0) = %d, want %d", got, oneMiB)
	}
	if got := AlignRawSizeMiB(oneMiB); got != oneMiB {
		t.Fatalf("AlignRawSizeMiB(1MiB) = %d, want %d", got, oneMiB)
	}
	if got := AlignRawSizeMiB(oneMiB + 1); got != 2*oneMiB {
		t.Fatalf("AlignRawSizeMiB(1MiB+1) = %d, want %d", got, 2*oneMiB)
	}

	dir := t.TempDir()
	rawPath := filepath.Join(dir, "disk.raw")
	if err := os.WriteFile(rawPath, []byte("hello raw disk"), 0o644); err != nil {
		t.Fatal(err)
	}
	aligned, err := EnsureRawAlignedMiB(rawPath)
	if err != nil {
		t.Fatalf("EnsureRawAlignedMiB: %v", err)
	}
	if aligned != oneMiB {
		t.Fatalf("aligned size = %d, want %d", aligned, oneMiB)
	}

	sumsPath, err := WriteSHA256Sums(dir, []string{"disk.raw"})
	if err != nil {
		t.Fatalf("WriteSHA256Sums: %v", err)
	}
	content, err := os.ReadFile(sumsPath)
	if err != nil {
		t.Fatal(err)
	}
	wantSum, _, err := FileSHA256(rawPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), wantSum+"  disk.raw\n") {
		t.Fatalf("unexpected SHA256SUMS.txt:\n%s", string(content))
	}
}

func TestGenerateScaffolds_SyntaxVerification(t *testing.T) {
	dir := t.TempDir()
	written, err := GenerateScaffolds(dir, ScaffoldConfig{
		VMName:      "clean-cage-01",
		Arch:        "amd64",
		CPUs:        4,
		MemoryGB:    8,
		Username:    "agent",
		NetworkMode: NetworkCageOS,
		Formats:     AllFormats(),
	})
	if err != nil {
		t.Fatalf("GenerateScaffolds failed: %v", err)
	}
	if len(written) != 4 {
		t.Fatalf("expected 4 scaffold files, got %v", written)
	}

	// Verify Import-HyperV.ps1 starts with UTF-8 BOM and uses CRLF line endings
	ps1Path := filepath.Join(dir, "Import-HyperV.ps1")
	ps1Bytes, err := os.ReadFile(ps1Path)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps1Bytes) < 3 || ps1Bytes[0] != 0xEF || ps1Bytes[1] != 0xBB || ps1Bytes[2] != 0xBF {
		t.Fatalf("Import-HyperV.ps1 missing UTF-8 BOM")
	}
	if !strings.Contains(string(ps1Bytes), "\r\n") {
		t.Fatalf("Import-HyperV.ps1 should use CRLF line endings for PowerShell 5.1")
	}

	// On Windows, verify Import-HyperV.ps1 with the real Windows PowerShell 5.1 AST parser!
	if runtime.GOOS == "windows" {
		if psExe, lookErr := exec.LookPath("powershell.exe"); lookErr == nil {
			checkCmd := "$tokens=$null; $errors=$null; " +
				"[System.Management.Automation.Language.Parser]::ParseFile('" + ps1Path + "', [ref]$tokens, [ref]$errors) | Out-Null; " +
				"if ($errors.Count -gt 0) { $errors | ForEach-Object { Write-Error $_.Message }; exit 1 }"
			out, runErr := exec.Command(psExe, "-NoProfile", "-Command", checkCmd).CombinedOutput()
			if runErr != nil {
				t.Fatalf("PowerShell 5.1 AST validation failed on Import-HyperV.ps1: %v\n%s", runErr, string(out))
			}
		}
	}

	// Verify bash syntax on generated shell scripts & scripts/export/cage-export-clean.sh if bash/sh is available
	shellBin := findBashExecutable()
	if shellBin != "" {
		cleanScript, err := ResolveCleanScript("")
		if err != nil {
			t.Fatalf("ResolveCleanScript: %v", err)
		}
		for _, script := range []string{
			cleanScript,
			filepath.Join(dir, "Import-VirtualBox.sh"),
			filepath.Join(dir, "Start-KVM.sh"),
		} {
			out, runErr := exec.Command(shellBin, "-n", script).CombinedOutput()
			if runErr != nil {
				t.Fatalf("bash -n syntax check failed for %s: %v\n%s", script, runErr, string(out))
			}
		}
	}
}

func findBashExecutable() string {
	for _, cand := range []string{
		"bash",
		`D:\DevTools\git\usr\bin\sh.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
	} {
		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
		if fileExists(cand) {
			return cand
		}
	}
	return ""
}
