package exporter

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func writeFakeQCOW2(t *testing.T, path string) {
	t.Helper()
	hdr := make([]byte, 512)
	copy(hdr[0:4], []byte{'Q', 'F', 'I', 0xfb})
	if err := os.WriteFile(path, hdr, 0o600); err != nil {
		t.Fatalf("write fake qcow2 %s: %v", path, err)
	}
}

func TestDetectSource_LimaV2AndRunningGuard(t *testing.T) {
	dir := t.TempDir()
	limaDir := filepath.Join(dir, "claude-cage")
	if err := os.MkdirAll(limaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeQCOW2(t, filepath.Join(limaDir, "disk"))
	limaYAML := "arch: aarch64\ncpus: 6\nmemory: \"8GiB\"\n"
	if err := os.WriteFile(filepath.Join(limaDir, "lima.yaml"), []byte(limaYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := DetectSource(limaDir, false)
	if err != nil {
		t.Fatalf("DetectSource failed: %v", err)
	}
	if info.Kind != SourceLimaDir {
		t.Fatalf("expected SourceLimaDir, got %s", info.Kind)
	}
	if info.DiskFormat != DiskFormatQCOW2 {
		t.Fatalf("expected qcow2 magic detection, got %s", info.DiskFormat)
	}
	if info.DetectedArch != "arm64" || info.DetectedCPUs != 6 || info.DetectedMemoryGB != 8 {
		t.Fatalf("unexpected lima metadata: %+v", info)
	}
	if info.HasBackingChain {
		t.Fatalf("expected single disk without backing chain")
	}

	// Simulate running VM via ha.pid
	if err := os.WriteFile(filepath.Join(limaDir, "ha.pid"), []byte("12345\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DetectSource(limaDir, false); err == nil {
		t.Fatalf("expected error when ha.pid indicates running VM without --force")
	} else if !strings.Contains(err.Error(), "ha.pid") {
		t.Fatalf("expected error mentioning ha.pid, got: %v", err)
	}

	// With --force it must succeed
	forced, err := DetectSource(limaDir, true)
	if err != nil {
		t.Fatalf("expected DetectSource with --force to succeed, got: %v", err)
	}
	if len(forced.RunningEvidence) == 0 {
		t.Fatalf("expected RunningEvidence to be populated")
	}
}

func TestDetectSource_LegacyDiffdiskAndBasedisk(t *testing.T) {
	dir := t.TempDir()
	limaDir := filepath.Join(dir, "legacy-cage")
	if err := os.MkdirAll(limaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeQCOW2(t, filepath.Join(limaDir, "diffdisk"))
	writeFakeQCOW2(t, filepath.Join(limaDir, "basedisk"))

	info, err := DetectSource(limaDir, false)
	if err != nil {
		t.Fatalf("DetectSource failed: %v", err)
	}
	if info.Kind != SourceLimaDir {
		t.Fatalf("expected SourceLimaDir, got %s", info.Kind)
	}
	if !info.HasBackingChain {
		t.Fatalf("expected HasBackingChain=true for diffdisk+basedisk")
	}
	if filepath.Base(info.DiskPath) != "diffdisk" || filepath.Base(info.BaseDiskPath) != "basedisk" {
		t.Fatalf("unexpected paths: disk=%s base=%s", info.DiskPath, info.BaseDiskPath)
	}
}

func TestDetectSource_StandaloneDisks(t *testing.T) {
	dir := t.TempDir()

	// VHDX magic
	vhdxPath := filepath.Join(dir, "test.vhdx")
	vhdxHdr := make([]byte, 512)
	copy(vhdxHdr[0:8], []byte("vhdxfile"))
	_ = os.WriteFile(vhdxPath, vhdxHdr, 0o600)

	// VMDK magic
	vmdkPath := filepath.Join(dir, "test.vmdk")
	vmdkHdr := make([]byte, 512)
	copy(vmdkHdr[0:4], []byte("KDMV"))
	_ = os.WriteFile(vmdkPath, vmdkHdr, 0o600)

	// VDI magic at 0x40
	vdiPath := filepath.Join(dir, "test.vdi")
	vdiHdr := make([]byte, 512)
	binary.LittleEndian.PutUint32(vdiHdr[0x40:0x44], 0xbeda107f)
	_ = os.WriteFile(vdiPath, vdiHdr, 0o600)

	// Raw disk
	rawPath := filepath.Join(dir, "test.img")
	rawHdr := make([]byte, 512)
	rawHdr[510] = 0x55
	rawHdr[511] = 0xaa
	_ = os.WriteFile(rawPath, rawHdr, 0o600)

	cases := []struct {
		path string
		want DiskFormat
	}{
		{vhdxPath, DiskFormatVHDX},
		{vmdkPath, DiskFormatVMDK},
		{vdiPath, DiskFormatVDI},
		{rawPath, DiskFormatRaw},
	}

	for _, tc := range cases {
		info, err := DetectSource(tc.path, false)
		if err != nil {
			t.Fatalf("DetectSource(%s): %v", tc.path, err)
		}
		if info.Kind != SourceDiskFile || info.DiskFormat != tc.want {
			t.Fatalf("DetectSource(%s) = (%s, %s), want (%s, %s)", tc.path, info.Kind, info.DiskFormat, SourceDiskFile, tc.want)
		}
	}
}

func TestAgeBackup_RoundTripEncryptDecrypt(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "backup-src")
	nested := filepath.Join(srcDir, "claude-cage")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	writeFakeQCOW2(t, filepath.Join(nested, "diffdisk"))
	writeFakeQCOW2(t, filepath.Join(nested, "basedisk"))
	if err := os.WriteFile(filepath.Join(nested, "lima.yaml"), []byte("arch: x86_64\ncpus: 4\nmemory: \"6GiB\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	archivePath := filepath.Join(tmp, "claude-cage-backup.tar.gz.age")
	const secretPass = "super-secret-cage-passphrase-2026"
	if err := EncryptTarGzAge(srcDir, archivePath, secretPass); err != nil {
		t.Fatalf("EncryptTarGzAge failed: %v", err)
	}

	// DetectSource must classify it as SourceAgeBackup
	detected, err := DetectSource(archivePath, false)
	if err != nil {
		t.Fatalf("DetectSource(.tar.gz.age) failed: %v", err)
	}
	if detected.Kind != SourceAgeBackup || !detected.RequiresDecrypt {
		t.Fatalf("expected SourceAgeBackup with RequiresDecrypt, got %+v", detected)
	}
	if detected.DetectedVMName != "claude-cage-backup" {
		t.Fatalf("unexpected derived VM name: %q", detected.DetectedVMName)
	}

	// Wrong password must fail cleanly
	if _, err := DecryptAndExtractAgeBackup(archivePath, filepath.Join(tmp, "bad-out"), "wrong-password"); err == nil {
		t.Fatalf("expected decryption error with wrong password")
	}

	// Correct password must extract diffdisk + basedisk + lima.yaml
	extractDir := filepath.Join(tmp, "good-out")
	extracted, err := DecryptAndExtractAgeBackup(archivePath, extractDir, secretPass)
	if err != nil {
		t.Fatalf("DecryptAndExtractAgeBackup failed: %v", err)
	}
	if !extracted.HasBackingChain {
		t.Fatalf("expected HasBackingChain=true after extracting diffdisk+basedisk")
	}
	if extracted.DiskFormat != DiskFormatQCOW2 {
		t.Fatalf("expected qcow2 format, got %s", extracted.DiskFormat)
	}
	if extracted.DetectedArch != "amd64" || extracted.DetectedCPUs != 4 || extracted.DetectedMemoryGB != 6 {
		t.Fatalf("unexpected parsed lima.yaml metadata: %+v", extracted)
	}
}

func TestAgeBackup_RejectsZipSlip(t *testing.T) {
	tmp := t.TempDir()
	archivePath := filepath.Join(tmp, "malicious.tar.gz.age")
	const pass = "test-pass"

	recipient, err := age.NewScryptRecipient(pass)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	aw, err := age.Encrypt(&buf, recipient)
	if err != nil {
		t.Fatal(err)
	}
	gw := gzip.NewWriter(aw)
	tw := tar.NewWriter(gw)
	payload := []byte("evil")
	if err := tw.WriteHeader(&tar.Header{
		Name:     "../../escape.txt",
		Mode:     0o600,
		Size:     int64(len(payload)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gw.Close()
	_ = aw.Close()
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := DecryptAndExtractAgeBackup(archivePath, filepath.Join(tmp, "extract"), pass); err == nil {
		t.Fatalf("expected zip-slip path traversal archive to be rejected")
	}
}

func TestResolvePassword_FromFile(t *testing.T) {
	dir := t.TempDir()
	pwFile := filepath.Join(dir, "pass.txt")
	if err := os.WriteFile(pwFile, []byte("my-secret-key\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ResolvePassword(pwFile, nil, nil)
	if err != nil {
		t.Fatalf("ResolvePassword failed: %v", err)
	}
	if got != "my-secret-key" {
		t.Fatalf("got %q, want %q", got, "my-secret-key")
	}
}
