package exporter

import (
	"fmt"
	"strings"
)

// CleanMode controls how much state is scrubbed from the offline guest rootfs.
type CleanMode string

const (
	ModeClean   CleanMode = "clean"
	ModeMigrate CleanMode = "migrate"
)

// NetworkMode controls how guest networking and Cage OS services are configured.
type NetworkMode string

const (
	NetworkCageOS NetworkMode = "cage-os"
	NetworkPlain  NetworkMode = "plain"
)

// Format represents a supported target VM disk or appliance output format.
type Format string

const (
	FormatVHDX  Format = "vhdx"
	FormatVDI   Format = "vdi"
	FormatOVA   Format = "ova"
	FormatVMDK  Format = "vmdk"
	FormatQCOW2 Format = "qcow2"
	FormatRaw   Format = "raw"
)

// AllFormats returns every supported export format in canonical order.
func AllFormats() []Format {
	return []Format{
		FormatVHDX,
		FormatVDI,
		FormatOVA,
		FormatVMDK,
		FormatQCOW2,
		FormatRaw,
	}
}

// ParseFormats parses a comma-separated list of formats (e.g. "vhdx,ova,qcow2")
// while preserving order and removing duplicates.
func ParseFormats(csv string) ([]Format, error) {
	if strings.TrimSpace(csv) == "" {
		return nil, fmt.Errorf("at least one output format is required (supported: vhdx,vdi,ova,vmdk,qcow2,raw)")
	}
	parts := strings.Split(csv, ",")
	seen := make(map[Format]bool, len(parts))
	out := make([]Format, 0, len(parts))
	for _, raw := range parts {
		f := Format(strings.ToLower(strings.TrimSpace(raw)))
		if f == "" {
			continue
		}
		if f == "img" {
			f = FormatRaw
		}
		switch f {
		case FormatVHDX, FormatVDI, FormatOVA, FormatVMDK, FormatQCOW2, FormatRaw:
			if !seen[f] {
				seen[f] = true
				out = append(out, f)
			}
		default:
			return nil, fmt.Errorf("unsupported output format %q (supported: vhdx, vdi, ova, vmdk, qcow2, raw)", raw)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("at least one valid output format is required")
	}
	return out, nil
}

// FileExtension returns the canonical output filename extension for the format.
func (f Format) FileExtension() string {
	switch f {
	case FormatRaw:
		return ".img"
	default:
		return "." + string(f)
	}
}

// BackendKind specifies where Linux disk cleaning and qemu-img steps execute.
type BackendKind string

const (
	BackendAuto   BackendKind = "auto"
	BackendNative BackendKind = "native"
	BackendWSL    BackendKind = "wsl"
	BackendDocker BackendKind = "docker"
)

// ParseBackendKind validates a backend selector string.
func ParseBackendKind(s string) (BackendKind, error) {
	switch BackendKind(strings.ToLower(strings.TrimSpace(s))) {
	case "", BackendAuto:
		return BackendAuto, nil
	case BackendNative:
		return BackendNative, nil
	case BackendWSL:
		return BackendWSL, nil
	case BackendDocker:
		return BackendDocker, nil
	default:
		return "", fmt.Errorf("unsupported backend %q (expected auto, native, wsl, or docker)", s)
	}
}

// ParseCleanMode validates a clean mode string.
func ParseCleanMode(s string) (CleanMode, error) {
	switch CleanMode(strings.ToLower(strings.TrimSpace(s))) {
	case "", ModeClean:
		return ModeClean, nil
	case ModeMigrate:
		return ModeMigrate, nil
	default:
		return "", fmt.Errorf("unsupported mode %q (expected clean or migrate)", s)
	}
}

// ParseNetworkMode validates a network mode string.
func ParseNetworkMode(s string) (NetworkMode, error) {
	switch NetworkMode(strings.ToLower(strings.TrimSpace(s))) {
	case "", NetworkCageOS:
		return NetworkCageOS, nil
	case NetworkPlain:
		return NetworkPlain, nil
	default:
		return "", fmt.Errorf("unsupported network mode %q (expected cage-os or plain)", s)
	}
}

// SourceKind classifies the detected export input.
type SourceKind string

const (
	SourceLimaDir   SourceKind = "lima-dir"
	SourceAgeBackup SourceKind = "age-backup"
	SourceDiskFile  SourceKind = "disk-file"
)

// DiskFormat classifies the detected low-level disk image container format.
type DiskFormat string

const (
	DiskFormatQCOW2   DiskFormat = "qcow2"
	DiskFormatVHDX    DiskFormat = "vhdx"
	DiskFormatVMDK    DiskFormat = "vmdk"
	DiskFormatVDI     DiskFormat = "vdi"
	DiskFormatRaw     DiskFormat = "raw"
	DiskFormatUnknown DiskFormat = "unknown"
)

// SourceInfo describes the resolved input source ready for flattening.
type SourceInfo struct {
	Kind             SourceKind `json:"kind"`
	InputPath        string     `json:"input_path"`
	DiskPath         string     `json:"disk_path"`
	BaseDiskPath     string     `json:"base_disk_path,omitempty"`
	HasBackingChain  bool       `json:"has_backing_chain"`
	DiskFormat       DiskFormat `json:"disk_format"`
	LimaConfigPath   string     `json:"lima_config_path,omitempty"`
	DetectedVMName   string     `json:"detected_vm_name,omitempty"`
	DetectedArch     string     `json:"detected_arch,omitempty"`
	DetectedCPUs     int        `json:"detected_cpus,omitempty"`
	DetectedMemoryGB int        `json:"detected_memory_gb,omitempty"`
	RunningEvidence  []string   `json:"running_evidence,omitempty"`
	RequiresDecrypt  bool       `json:"requires_decrypt"`
}

// ExportOptions holds all validated user inputs for a cage-export run.
type ExportOptions struct {
	InputPath      string
	OutputDir      string
	Name           string
	Formats        []Format
	Mode           CleanMode
	Network        NetworkMode
	SkipClean      bool
	Force          bool
	DryRun         bool
	Backend        BackendKind
	WSLDistro      string
	DockerImage    string
	PasswordFile   string                `json:"password_file,omitempty"`
	PasswordReader func() (string, error) `json:"-"`
	Arch           string
	CPUs           int
	MemoryGB       int
	GuestOS        string
	Username       string
	CageAssetsDir  string
	CleanScript    string
	KeepWorkDir    bool
	WorkDir        string
}

// PlanStep describes one logical stage in the export pipeline.
type PlanStep struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Backend     string   `json:"backend"`
	Command     []string `json:"command,omitempty"`
	Skipped     bool     `json:"skipped,omitempty"`
}

// Plan is the fully resolved, dry-run-printable execution plan.
type Plan struct {
	Options         ExportOptions `json:"options"`
	Source          SourceInfo    `json:"source"`
	ResolvedBackend BackendKind   `json:"resolved_backend"`
	HostOS          string        `json:"host_os"`
	VMName          string        `json:"vm_name"`
	Arch            string        `json:"arch"`
	CPUs            int           `json:"cpus"`
	MemoryGB        int           `json:"memory_gb"`
	WorkDir         string        `json:"work_dir"`
	OutputDir       string        `json:"output_dir"`
	Outputs         []string      `json:"outputs"`
	Scaffolds       []string      `json:"scaffolds"`
	Steps           []PlanStep    `json:"steps"`
}
