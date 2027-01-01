package exporter

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// CleanScriptRelPath is the canonical repository path to the offline cleaning script.
const CleanScriptRelPath = "scripts/export/cage-export-clean.sh"

// DockerfileRelPath is the canonical repository path to the exporter helper Dockerfile.
const DockerfileRelPath = "scripts/export/Dockerfile.exporter"

// DefaultDockerImage is the image tag used by the Docker fallback backend on Windows/macOS.
const DefaultDockerImage = "cage-exporter:local"

// ResolveCleanScript locates scripts/export/cage-export-clean.sh from an explicit path,
// current working directory, executable directory, or parent directories.
func ResolveCleanScript(explicit string) (string, error) {
	if strings.TrimSpace(explicit) != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", err
		}
		if fileExists(abs) {
			return abs, nil
		}
		return "", fmt.Errorf("clean script not found at %q", abs)
	}

	candidates := []string{}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, searchUpwards(wd, CleanScriptRelPath)...)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, searchUpwards(filepath.Dir(exe), CleanScriptRelPath)...)
	}
	// Also check source-tree relative path when running via `go test`.
	if _, thisFile, _, ok := runtime.Caller(0); ok {
		repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
		candidates = append(candidates, filepath.Join(repoRoot, filepath.FromSlash(CleanScriptRelPath)))
	}

	for _, c := range candidates {
		if fileExists(c) {
			abs, err := filepath.Abs(c)
			if err == nil {
				return abs, nil
			}
			return c, nil
		}
	}
	return "", fmt.Errorf("could not locate %s (pass --clean-script <path>)", CleanScriptRelPath)
}

// ResolveDockerfile locates scripts/export/Dockerfile.exporter and its build context root.
func ResolveDockerfile() (dockerfilePath string, contextRoot string, err error) {
	candidates := []string{}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, searchUpwards(wd, DockerfileRelPath)...)
	}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, searchUpwards(filepath.Dir(exe), DockerfileRelPath)...)
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok {
		repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
		candidates = append(candidates, filepath.Join(repoRoot, filepath.FromSlash(DockerfileRelPath)))
	}

	for _, c := range candidates {
		if fileExists(c) {
			abs, _ := filepath.Abs(c)
			// Dockerfile is at <repoRoot>/scripts/export/Dockerfile.exporter
			ctxRoot := filepath.Clean(filepath.Join(filepath.Dir(abs), "..", ".."))
			return abs, ctxRoot, nil
		}
	}
	return "", "", fmt.Errorf("could not locate %s", DockerfileRelPath)
}

// StageCageAssets prepares a directory containing Cage OS systemd units, scripts,
// and any available Linux binaries (cage-netd, cage-net, mihomo) for --network cage-os.
func StageCageAssets(explicitDir, stageDir string) (string, []string, error) {
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		return "", nil, fmt.Errorf("create stage dir: %w", err)
	}

	var copied []string
	copyIfPresent := func(src, dstName string) error {
		if !fileExists(src) {
			return nil
		}
		data, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		dst := filepath.Join(stageDir, dstName)
		if err := os.WriteFile(dst, data, 0o755); err != nil {
			return err
		}
		copied = append(copied, dstName)
		return nil
	}

	// 1. Copy user-supplied Cage assets (binaries, mihomo, custom units) if provided.
	if strings.TrimSpace(explicitDir) != "" {
		known := []string{
			"cage-netd",
			"cage-net",
			"mihomo",
			"apply-seed.sh",
			"cage-mount-host.sh",
			"boot-lock.nft",
			"cage-boot-lock.service",
			"cage-seed.service",
			"cage-netd.service",
		}
		for _, name := range known {
			if err := copyIfPresent(filepath.Join(explicitDir, name), name); err != nil {
				return "", nil, fmt.Errorf("stage asset %s: %w", name, err)
			}
		}
	}

	// 2. Auto-discover repo's image/scripts and image/systemd templates for anything not already staged.
	repoRoot := findRepoRoot()
	if repoRoot != "" {
		defaults := map[string]string{
			"apply-seed.sh":          filepath.Join(repoRoot, "image", "scripts", "apply-seed.sh"),
			"cage-mount-host.sh":     filepath.Join(repoRoot, "image", "scripts", "cage-mount-host.sh"),
			"boot-lock.nft":          filepath.Join(repoRoot, "image", "systemd", "boot-lock.nft"),
			"cage-boot-lock.service": filepath.Join(repoRoot, "image", "systemd", "cage-boot-lock.service"),
			"cage-seed.service":      filepath.Join(repoRoot, "image", "systemd", "cage-seed.service"),
			"cage-netd.service":      filepath.Join(repoRoot, "image", "systemd", "cage-netd.service"),
		}
		for name, src := range defaults {
			if fileExists(filepath.Join(stageDir, name)) {
				continue
			}
			if err := copyIfPresent(src, name); err != nil {
				return "", nil, fmt.Errorf("stage repo asset %s: %w", name, err)
			}
		}
	}

	return stageDir, copied, nil
}

// BuildCleanCommand builds the argument list for invoking cage-export-clean.sh.
func BuildCleanCommand(scriptPath, rawDiskPath string, mode CleanMode, network NetworkMode, arch, assetsDir string) []string {
	cmd := []string{
		"bash",
		scriptPath,
		"--raw", rawDiskPath,
		"--mode", string(mode),
		"--network", string(network),
		"--arch", arch,
	}
	if strings.TrimSpace(assetsDir) != "" {
		cmd = append(cmd, "--cage-assets", assetsDir)
	}
	return cmd
}

func findRepoRoot() string {
	if wd, err := os.Getwd(); err == nil {
		for _, p := range searchUpwards(wd, "image/systemd/boot-lock.nft") {
			if fileExists(p) {
				return filepath.Clean(filepath.Join(filepath.Dir(p), "..", ".."))
			}
		}
	}
	if _, thisFile, _, ok := runtime.Caller(0); ok {
		root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", ".."))
		if fileExists(filepath.Join(root, "image", "systemd", "boot-lock.nft")) {
			return root
		}
	}
	return ""
}

func searchUpwards(startDir, relPath string) []string {
	var out []string
	cur := startDir
	for i := 0; i < 6; i++ {
		out = append(out, filepath.Join(cur, filepath.FromSlash(relPath)))
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return out
}
