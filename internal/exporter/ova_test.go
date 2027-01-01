package exporter

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildOVA_OrderXMLAndManifestSHA256(t *testing.T) {
	dir := t.TempDir()
	vmdkPath := filepath.Join(dir, "sample-disk1.vmdk")
	// Synthetic streamOptimized VMDK bytes (starts with KDMV magic)
	vmdkPayload := append([]byte("KDMV"), bytesRepeat(0xAB, 4096)...)
	if err := os.WriteFile(vmdkPath, vmdkPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	ovaPath := filepath.Join(dir, "agent-vm.ova")
	res, err := BuildOVA(OVASpec{
		VMName:            "agent-vm",
		VMDKPath:          vmdkPath,
		VMDKFileName:      "agent-vm-disk1.vmdk",
		DiskCapacityBytes: 16 * 1024 * 1024 * 1024,
		CPUs:              4,
		MemoryMB:          8192,
		GuestOS:           "debian",
		Description:       "Clean Cage OS & Dev VM <exported>",
	}, ovaPath)
	if err != nil {
		t.Fatalf("BuildOVA failed: %v", err)
	}
	if res.OVFName != "agent-vm.ovf" || res.MFName != "agent-vm.mf" || res.VMDKName != "agent-vm-disk1.vmdk" {
		t.Fatalf("unexpected OVA entry names: %+v", res)
	}

	// Open the resulting .ova as a tar archive and verify strict DMTF ordering & contents.
	f, err := os.Open(ovaPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	tr := tar.NewReader(f)
	var names []string
	contents := make(map[string][]byte)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar entry: %v", err)
		}
		if hdr.Format != tar.FormatUSTAR {
			t.Fatalf("expected POSIX USTAR tar format for %s, got %v", hdr.Name, hdr.Format)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read body %s: %v", hdr.Name, err)
		}
		names = append(names, hdr.Name)
		contents[hdr.Name] = data
	}

	// DMTF DSP0243 requires .ovf FIRST, then .mf, then .vmdk
	wantOrder := []string{"agent-vm.ovf", "agent-vm.mf", "agent-vm-disk1.vmdk"}
	if len(names) != len(wantOrder) {
		t.Fatalf("expected %d tar entries, got %d (%v)", len(wantOrder), len(names), names)
	}
	for i, w := range wantOrder {
		if names[i] != w {
			t.Fatalf("entry[%d] = %q, want %q (full order: %v)", i, names[i], w, names)
		}
	}

	// Verify OVF XML parses cleanly and includes expected metadata
	ovfBytes := contents["agent-vm.ovf"]
	dec := xml.NewDecoder(strings.NewReader(string(ovfBytes)))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("OVF XML parse error: %v", err)
		}
	}
	ovfStr := string(ovfBytes)
	for _, needle := range []string{
		`ovf:href="agent-vm-disk1.vmdk"`,
		`ovf:capacity="17179869184"`,
		`streamOptimized`,
		`<VirtualSystem ovf:id="agent-vm">`,
		`<OperatingSystemSection ovf:id="96">`,
		`<rasd:VirtualQuantity>4</rasd:VirtualQuantity>`,
		`<rasd:VirtualQuantity>8192</rasd:VirtualQuantity>`,
		`Clean Cage OS &amp; Dev VM &lt;exported&gt;`,
		`vmw:key="firmware" vmw:value="efi"`,
	} {
		if !strings.Contains(ovfStr, needle) {
			t.Errorf("OVF XML missing expected fragment: %s", needle)
		}
	}

	// Verify .mf manifest SHA256 hashes match the actual embedded .ovf and .vmdk bytes
	ovfSum := sha256.Sum256(ovfBytes)
	vmdkSum := sha256.Sum256(contents["agent-vm-disk1.vmdk"])
	wantMF := "SHA256(agent-vm.ovf)= " + hex.EncodeToString(ovfSum[:]) + "\n" +
		"SHA256(agent-vm-disk1.vmdk)= " + hex.EncodeToString(vmdkSum[:]) + "\n"
	if string(contents["agent-vm.mf"]) != wantMF {
		t.Fatalf("manifest mismatch:\ngot:\n%s\nwant:\n%s", string(contents["agent-vm.mf"]), wantMF)
	}
	if res.OVFSHA256 != hex.EncodeToString(ovfSum[:]) || res.VMDKSHA256 != hex.EncodeToString(vmdkSum[:]) {
		t.Fatalf("OVAResult hashes did not match actual bytes")
	}
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
