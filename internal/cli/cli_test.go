package cli

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/wujun4code/cage-os-factory/internal/fingerprint"
)

func TestCLIFingerprintGenerateAndQEMUArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{"fingerprint", "--json"}, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr=%s)", code, stderr.String())
	}
	var prof fingerprint.Profile
	if err := json.Unmarshal(stdout.Bytes(), &prof); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, stdout.String())
	}
	if err := fingerprint.ValidateProfile(prof); err != nil {
		t.Fatalf("generated profile invalid: %v", err)
	}

	stdout.Reset()
	stderr.Reset()
	code = Run([]string{"fingerprint", "--qemu-args"}, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 for --qemu-args, got %d (stderr=%s)", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "-uuid ") || !strings.Contains(out, "-smbios type=1,") || !strings.Contains(out, "-smbios type=2,") || !strings.Contains(out, "-smbios type=3,") {
		t.Fatalf("unexpected --qemu-args output: %s", out)
	}
}

func TestCLIResetIdentityDryRun(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"reset-identity",
		"--dry-run",
		"--hostname", "b850ilt-9k4m2a",
		"--machine-id", "abcdef0123456789abcdef0123456789",
		"--json",
	}, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("expected exit 0 for dry-run, got %d (stderr=%s)", code, stderr.String())
	}
	var res fingerprint.ResetResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("invalid json output: %v\n%s", err, stdout.String())
	}
	if !res.DryRun || res.NewHostname != "b850ilt-9k4m2a" || res.NewMachineID != "abcdef0123456789abcdef0123456789" {
		t.Fatalf("unexpected dry-run result: %+v", res)
	}
}
