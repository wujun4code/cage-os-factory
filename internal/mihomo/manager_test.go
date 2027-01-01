//go:build !windows

package mihomo

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const testConfig = `proxies:
  - {name: jp, type: anytls, server: node.example.net, port: 443, password: s3cret-pw, reality-opts: {short-id: ab12cd}}
`

// asRoot simulates the root daemon and records ownership changes.
func asRoot(t *testing.T) map[string][2]int {
	t.Helper()
	owned := map[string][2]int{}
	oldEUID, oldLookup, oldChown := geteuid, lookupUser, chown
	t.Cleanup(func() { geteuid, lookupUser, chown = oldEUID, oldLookup, oldChown })
	geteuid = func() int { return 0 }
	lookupUser = func(name string) (*user.User, error) {
		if name != "cage-proxy" {
			return nil, user.UnknownUserError(name)
		}
		return &user.User{Uid: "990", Gid: "991"}, nil
	}
	chown = func(path string, uid, gid int) error {
		base := filepath.Base(path)
		if strings.HasPrefix(base, ".mihomo-") {
			base = "config"
		}
		owned[base] = [2]int{uid, gid}
		return nil
	}
	return owned
}

func mode(t *testing.T, path string) fs.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

func TestRuntimeFiles_OwnedByProxyUserAndHiddenFromOthers(t *testing.T) {
	owned := asRoot(t)
	cfg := filepath.Join(t.TempDir(), "run", "mihomo.yaml")
	if err := os.MkdirAll(filepath.Dir(cfg), 0755); err != nil {
		t.Fatal(err)
	}
	// A file left behind with loose permissions must not keep them.
	if err := os.WriteFile(cfg, []byte("old"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeConfig(cfg, []byte(testConfig), "cage-proxy"); err != nil {
		t.Fatal(err)
	}
	own, err := resolveOwnership("cage-proxy")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(filepath.Dir(cfg), "mihomo-home")
	if err := prepareHomeDir(home, own); err != nil {
		t.Fatal(err)
	}
	if m := mode(t, cfg); m != 0600 {
		t.Errorf("config mode %o, want 600", m)
	}
	if m := mode(t, home); m != 0700 {
		t.Errorf("home mode %o, want 700", m)
	}
	want := [2]int{990, 991}
	if owned["config"] != want || owned["mihomo-home"] != want {
		t.Errorf("expected both paths owned by cage-proxy, got %v", owned)
	}
	cmd := exec.Command("true")
	configureCredential(cmd, own)
	if c := cmd.SysProcAttr.Credential; c.Uid != 990 || c.Gid != 991 {
		t.Errorf("mihomo would run as %d:%d", c.Uid, c.Gid)
	}
}

func TestRootDaemon_RefusesMissingProxyUser(t *testing.T) {
	asRoot(t)
	var unknown user.UnknownUserError
	if err := WriteRuntimeConfig(filepath.Join(t.TempDir(), "m.yaml"), nil, "nobody-here"); !errors.As(err, &unknown) {
		t.Fatalf("expected unknown user error, got %v", err)
	}
}

func startFake(t *testing.T, script string) (error, string) {
	t.Helper()
	dir := t.TempDir()
	bin, cfg := filepath.Join(dir, "mihomo"), filepath.Join(dir, "mihomo.yaml")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := WriteRuntimeConfig(cfg, []byte(testConfig), ""); err != nil {
		t.Fatal(err)
	}
	m := NewManager(bin, 1, "") // nothing listens on port 1
	if err := m.Start(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return m.WaitReady(ctx), dir
}

func TestWaitReady_ReportsMihomoOutputWithSecretsMasked(t *testing.T) {
	err, dir := startFake(t, `echo "args=$* home=$HOME cwd=$(pwd)"; echo "fatal: node.example.net s3cret-pw ab12cd refused" >&2; exit 1`)
	if err == nil {
		t.Fatal("expected failure")
	}
	home := filepath.Join(dir, "mihomo-home")
	for _, want := range []string{"mihomo exited before listening", "-d " + home + " -f ", "home=" + home, "cwd=" + home, "fatal: *** *** *** refused"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

func TestTailBuffer_KeepsOnlyWholeRecentLines(t *testing.T) {
	var b tailBuffer
	for i := 0; i < 500; i++ {
		_, _ = b.Write([]byte("0123456789 filler line\n"))
	}
	_, _ = b.Write([]byte("last\n"))
	out := b.String()
	if len(out) > outputTailBytes || !strings.HasPrefix(out, "0123456789") || !strings.HasSuffix(out, "last") {
		t.Fatalf("unexpected tail (%d bytes): %.40q", len(out), out)
	}
}
