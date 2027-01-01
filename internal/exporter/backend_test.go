package exporter

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestWindowsToWSLPath(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: `D:\foo\bar`, want: "/mnt/d/foo/bar"},
		{in: `C:\Users\Alice Smith\cage-export\disk.qcow2`, want: "/mnt/c/Users/Alice Smith/cage-export/disk.qcow2"},
		{in: `d:/work/out/`, want: "/mnt/d/work/out"},
		{in: `E:\`, want: "/mnt/e"},
		{in: `\\?\F:\deep\nested\image.vhdx`, want: "/mnt/f/deep/nested/image.vhdx"},
		{in: `/mnt/c/already/posix`, want: "/mnt/c/already/posix"},
		{in: `\\fileserver\share\disk.qcow2`, wantErr: true},
		{in: `relative\path\disk.qcow2`, wantErr: true},
		{in: ``, wantErr: true},
	}

	for _, tc := range cases {
		got, err := WindowsToWSLPath(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("WindowsToWSLPath(%q) = %q, expected error", tc.in, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("WindowsToWSLPath(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("WindowsToWSLPath(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestParseWSLDistroList_UTF16LE(t *testing.T) {
	// Simulate UTF-16LE output from `wsl.exe -l -q`: "Ubuntu-24.04\r\nDebian\r\n"
	ascii := "Ubuntu-24.04\r\nDebian\r\n"
	utf16 := make([]byte, 0, 2+len(ascii)*2)
	utf16 = append(utf16, 0xFF, 0xFE)
	for i := 0; i < len(ascii); i++ {
		utf16 = append(utf16, ascii[i], 0x00)
	}

	got := ParseWSLDistroList(utf16)
	if len(got) != 2 || got[0] != "Ubuntu-24.04" || got[1] != "Debian" {
		t.Fatalf("unexpected distros parsed: %#v", got)
	}

	// Simulate "no installed distributions" message
	errMsg := []byte("Windows Subsystem for Linux has no installed distributions.\r\n")
	if gotEmpty := ParseWSLDistroList(errMsg); len(gotEmpty) != 0 {
		t.Fatalf("expected empty distro list for WSL install notice, got %#v", gotEmpty)
	}
}

func TestSelectBackend_Matrix(t *testing.T) {
	// 1. Linux auto -> native
	b, _, err := SelectBackend(BackendAuto, false, HostCapabilities{HostOS: "linux", HasQemuImg: true, HasLosetup: true}, false)
	if err != nil || b != BackendNative {
		t.Fatalf("linux auto = (%s, %v), want native", b, err)
	}

	// 2. Linux requesting wsl -> error
	if _, _, err := SelectBackend(BackendWSL, false, HostCapabilities{HostOS: "linux"}, false); err == nil {
		t.Fatalf("expected error requesting wsl on linux")
	}

	// 3. Windows auto prefers WSL2 over Docker when both exist
	b, _, err = SelectBackend(BackendAuto, false, HostCapabilities{
		HostOS:      "windows",
		HasWSL:      true,
		WSLDistros:  []string{"Ubuntu-24.04"},
		HasDocker:   true,
		DockerReady: true,
	}, false)
	if err != nil || b != BackendWSL {
		t.Fatalf("windows auto with WSL+Docker = (%s, %v), want wsl", b, err)
	}

	// 4. Windows auto falls back to Docker when WSL has no distros
	b, _, err = SelectBackend(BackendAuto, false, HostCapabilities{
		HostOS:      "windows",
		HasWSL:      true,
		WSLDistros:  nil,
		HasDocker:   true,
		DockerReady: true,
	}, false)
	if err != nil || b != BackendDocker {
		t.Fatalf("windows auto with Docker only = (%s, %v), want docker", b, err)
	}

	// 5. Windows auto with --skip-clean and native qemu-img uses native
	b, _, err = SelectBackend(BackendAuto, true, HostCapabilities{
		HostOS:     "windows",
		HasQemuImg: true,
	}, false)
	if err != nil || b != BackendNative {
		t.Fatalf("windows --skip-clean with qemu-img = (%s, %v), want native", b, err)
	}

	// 6. Windows without WSL/Docker fails on execute, succeeds with warning on dry-run
	if _, _, err := SelectBackend(BackendAuto, false, HostCapabilities{HostOS: "windows"}, false); err == nil {
		t.Fatalf("expected error on windows without WSL or Docker during execute")
	}
	b, warn, err := SelectBackend(BackendAuto, false, HostCapabilities{HostOS: "windows"}, true)
	if err != nil || b != BackendWSL || warn == "" {
		t.Fatalf("expected dry-run fallback to wsl with warning, got (%s, %q, %v)", b, warn, err)
	}
}

func TestWSLAndDockerCommandBuilders(t *testing.T) {
	wsl := &WSLRunner{Distro: "Ubuntu-24.04"}
	cmd := wsl.BuildWSLCommand([]string{"qemu-img", "convert", "-O", "raw", "/mnt/d/in.qcow2", "/mnt/d/out.raw"})
	joined := strings.Join(cmd, " ")
	if joined != "wsl.exe -d Ubuntu-24.04 -u root -- qemu-img convert -O raw /mnt/d/in.qcow2 /mnt/d/out.raw" {
		t.Fatalf("unexpected WSL command: %s", joined)
	}

	tmp := t.TempDir()
	inDir := filepath.Join(tmp, "in")
	outDir := filepath.Join(tmp, "out")
	dr := &DockerRunner{
		Image: "cage-exporter:local",
		Mounts: []DockerMount{
			{HostDir: inDir, ContainerDir: "/work/in", ReadOnly: true},
			{HostDir: outDir, ContainerDir: "/work/out"},
		},
	}
	mapped, err := dr.MapPath(filepath.Join(inDir, "disk.qcow2"))
	if err != nil || mapped != "/work/in/disk.qcow2" {
		t.Fatalf("DockerRunner.MapPath = (%q, %v), want /work/in/disk.qcow2", mapped, err)
	}
	dcmd := dr.BuildDockerCommand([]string{"qemu-img", "convert", "-O", "raw", "/work/in/disk.qcow2", "/work/out/disk.raw"})
	djoined := strings.Join(dcmd, " ")
	if !strings.Contains(djoined, "docker run --rm --privileged") || !strings.Contains(djoined, "--entrypoint qemu-img cage-exporter:local") {
		t.Fatalf("unexpected Docker command: %s", djoined)
	}
}
