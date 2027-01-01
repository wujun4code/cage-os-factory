package exporter

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OVASpec configures pure-Go DMTF OVF 1.0 + .mf + .ova generation.
type OVASpec struct {
	VMName            string
	VMDKPath          string
	VMDKFileName      string
	DiskCapacityBytes int64
	CPUs              int
	MemoryMB          int
	GuestOS           string // "ubuntu", "debian", or "linux"
	Description       string
}

// ManifestEntry holds a single file hash entry for a DMTF .mf manifest.
type ManifestEntry struct {
	FileName string
	SHA256   string
}

// OVAResult summarizes the generated OVA archive and embedded hashes.
type OVAResult struct {
	OVAPath     string `json:"ova_path"`
	OVFName     string `json:"ovf_name"`
	MFName      string `json:"mf_name"`
	VMDKName    string `json:"vmdk_name"`
	OVFSHA256   string `json:"ovf_sha256"`
	VMDKSHA256  string `json:"vmdk_sha256"`
	OVASize     int64  `json:"ova_size"`
	VMDKSize    int64  `json:"vmdk_size"`
	CapacityB   int64  `json:"capacity_bytes"`
}

func (s OVASpec) normalized() OVASpec {
	out := s
	out.VMName = sanitizeName(out.VMName)
	if out.CPUs <= 0 {
		out.CPUs = 4
	}
	if out.MemoryMB <= 0 {
		out.MemoryMB = 4096
	}
	if strings.TrimSpace(out.VMDKFileName) == "" {
		if out.VMDKPath != "" {
			out.VMDKFileName = filepath.Base(out.VMDKPath)
		} else {
			out.VMDKFileName = out.VMName + "-disk1.vmdk"
		}
	}
	if strings.TrimSpace(out.Description) == "" {
		out.Description = "Exported by cage-export (Cage OS Factory)"
	}
	return out
}

func cimGuestOS(guestOS string) (id int, desc string) {
	switch strings.ToLower(strings.TrimSpace(guestOS)) {
	case "debian", "debian13", "debian-13":
		return 96, "Debian GNU/Linux (64-bit)"
	case "ubuntu", "ubuntu-24.04", "ubuntu-24.04-server":
		return 94, "Ubuntu Linux (64-bit)"
	default:
		return 101, "Other Linux (64-bit)"
	}
}

func xmlEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// RenderOVF produces a standards-compliant OVF 1.0 XML descriptor compatible
// with VirtualBox, VMware Workstation/Fusion, and ESXi.
func RenderOVF(spec OVASpec, vmdkFileSize int64) ([]byte, error) {
	s := spec.normalized()
	if vmdkFileSize < 0 {
		return nil, fmt.Errorf("invalid vmdk size: %d", vmdkFileSize)
	}
	capBytes := s.DiskCapacityBytes
	if capBytes <= 0 {
		if vmdkFileSize > 0 {
			capBytes = vmdkFileSize
		} else {
			capBytes = 16 * 1024 * 1024 * 1024
		}
	}
	osID, osDesc := cimGuestOS(s.GuestOS)

	vmName := xmlEscape(s.VMName)
	vmdkName := xmlEscape(s.VMDKFileName)
	desc := xmlEscape(s.Description)

	xmlContent := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<Envelope vmw:buildId="build-cage-export"
  xmlns="http://schemas.dmtf.org/ovf/envelope/1"
  xmlns:cim="http://schemas.dmtf.org/wbem/wscim/1/common"
  xmlns:ovf="http://schemas.dmtf.org/ovf/envelope/1"
  xmlns:rasd="http://schemas.dmtf.org/wbem/wscim/1/cim-schema/2/CIM_ResourceAllocationSettingData"
  xmlns:vmw="http://www.vmware.com/schema/ovf"
  xmlns:vssd="http://schemas.dmtf.org/wbem/wscim/1/cim-schema/2/CIM_VirtualSystemSettingData"
  xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">
  <References>
    <File ovf:href="%s" ovf:id="file1" ovf:size="%d"/>
  </References>
  <DiskSection>
    <Info>Virtual disk information</Info>
    <Disk ovf:capacity="%d" ovf:capacityAllocationUnits="byte" ovf:diskId="vmdisk1" ovf:fileRef="file1" ovf:format="http://www.vmware.com/interfaces/specifications/vmdk.html#streamOptimized"/>
  </DiskSection>
  <NetworkSection>
    <Info>Logical networks used in the package</Info>
    <Network ovf:name="Bridged">
      <Description>Primary Ethernet network (Bridged or NAT)</Description>
    </Network>
  </NetworkSection>
  <VirtualSystem ovf:id="%s">
    <Info>A virtual machine exported by cage-export</Info>
    <Name>%s</Name>
    <AnnotationSection>
      <Info>Human-readable annotation</Info>
      <Annotation>%s</Annotation>
    </AnnotationSection>
    <OperatingSystemSection ovf:id="%d">
      <Info>The kind of installed guest operating system</Info>
      <Description>%s</Description>
    </OperatingSystemSection>
    <VirtualHardwareSection>
      <Info>Virtual hardware requirements</Info>
      <System>
        <vssd:ElementName>Virtual Hardware Family</vssd:ElementName>
        <vssd:InstanceID>0</vssd:InstanceID>
        <vssd:VirtualSystemIdentifier>%s</vssd:VirtualSystemIdentifier>
        <vssd:VirtualSystemType>vmx-14</vssd:VirtualSystemType>
      </System>
      <Item>
        <rasd:AllocationUnits>hertz * 10^6</rasd:AllocationUnits>
        <rasd:Description>Number of Virtual CPUs</rasd:Description>
        <rasd:ElementName>%d virtual CPU(s)</rasd:ElementName>
        <rasd:InstanceID>1</rasd:InstanceID>
        <rasd:ResourceType>3</rasd:ResourceType>
        <rasd:VirtualQuantity>%d</rasd:VirtualQuantity>
      </Item>
      <Item>
        <rasd:AllocationUnits>byte * 2^20</rasd:AllocationUnits>
        <rasd:Description>Memory Size</rasd:Description>
        <rasd:ElementName>%d MB of memory</rasd:ElementName>
        <rasd:InstanceID>2</rasd:InstanceID>
        <rasd:ResourceType>4</rasd:ResourceType>
        <rasd:VirtualQuantity>%d</rasd:VirtualQuantity>
      </Item>
      <Item>
        <rasd:Address>0</rasd:Address>
        <rasd:Description>SATA Controller</rasd:Description>
        <rasd:ElementName>sataController0</rasd:ElementName>
        <rasd:InstanceID>3</rasd:InstanceID>
        <rasd:ResourceSubType>AHCI</rasd:ResourceSubType>
        <rasd:ResourceType>20</rasd:ResourceType>
      </Item>
      <Item>
        <rasd:AddressOnParent>0</rasd:AddressOnParent>
        <rasd:ElementName>Hard Disk 1</rasd:ElementName>
        <rasd:HostResource>ovf:/disk/vmdisk1</rasd:HostResource>
        <rasd:InstanceID>4</rasd:InstanceID>
        <rasd:Parent>3</rasd:Parent>
        <rasd:ResourceType>17</rasd:ResourceType>
      </Item>
      <Item>
        <rasd:AddressOnParent>1</rasd:AddressOnParent>
        <rasd:AutomaticAllocation>false</rasd:AutomaticAllocation>
        <rasd:Description>CD/DVD Drive for optional cage-seed.iso</rasd:Description>
        <rasd:ElementName>CD/DVD Drive 1</rasd:ElementName>
        <rasd:InstanceID>5</rasd:InstanceID>
        <rasd:Parent>3</rasd:Parent>
        <rasd:ResourceType>15</rasd:ResourceType>
      </Item>
      <Item>
        <rasd:AddressOnParent>7</rasd:AddressOnParent>
        <rasd:AutomaticAllocation>true</rasd:AutomaticAllocation>
        <rasd:Connection>Bridged</rasd:Connection>
        <rasd:Description>E1000 Ethernet adapter on Bridged network</rasd:Description>
        <rasd:ElementName>Ethernet adapter on Bridged</rasd:ElementName>
        <rasd:InstanceID>6</rasd:InstanceID>
        <rasd:ResourceSubType>E1000</rasd:ResourceSubType>
        <rasd:ResourceType>10</rasd:ResourceType>
      </Item>
      <vmw:Config ovf:required="false" vmw:key="firmware" vmw:value="efi"/>
    </VirtualHardwareSection>
  </VirtualSystem>
</Envelope>
`,
		vmdkName, vmdkFileSize,
		capBytes,
		vmName,
		vmName,
		desc,
		osID,
		xmlEscape(osDesc),
		vmName,
		s.CPUs, s.CPUs,
		s.MemoryMB, s.MemoryMB,
	)

	// Sanity-verify our generated XML parses cleanly with standard encoding/xml.
	dec := xml.NewDecoder(strings.NewReader(xmlContent))
	for {
		_, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("generated OVF XML invalid: %w", err)
		}
	}

	return []byte(xmlContent), nil
}

// RenderManifest formats DMTF OVF 1.0 SHA256 manifest (.mf) lines.
func RenderManifest(entries []ManifestEntry) []byte {
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "SHA256(%s)= %s\n", e.FileName, strings.ToLower(e.SHA256))
	}
	return []byte(b.String())
}

// BuildOVA packages a streamOptimized VMDK into a DMTF DSP0243-compliant .ova
// POSIX USTAR tar archive with entries strictly ordered:
//  1. <name>.ovf
//  2. <name>.mf   (SHA256 manifest of .ovf and .vmdk)
//  3. <disk>.vmdk (streamOptimized VMDK)
func BuildOVA(spec OVASpec, outOVAPath string) (*OVAResult, error) {
	s := spec.normalized()
	if strings.TrimSpace(s.VMDKPath) == "" {
		return nil, fmt.Errorf("VMDKPath is required to build OVA")
	}

	vmdkHash, vmdkSize, err := FileSHA256(s.VMDKPath)
	if err != nil {
		return nil, fmt.Errorf("hash VMDK %q: %w", s.VMDKPath, err)
	}

	ovfName := s.VMName + ".ovf"
	mfName := s.VMName + ".mf"
	vmdkName := s.VMDKFileName

	ovfBytes, err := RenderOVF(s, vmdkSize)
	if err != nil {
		return nil, err
	}
	ovfSum := sha256.Sum256(ovfBytes)
	ovfHash := hex.EncodeToString(ovfSum[:])

	mfBytes := RenderManifest([]ManifestEntry{
		{FileName: ovfName, SHA256: ovfHash},
		{FileName: vmdkName, SHA256: vmdkHash},
	})

	if err := os.MkdirAll(filepath.Dir(outOVAPath), 0o755); err != nil {
		return nil, fmt.Errorf("create OVA output directory: %w", err)
	}

	outFile, err := os.Create(outOVAPath)
	if err != nil {
		return nil, fmt.Errorf("create OVA %q: %w", outOVAPath, err)
	}
	defer func() {
		if outFile != nil {
			_ = outFile.Close()
		}
	}()

	now := time.Now().UTC()
	tw := tar.NewWriter(outFile)

	writeMemEntry := func(name string, content []byte) error {
		hdr := &tar.Header{
			Name:     name,
			Mode:     0o644,
			Size:     int64(len(content)),
			ModTime:  now,
			Typeflag: tar.TypeReg,
			Format:   tar.FormatUSTAR,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("write tar header %s: %w", name, err)
		}
		if _, err := tw.Write(content); err != nil {
			return fmt.Errorf("write tar body %s: %w", name, err)
		}
		return nil
	}

	// Strict DMTF OVA ordering: 1) .ovf, 2) .mf, 3) .vmdk
	if err := writeMemEntry(ovfName, ovfBytes); err != nil {
		return nil, err
	}
	if err := writeMemEntry(mfName, mfBytes); err != nil {
		return nil, err
	}

	vmdkFile, err := os.Open(s.VMDKPath)
	if err != nil {
		return nil, fmt.Errorf("open VMDK for OVA packaging: %w", err)
	}
	defer vmdkFile.Close()

	vmdkHdr := &tar.Header{
		Name:     vmdkName,
		Mode:     0o644,
		Size:     vmdkSize,
		ModTime:  now,
		Typeflag: tar.TypeReg,
		Format:   tar.FormatUSTAR,
	}
	if err := tw.WriteHeader(vmdkHdr); err != nil {
		return nil, fmt.Errorf("write tar header %s: %w", vmdkName, err)
	}
	if _, err := io.Copy(tw, vmdkFile); err != nil {
		return nil, fmt.Errorf("stream VMDK into OVA: %w", err)
	}

	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("finalize OVA tar archive: %w", err)
	}
	if err := outFile.Sync(); err != nil {
		return nil, fmt.Errorf("sync OVA file: %w", err)
	}
	st, err := outFile.Stat()
	if err != nil {
		return nil, err
	}
	if err := outFile.Close(); err != nil {
		return nil, err
	}
	outFile = nil

	capBytes := s.DiskCapacityBytes
	if capBytes <= 0 {
		capBytes = vmdkSize
	}
	return &OVAResult{
		OVAPath:    outOVAPath,
		OVFName:    ovfName,
		MFName:     mfName,
		VMDKName:   vmdkName,
		OVFSHA256:  ovfHash,
		VMDKSHA256: vmdkHash,
		OVASize:    st.Size(),
		VMDKSize:   vmdkSize,
		CapacityB:  capBytes,
	}, nil
}
