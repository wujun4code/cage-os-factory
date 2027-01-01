package exporter

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"runtime"
	"strings"
)

// DoctorCheck represents one diagnostic item in `cage-export doctor`.
type DoctorCheck struct {
	Name        string `json:"name"`
	Status      string `json:"status"` // "OK", "MISSING", "WARN", "N/A"
	Detail      string `json:"detail"`
	InstallHint string `json:"install_hint,omitempty"`
}

// DoctorReport aggregates host environment diagnostics for cage-export.
type DoctorReport struct {
	HostOS             string        `json:"host_os"`
	HostArch           string        `json:"host_arch"`
	RecommendedBackend string        `json:"recommended_backend"`
	ReadyForClean      bool          `json:"ready_for_clean"`
	ReadyForSkipClean  bool          `json:"ready_for_skip_clean"`
	Checks             []DoctorCheck `json:"checks"`
}

// RunDoctor inspects host capabilities and returns an actionable diagnostic report.
func RunDoctor(ctx context.Context) DoctorReport {
	caps := DetectHostCapabilities(ctx)
	report := DoctorReport{
		HostOS:   runtime.GOOS,
		HostArch: runtime.GOARCH,
	}

	checkTool := func(name, hint string, requiredOnOS bool) DoctorCheck {
		path, err := exec.LookPath(name)
		if err == nil {
			return DoctorCheck{
				Name:   name,
				Status: "OK",
				Detail: path,
			}
		}
		if !requiredOnOS {
			return DoctorCheck{
				Name:        name,
				Status:      "N/A",
				Detail:      "not required natively on " + runtime.GOOS,
				InstallHint: hint,
			}
		}
		return DoctorCheck{
			Name:        name,
			Status:      "MISSING",
			Detail:      "not found in PATH",
			InstallHint: hint,
		}
	}

	isLinux := runtime.GOOS == "linux"
	isWindows := runtime.GOOS == "windows"

	report.Checks = append(report.Checks,
		checkTool("qemu-img", qemuInstallHint(runtime.GOOS), isLinux),
		checkTool("losetup", "sudo apt-get install -y util-linux", isLinux),
		checkTool("mount", "sudo apt-get install -y util-linux", isLinux),
		checkTool("chroot", "sudo apt-get install -y coreutils", isLinux),
		checkTool("sgdisk", "sudo apt-get install -y gdisk", isLinux),
		checkTool("fstrim", "sudo apt-get install -y util-linux", isLinux),
		checkTool("bash", "sudo apt-get install -y bash", isLinux),
	)

	// WSL2 check (Windows)
	if isWindows {
		if caps.HasWSL && len(caps.WSLDistros) > 0 {
			report.Checks = append(report.Checks, DoctorCheck{
				Name:   "wsl",
				Status: "OK",
				Detail: fmt.Sprintf("WSL2 available (distros: %s)", strings.Join(caps.WSLDistros, ", ")),
			})
		} else if caps.HasWSL {
			report.Checks = append(report.Checks, DoctorCheck{
				Name:        "wsl",
				Status:      "MISSING",
				Detail:      "wsl.exe present, but no Linux distribution is installed",
				InstallHint: "Run 'wsl --install -d Ubuntu' in an elevated PowerShell, then install qemu-utils inside Ubuntu",
			})
		} else {
			report.Checks = append(report.Checks, DoctorCheck{
				Name:        "wsl",
				Status:      "MISSING",
				Detail:      "wsl.exe not found",
				InstallHint: "Enable WSL2 via 'wsl --install -d Ubuntu'",
			})
		}
	}

	// Docker check (all platforms)
	if caps.HasDocker && caps.DockerReady {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "docker",
			Status: "OK",
			Detail: "Docker daemon reachable",
		})
	} else if caps.HasDocker {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:        "docker",
			Status:      "WARN",
			Detail:      "docker CLI found, but daemon is not running",
			InstallHint: "Start Docker Desktop or 'sudo systemctl start docker'",
		})
	} else {
		status := "N/A"
		if isWindows && len(caps.WSLDistros) == 0 {
			status = "MISSING"
		}
		report.Checks = append(report.Checks, DoctorCheck{
			Name:        "docker",
			Status:      status,
			Detail:      "docker CLI not found",
			InstallHint: "Optional fallback backend: install Docker Desktop (Windows/macOS) or docker.io (Linux)",
		})
	}

	// Clean script check
	if scriptPath, err := ResolveCleanScript(""); err == nil {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "clean-script",
			Status: "OK",
			Detail: scriptPath,
		})
	} else {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:        "clean-script",
			Status:      "WARN",
			Detail:      err.Error(),
			InstallHint: "Run from the cage-os-factory repository or pass --clean-script <path>",
		})
	}

	// Compute readiness & recommended backend
	backend, _, err := SelectBackend(BackendAuto, false, caps, false)
	if err == nil {
		report.RecommendedBackend = string(backend)
		if isLinux {
			report.ReadyForClean = caps.HasQemuImg && caps.HasLosetup && caps.HasBash
			report.ReadyForSkipClean = caps.HasQemuImg
		} else {
			report.ReadyForClean = true
			report.ReadyForSkipClean = true
		}
	} else {
		if skipBackend, _, skipErr := SelectBackend(BackendAuto, true, caps, false); skipErr == nil {
			report.RecommendedBackend = string(skipBackend) + " (--skip-clean only)"
			report.ReadyForSkipClean = true
		} else {
			report.RecommendedBackend = "none (see install hints)"
		}
	}

	return report
}

// WriteDoctorReport prints a clean human-readable doctor summary.
func WriteDoctorReport(w io.Writer, rep DoctorReport) {
	fmt.Fprintf(w, "cage-export doctor (%s/%s)\n", rep.HostOS, rep.HostArch)
	fmt.Fprintf(w, "Recommended backend : %s\n", rep.RecommendedBackend)
	fmt.Fprintf(w, "Full clean + export : %v\n", rep.ReadyForClean)
	fmt.Fprintf(w, "Fast --skip-clean   : %v\n\n", rep.ReadyForSkipClean)
	fmt.Fprintf(w, "%-14s %-8s %s\n", "COMPONENT", "STATUS", "DETAIL")
	fmt.Fprintf(w, "%-14s %-8s %s\n", "---------", "------", "------")
	for _, c := range rep.Checks {
		fmt.Fprintf(w, "%-14s %-8s %s\n", c.Name, c.Status, c.Detail)
		if c.InstallHint != "" && (c.Status == "MISSING" || c.Status == "WARN") {
			fmt.Fprintf(w, "               Hint: %s\n", c.InstallHint)
		}
	}
}

func qemuInstallHint(goos string) string {
	switch goos {
	case "windows":
		return "Optional for --skip-clean native mode: winget install SoftwareFreedomConservancy.QEMU (or use WSL2/Docker)"
	case "darwin":
		return "brew install qemu"
	default:
		return "sudo apt-get install -y qemu-utils util-linux e2fsprogs gdisk parted"
	}
}
