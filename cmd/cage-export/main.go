package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/wujun4code/cage-os-factory/internal/exporter"
)

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stdout)
		return 0
	}

	switch args[0] {
	case "-h", "--help", "help":
		printUsage(stdout)
		return 0
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "cage-export %s\n", version)
		return 0
	case "doctor":
		return runDoctorCmd(args[1:], stdout, stderr)
	case "export":
		return runExportCmd(args[1:], stdout, stderr)
	default:
		// Allow invoking `cage-export --input ... --format ...` directly without typing `export`.
		if strings.HasPrefix(args[0], "-") {
			return runExportCmd(args, stdout, stderr)
		}
		fmt.Fprintf(stderr, "Unknown subcommand %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
}

func runDoctorCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	asJSON := fs.Bool("json", false, "Output doctor report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	rep := exporter.RunDoctor(context.Background())
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return 0
	}
	exporter.WriteDoctorReport(stdout, rep)
	return 0
}

func runExportCmd(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		inputPath     = fs.String("input", "", "Source Lima/Claude-Cage dir, .tar.gz.age backup, or disk image (.qcow2/.vhdx/.vmdk/.vdi/.raw/.img)")
		outputDir     = fs.String("output", "", "Output directory (default: ./dist-export/<name>)")
		name          = fs.String("name", "", "Exported VM base name (default: derived from input)")
		formatCSV     = fs.String("format", "vhdx", "Comma-separated target formats: vhdx,vdi,ova,vmdk,qcow2,raw")
		modeStr       = fs.String("mode", "clean", "Guest cleaning mode: clean (scrub credentials/identity) | migrate (preserve user configs)")
		networkStr    = fs.String("network", "cage-os", "Guest networking mode: cage-os (Fail-Closed + CIDATA) | plain (clean DHCP + DNS)")
		skipClean     = fs.Bool("skip-clean", false, "Skip offline mount/chroot cleaning (pure fast format conversion)")
		force         = fs.Bool("force", false, "Override running VM lock/pid check on Lima instance directories")
		dryRun        = fs.Bool("dry-run", false, "Print full validated execution plan without modifying any disk")
		jsonOut       = fs.Bool("json", false, "With --dry-run, emit the execution plan as JSON")
		backendStr    = fs.String("backend", "auto", "Execution backend: auto | native | wsl | docker")
		wslDistro     = fs.String("wsl-distro", "", "Optional WSL2 distro name when using --backend wsl on Windows")
		dockerImage   = fs.String("docker-image", exporter.DefaultDockerImage, "Docker image tag for --backend docker")
		passwordFile  = fs.String("password-file", "", "File containing age scrypt passphrase for .tar.gz.age backups")
		arch          = fs.String("arch", "", "Target CPU architecture: amd64 | arm64 (auto-detected if omitted)")
		cpus          = fs.Int("cpus", 0, "Virtual CPU count for OVA / import scripts (default: 4 or lima.yaml)")
		memoryGB      = fs.Int("memory-gb", 0, "Memory in GiB for OVA / import scripts (default: 4 or lima.yaml)")
		guestOS       = fs.String("guest-os", "", "Guest OS hint for OVF metadata: debian | ubuntu | linux")
		username      = fs.String("username", "agent", "Default SSH username for generated import scripts")
		cageAssetsDir = fs.String("cage-assets", "", "Optional directory containing prebuilt cage-netd, cage-net, mihomo binaries")
		cleanScript   = fs.String("clean-script", "", "Optional explicit path to scripts/export/cage-export-clean.sh")
		keepWorkDir   = fs.Bool("keep-workdir", false, "Keep temporary working directory after export finishes")
		workDir       = fs.String("workdir", "", "Optional temporary working directory path")
	)

	if err := fs.Parse(args); err != nil {
		return 2
	}

	// Support positional input path if --input was omitted.
	if strings.TrimSpace(*inputPath) == "" && fs.NArg() > 0 {
		*inputPath = fs.Arg(0)
	}

	formats, err := exporter.ParseFormats(*formatCSV)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 2
	}
	mode, err := exporter.ParseCleanMode(*modeStr)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 2
	}
	network, err := exporter.ParseNetworkMode(*networkStr)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 2
	}
	backend, err := exporter.ParseBackendKind(*backendStr)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 2
	}

	opts := exporter.ExportOptions{
		InputPath:     *inputPath,
		OutputDir:     *outputDir,
		Name:          *name,
		Formats:       formats,
		Mode:          mode,
		Network:       network,
		SkipClean:     *skipClean,
		Force:         *force,
		DryRun:        *dryRun,
		Backend:       backend,
		WSLDistro:     *wslDistro,
		DockerImage:   *dockerImage,
		PasswordFile:  *passwordFile,
		Arch:          *arch,
		CPUs:          *cpus,
		MemoryGB:      *memoryGB,
		GuestOS:       *guestOS,
		Username:      *username,
		CageAssetsDir: *cageAssetsDir,
		CleanScript:   *cleanScript,
		KeepWorkDir:   *keepWorkDir,
		WorkDir:       *workDir,
	}

	ctx := context.Background()
	plan, warning, err := exporter.BuildPlan(ctx, opts)
	if err != nil {
		fmt.Fprintf(stderr, "Error: %v\n", err)
		return 1
	}

	if *dryRun {
		if *jsonOut {
			enc := json.NewEncoder(stdout)
			enc.SetIndent("", "  ")
			if err := enc.Encode(plan); err != nil {
				fmt.Fprintf(stderr, "Error encoding plan JSON: %v\n", err)
				return 1
			}
		} else {
			exporter.FormatPlan(stdout, plan, warning)
		}
		return 0
	}

	if err := exporter.Execute(ctx, plan, stdout, stderr); err != nil {
		fmt.Fprintf(stderr, "Export failed: %v\n", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `cage-export — Cross-platform clean VM image exporter & multi-format converter

Usage:
  cage-export [export] --input <source> --format <formats> [options]
  cage-export doctor [--json]
  cage-export version

Inputs (--input):
  - Original Claude Cage / Lima instance directory (disk or diffdisk + basedisk)
  - Encrypted Claude Cage backup (.tar.gz.age, decrypted via age scrypt)
  - Direct VM disk image (.qcow2, .vhdx, .vmdk, .vdi, .raw, .img)

Target Formats (--format, comma-separated):
  vhdx   Windows Hyper-V Gen 2 dynamic (1 MiB aligned) + Import-HyperV.ps1
  vdi    VirtualBox dynamic disk + Import-VirtualBox.sh
  ova    DMTF OVF 1.0 + SHA256 .mf + streamOptimized VMDK + Import-VirtualBox.sh
  vmdk   VMware Workstation / Fusion / ESXi streamOptimized + Import-VMware.vmx
  qcow2  QEMU / KVM / Proxmox / UTM (compressed) + Start-KVM.sh
  raw    Universal raw .img + Start-KVM.sh

Key Flags:
  --mode clean|migrate          Scrub credentials/identity (default) or preserve user environment
  --network cage-os|plain       Inject Cage OS Fail-Closed/CIDATA stack (default) or plain DHCP
  --skip-clean                  Fast pure format conversion without mounting rootfs
  --backend auto|native|wsl|docker  Linux execution backend (auto-bridges WSL2/Docker on Windows)
  --password-file <path>        Passphrase file for .tar.gz.age backups (or interactive prompt)
  --dry-run [--json]            Print full validated execution plan without touching disks
  --force                       Proceed even if Lima instance lock/pid files are present

Examples:
  cage-export --input ~/.lima/claude-cage --format vhdx,ova --output ./exported
  cage-export --input backup.tar.gz.age --password-file pass.txt --format qcow2,vdi --mode clean
  cage-export --input existing.qcow2 --format vhdx --skip-clean --dry-run
  cage-export doctor
`)
}
