package exporter

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// HostCapabilities describes the runtime tools discovered on the current host.
type HostCapabilities struct {
	HostOS       string   `json:"host_os"`
	HasQemuImg   bool     `json:"has_qemu_img"`
	HasLosetup   bool     `json:"has_losetup"`
	HasBash      bool     `json:"has_bash"`
	HasWSL       bool     `json:"has_wsl"`
	WSLDistros   []string `json:"wsl_distros,omitempty"`
	HasDocker    bool     `json:"has_docker"`
	DockerReady  bool     `json:"docker_ready"`
}

// CommandRunner executes a command vector inside a specific backend (native, wsl, or docker).
type CommandRunner interface {
	Kind() BackendKind
	MapPath(hostPath string) (string, error)
	Run(ctx context.Context, args []string, stdout, stderr io.Writer) error
}

// WindowsToWSLPath converts a Windows drive path (e.g. D:\foo\bar or C:/Users/me)
// into a WSL2 mount path (/mnt/d/foo/bar). POSIX paths are returned unchanged.
func WindowsToWSLPath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", fmt.Errorf("empty path cannot be converted to WSL path")
	}

	// Strip Windows extended-length prefix \\?\ if present.
	trimmed = strings.TrimPrefix(trimmed, `\\?\`)

	// Already a POSIX absolute path.
	if strings.HasPrefix(trimmed, "/") {
		return trimmed, nil
	}

	// Reject UNC paths (\\server\share) which do not have a direct /mnt/<drive> mapping.
	if strings.HasPrefix(trimmed, `\\`) {
		return "", fmt.Errorf("UNC path %q cannot be mapped to WSL /mnt/<drive>; copy to a local drive first", p)
	}

	// Match <DriveLetter>: or <DriveLetter>:\... or <DriveLetter>:/...
	if len(trimmed) >= 2 && trimmed[1] == ':' {
		drive := trimmed[0]
		if (drive >= 'A' && drive <= 'Z') || (drive >= 'a' && drive <= 'z') {
			driveLower := strings.ToLower(string(drive))
			rest := strings.ReplaceAll(trimmed[2:], `\`, "/")
			rest = strings.TrimLeft(rest, "/")
			if rest == "" {
				return "/mnt/" + driveLower, nil
			}
			// Clean redundant slashes while preserving spaces.
			parts := strings.Split(rest, "/")
			cleanParts := make([]string, 0, len(parts))
			for _, part := range parts {
				if part == "" || part == "." {
					continue
				}
				cleanParts = append(cleanParts, part)
			}
			if len(cleanParts) == 0 {
				return "/mnt/" + driveLower, nil
			}
			return "/mnt/" + driveLower + "/" + strings.Join(cleanParts, "/"), nil
		}
	}

	return "", fmt.Errorf("path %q is not an absolute Windows drive path or POSIX path", p)
}

// SelectBackend determines the execution backend based on host OS, user preference,
// skipClean flag, and detected host capabilities. When allowFallbackForDryRun is true,
// dry-run planning can still succeed with a sensible default even if WSL/Docker is not yet installed.
func SelectBackend(requested BackendKind, skipClean bool, caps HostCapabilities, allowFallbackForDryRun bool) (BackendKind, string, error) {
	hostOS := caps.HostOS
	if hostOS == "" {
		hostOS = runtime.GOOS
	}

	switch requested {
	case BackendNative:
		if hostOS == "windows" && !skipClean {
			return "", "", fmt.Errorf("native backend on Windows only supports --skip-clean (offline Linux rootfs cleaning requires --backend wsl or --backend docker)")
		}
		if hostOS == "darwin" && !skipClean {
			return "", "", fmt.Errorf("native backend on macOS only supports --skip-clean (offline Linux rootfs cleaning requires --backend docker)")
		}
		return BackendNative, "", nil

	case BackendWSL:
		if hostOS != "windows" {
			return "", "", fmt.Errorf("--backend wsl is only supported on Windows hosts (current OS: %s)", hostOS)
		}
		if !caps.HasWSL || len(caps.WSLDistros) == 0 {
			if allowFallbackForDryRun {
				return BackendWSL, "WSL2 not detected on this host (dry-run preview only; install WSL2 with 'wsl --install')", nil
			}
			return "", "", fmt.Errorf("WSL2 with an installed Linux distro is required for --backend wsl (run 'wsl --install' or use --backend docker)")
		}
		return BackendWSL, "", nil

	case BackendDocker:
		if !caps.HasDocker || !caps.DockerReady {
			if allowFallbackForDryRun {
				return BackendDocker, "Docker daemon not reachable on this host (dry-run preview only; start Docker Desktop/daemon first)", nil
			}
			return "", "", fmt.Errorf("Docker daemon is required for --backend docker (start Docker Desktop / dockerd first)")
		}
		return BackendDocker, "", nil

	case "", BackendAuto:
		switch hostOS {
		case "linux":
			return BackendNative, "", nil
		case "windows":
			if skipClean && caps.HasQemuImg {
				return BackendNative, "", nil
			}
			if caps.HasWSL && len(caps.WSLDistros) > 0 {
				return BackendWSL, "", nil
			}
			if caps.HasDocker && caps.DockerReady {
				return BackendDocker, "", nil
			}
			if allowFallbackForDryRun {
				return BackendWSL, "Neither WSL2 nor Docker is currently active on this Windows host (dry-run preview using WSL2 bridge plan)", nil
			}
			return "", "", fmt.Errorf("no Linux execution backend found on Windows: install WSL2 ('wsl --install') or start Docker Desktop, or run 'cage-export doctor' for setup hints")
		default:
			if skipClean && caps.HasQemuImg {
				return BackendNative, "", nil
			}
			if caps.HasDocker && caps.DockerReady {
				return BackendDocker, "", nil
			}
			if allowFallbackForDryRun {
				return BackendDocker, "Docker daemon not reachable on this host (dry-run preview using Docker bridge plan)", nil
			}
			return "", "", fmt.Errorf("no Linux execution backend found on %s: start Docker or pass --skip-clean with qemu-img installed", hostOS)
		}
	default:
		return "", "", fmt.Errorf("unknown backend %q", requested)
	}
}

// DetectHostCapabilities probes the local host for Linux/WSL/Docker/qemu-img tools.
func DetectHostCapabilities(ctx context.Context) HostCapabilities {
	caps := HostCapabilities{
		HostOS:     runtime.GOOS,
		HasQemuImg: commandExists("qemu-img"),
		HasLosetup: commandExists("losetup"),
		HasBash:    commandExists("bash"),
		HasDocker:  commandExists("docker"),
	}

	if runtime.GOOS == "windows" {
		if commandExists("wsl.exe") || commandExists("wsl") {
			distros := listWSLDistros(ctx)
			caps.HasWSL = true
			caps.WSLDistros = distros
		}
	}

	if caps.HasDocker {
		cmd := exec.CommandContext(ctx, "docker", "info", "--format", "{{.ServerVersion}}")
		if err := cmd.Run(); err == nil {
			caps.DockerReady = true
		}
	}

	return caps
}

func commandExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// ParseWSLDistroList parses the output of `wsl.exe -l -q`, which on Windows is
// typically UTF-16LE encoded with embedded NUL bytes and CRLF endings.
func ParseWSLDistroList(raw []byte) []string {
	// Strip UTF-16 BOM and NUL bytes safely (ASCII distro names survive cleanly).
	cleaned := bytes.ReplaceAll(raw, []byte{0xFF, 0xFE}, nil)
	cleaned = bytes.ReplaceAll(cleaned, []byte{0xFE, 0xFF}, nil)
	cleaned = bytes.ReplaceAll(cleaned, []byte{0x00}, nil)
	lines := strings.Split(strings.ReplaceAll(string(cleaned), "\r\n", "\n"), "\n")

	var distros []string
	for _, line := range lines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		// Filter out Windows error messages when WSL has no distributions installed.
		lower := strings.ToLower(s)
		if strings.Contains(lower, "windows subsystem for linux") ||
			strings.Contains(lower, "has no installed distributions") ||
			strings.Contains(lower, "wsl.exe --install") {
			continue
		}
		distros = append(distros, s)
	}
	return distros
}

func listWSLDistros(ctx context.Context) []string {
	cmd := exec.CommandContext(ctx, "wsl.exe", "-l", "-q")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return ParseWSLDistroList(out)
}

// --- Native Backend ---

type NativeRunner struct {
	UseSudoForClean bool
}

func (r *NativeRunner) Kind() BackendKind { return BackendNative }

func (r *NativeRunner) MapPath(hostPath string) (string, error) {
	return filepath.Abs(hostPath)
}

func (r *NativeRunner) Run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("empty command")
	}
	execArgs := args
	if runtime.GOOS == "linux" && r.UseSudoForClean && os.Geteuid() != 0 && args[0] == "bash" {
		execArgs = append([]string{"sudo"}, args...)
	}
	cmd := exec.CommandContext(ctx, execArgs[0], execArgs[1:]...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// --- WSL2 Backend (Windows -> Linux) ---

type WSLRunner struct {
	Distro string
}

func (r *WSLRunner) Kind() BackendKind { return BackendWSL }

func (r *WSLRunner) MapPath(hostPath string) (string, error) {
	abs, err := filepath.Abs(hostPath)
	if err != nil {
		return "", err
	}
	return WindowsToWSLPath(abs)
}

// BuildWSLCommand wraps a Linux command vector in wsl.exe -u root -- ...
func (r *WSLRunner) BuildWSLCommand(linuxArgs []string) []string {
	args := []string{"wsl.exe"}
	if strings.TrimSpace(r.Distro) != "" {
		args = append(args, "-d", r.Distro)
	}
	args = append(args, "-u", "root", "--")
	args = append(args, linuxArgs...)
	return args
}

func (r *WSLRunner) Run(ctx context.Context, linuxArgs []string, stdout, stderr io.Writer) error {
	full := r.BuildWSLCommand(linuxArgs)
	cmd := exec.CommandContext(ctx, full[0], full[1:]...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// --- Docker Backend (Windows/macOS/Linux -> Privileged Container) ---

type DockerMount struct {
	HostDir      string
	ContainerDir string
	ReadOnly     bool
}

type DockerRunner struct {
	Image  string
	Mounts []DockerMount
}

func (r *DockerRunner) Kind() BackendKind { return BackendDocker }

func (r *DockerRunner) MapPath(hostPath string) (string, error) {
	abs, err := filepath.Abs(hostPath)
	if err != nil {
		return "", err
	}
	for _, m := range r.Mounts {
		mAbs, err := filepath.Abs(m.HostDir)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(mAbs, abs)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if rel == "." {
				return m.ContainerDir, nil
			}
			return strings.TrimRight(m.ContainerDir, "/") + "/" + filepath.ToSlash(rel), nil
		}
	}
	return "", fmt.Errorf("path %q is outside all mounted Docker directories", abs)
}

// BuildDockerCommand constructs the `docker run --rm --privileged ...` invocation.
func (r *DockerRunner) BuildDockerCommand(linuxArgs []string) []string {
	img := r.Image
	if strings.TrimSpace(img) == "" {
		img = DefaultDockerImage
	}
	args := []string{"docker", "run", "--rm", "--privileged"}
	for _, m := range r.Mounts {
		spec := fmt.Sprintf("%s:%s", m.HostDir, m.ContainerDir)
		if m.ReadOnly {
			spec += ":ro"
		}
		args = append(args, "-v", spec)
	}
	args = append(args, "--entrypoint", linuxArgs[0], img)
	args = append(args, linuxArgs[1:]...)
	return args
}

// EnsureImage checks whether the exporter Docker image exists locally and builds it
// from scripts/export/Dockerfile.exporter if missing.
func (r *DockerRunner) EnsureImage(ctx context.Context, stdout, stderr io.Writer) error {
	img := r.Image
	if strings.TrimSpace(img) == "" {
		img = DefaultDockerImage
	}
	inspect := exec.CommandContext(ctx, "docker", "image", "inspect", img)
	if err := inspect.Run(); err == nil {
		return nil
	}
	dockerfile, ctxRoot, err := ResolveDockerfile()
	if err != nil {
		return fmt.Errorf("Docker image %q not found locally and %w", img, err)
	}
	fmt.Fprintf(stdout, "[cage-export] Building helper Docker image %s from %s ...\n", img, dockerfile)
	build := exec.CommandContext(ctx, "docker", "build", "-t", img, "-f", dockerfile, ctxRoot)
	build.Stdout = stdout
	build.Stderr = stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build Docker exporter image %s: %w", img, err)
	}
	return nil
}

func (r *DockerRunner) Run(ctx context.Context, linuxArgs []string, stdout, stderr io.Writer) error {
	if len(linuxArgs) == 0 {
		return fmt.Errorf("empty command")
	}
	full := r.BuildDockerCommand(linuxArgs)
	cmd := exec.CommandContext(ctx, full[0], full[1:]...)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}
