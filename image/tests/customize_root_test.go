//go:build linux

package tests

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The uv installer reads UV_UNMANAGED_INSTALL from its own environment. This runs the script's real
// install line with a stub curl whose "installer" prints the directory it was given.
func TestCustomizeRoot_UvInstallsWhereAgentCanFindIt(t *testing.T) {
	raw, err := os.ReadFile("../scripts/customize-root.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	var install string
	for _, line := range strings.Split(script, "\n") {
		if strings.Contains(line, "astral.sh/uv/install.sh") {
			install = line
		}
	}
	if install == "" {
		t.Fatal("uv install line not found")
	}

	bin := t.TempDir()
	stub := "#!/bin/sh\necho 'echo \"dir=$UV_UNMANAGED_INSTALL\"'\n"
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(stub), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-euo", "pipefail", "-c", install)
	cmd.Env = []string{"PATH=" + bin + ":" + os.Getenv("PATH")}
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "dir=/usr/local/bin" {
		t.Fatalf("installer got %q (err=%v)", out, err)
	}
	if !strings.Contains(script, "\n  test -x /usr/local/bin/uv\n") {
		t.Error("the build must fail when uv is missing from /usr/local/bin")
	}
}
