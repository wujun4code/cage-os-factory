package fingerprint

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
)

// ResetOptions configures an in-guest safe identity rotation.
type ResetOptions struct {
	Hostname     string
	MachineID    string
	Username     string
	CleanClaude  bool
	CleanBrowser bool
	CleanCaches  bool
	DryRun       bool

	// Overridable paths for testing and custom rootfs layouts.
	MachineIDPath     string
	DBusMachineIDPath string
	HostnamePath      string
	HostsPath         string
	SSHDir            string
	HomeDir           string
	CageConfigDir     string
	HostProjectDir    string

	// RunCmd allows unit tests to stub external commands (hostnamectl, ssh-keygen).
	RunCmd func(name string, args ...string) error
}

// ResetResult summarizes everything rotated, cleaned, and strictly preserved.
type ResetResult struct {
	DryRun           bool     `json:"dry_run"`
	OldHostname      string   `json:"old_hostname"`
	NewHostname      string   `json:"new_hostname"`
	OldMachineID     string   `json:"old_machine_id"`
	NewMachineID     string   `json:"new_machine_id"`
	SSHHostKeysReset bool     `json:"ssh_host_keys_reset"`
	CleanedPaths     []string `json:"cleaned_paths"`
	PreservedPaths   []string `json:"preserved_paths"`
	Warnings         []string `json:"warnings,omitempty"`
}

func (o *ResetOptions) applyDefaults() {
	if o.MachineIDPath == "" {
		o.MachineIDPath = "/etc/machine-id"
	}
	if o.DBusMachineIDPath == "" {
		o.DBusMachineIDPath = "/var/lib/dbus/machine-id"
	}
	if o.HostnamePath == "" {
		o.HostnamePath = "/etc/hostname"
	}
	if o.HostsPath == "" {
		o.HostsPath = "/etc/hosts"
	}
	if o.SSHDir == "" {
		o.SSHDir = "/etc/ssh"
	}
	if o.CageConfigDir == "" {
		o.CageConfigDir = "/etc/cage-net"
	}
	if o.HostProjectDir == "" {
		o.HostProjectDir = "/mnt/host-project"
	}
	if o.HomeDir == "" {
		o.HomeDir = resolveTargetHome(o.Username)
	}
	if o.RunCmd == nil {
		o.RunCmd = defaultRunCmd
	}
}

func resolveTargetHome(username string) string {
	u := strings.TrimSpace(username)
	if u == "" {
		u = strings.TrimSpace(os.Getenv("SUDO_USER"))
	}
	if u != "" && u != "root" {
		if usr, err := user.Lookup(u); err == nil && usr.HomeDir != "" {
			return usr.HomeDir
		}
		return filepath.Join("/home", u)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return "/root"
}

func defaultRunCmd(name string, args ...string) error {
	if _, err := exec.LookPath(name); err != nil {
		return err
	}
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s failed: %w (%s)", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ProtectedPaths returns the canonical set of paths that reset-identity MUST NEVER modify or delete.
func ProtectedPaths(opts ResetOptions) []string {
	opts.applyDefaults()
	paths := []string{
		filepath.Clean(filepath.Join(opts.CageConfigDir, "fallback.yaml")),
		filepath.Clean(filepath.Join(opts.CageConfigDir, "config.yaml")),
		filepath.Clean(opts.CageConfigDir),
		filepath.Clean(opts.HostProjectDir),
	}
	if opts.HomeDir != "" {
		paths = append(paths,
			filepath.Clean(filepath.Join(opts.HomeDir, "workspace")),
			filepath.Clean(filepath.Join(opts.HomeDir, ".ssh", "authorized_keys")),
			filepath.Clean(filepath.Join(opts.HomeDir, ".ssh")),
		)
	}
	return paths
}

// IsProtectedPath checks if target is equal to, inside, or an ancestor of any protected path.
func IsProtectedPath(target string, protected []string) bool {
	cleanTarget := filepath.Clean(target)
	for _, p := range protected {
		cleanP := filepath.Clean(p)
		if cleanTarget == cleanP {
			return true
		}
		// Prevent deleting inside a protected directory or deleting a parent that contains a protected path
		if isSubPath(cleanTarget, cleanP) || isSubPath(cleanP, cleanTarget) {
			return true
		}
	}
	return false
}

func isSubPath(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// ResetIdentity safely rotates guest machine-id, hostname, /etc/hosts, SSH host keys,
// and optionally cleans selected app caches while strictly preserving proxy configs,
// ~/workspace, /mnt/host-project, and SSH authorized_keys.
func ResetIdentity(opts ResetOptions) (ResetResult, error) {
	opts.applyDefaults()

	newHostname := strings.ToLower(strings.TrimSpace(opts.Hostname))
	if newHostname == "" {
		gen, err := GenerateHostname()
		if err != nil {
			return ResetResult{}, fmt.Errorf("generate hostname: %w", err)
		}
		newHostname = gen
	}
	if err := ValidateHostname(newHostname); err != nil {
		return ResetResult{}, err
	}

	newMachineID := strings.ToLower(strings.TrimSpace(opts.MachineID))
	if newMachineID == "" {
		gen, err := GenerateMachineID()
		if err != nil {
			return ResetResult{}, fmt.Errorf("generate machine-id: %w", err)
		}
		newMachineID = gen
	}
	if err := ValidateMachineID(newMachineID); err != nil {
		return ResetResult{}, err
	}

	oldHostname := readTrimmed(opts.HostnamePath)
	oldMachineID := readTrimmed(opts.MachineIDPath)

	protected := ProtectedPaths(opts)
	res := ResetResult{
		DryRun:         opts.DryRun,
		OldHostname:    oldHostname,
		NewHostname:    newHostname,
		OldMachineID:   oldMachineID,
		NewMachineID:   newMachineID,
		PreservedPaths: []string{
			filepath.Clean(filepath.Join(opts.CageConfigDir, "fallback.yaml")),
			filepath.Clean(filepath.Join(opts.CageConfigDir, "config.yaml")),
			filepath.Clean(filepath.Join(opts.HomeDir, "workspace")),
			filepath.Clean(opts.HostProjectDir),
			filepath.Clean(filepath.Join(opts.HomeDir, ".ssh", "authorized_keys")),
		},
	}

	// 1. Rotate /etc/machine-id and /var/lib/dbus/machine-id
	if !opts.DryRun {
		if err := writeFileEnsuringDir(opts.MachineIDPath, []byte(newMachineID+"\n"), 0444); err != nil {
			return res, fmt.Errorf("write machine-id: %w", err)
		}
		if err := syncDBusMachineID(opts.DBusMachineIDPath, opts.MachineIDPath, newMachineID); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("dbus machine-id sync: %v", err))
		}
	}

	// 2. Update /etc/hostname, /etc/hosts, and live kernel hostname via hostnamectl
	if !opts.DryRun {
		if err := writeFileEnsuringDir(opts.HostnamePath, []byte(newHostname+"\n"), 0644); err != nil {
			return res, fmt.Errorf("write hostname: %w", err)
		}
		if err := updateHostsFile(opts.HostsPath, oldHostname, newHostname); err != nil {
			return res, fmt.Errorf("update hosts file: %w", err)
		}
		if err := opts.RunCmd("hostnamectl", "set-hostname", newHostname); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("hostnamectl skipped/failed (will apply on reboot): %v", err))
		}
	}

	// 3. Regenerate SSH host keys (never touching user ~/.ssh/authorized_keys)
	if !opts.DryRun {
		if err := regenerateSSHHostKeys(opts.SSHDir, opts.RunCmd); err != nil {
			res.Warnings = append(res.Warnings, fmt.Sprintf("ssh host key regeneration: %v", err))
		} else {
			res.SSHHostKeysReset = true
		}
	} else {
		res.SSHHostKeysReset = true
	}

	// 4. Optional app cleanup (strictly guarded against protected paths)
	candidates := buildCleanupCandidates(opts)
	for _, target := range candidates {
		if IsProtectedPath(target, protected) {
			res.Warnings = append(res.Warnings, fmt.Sprintf("refused to clean protected path: %s", target))
			continue
		}
		if _, err := os.Stat(target); err != nil {
			continue
		}
		if !opts.DryRun {
			if err := os.RemoveAll(target); err != nil {
				res.Warnings = append(res.Warnings, fmt.Sprintf("clean %s: %v", target, err))
				continue
			}
		}
		res.CleanedPaths = append(res.CleanedPaths, target)
	}

	return res, nil
}

func readTrimmed(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func writeFileEnsuringDir(path string, content []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	// If file exists with read-only mode (like 0444 /etc/machine-id), make writable first.
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0200 == 0 {
		_ = os.Chmod(path, 0644)
	}
	if err := os.WriteFile(path, content, 0644); err != nil {
		return err
	}
	if perm != 0644 {
		_ = os.Chmod(path, perm)
	}
	return nil
}

func syncDBusMachineID(dbusPath, etcPath, machineID string) error {
	if dbusPath == "" {
		return nil
	}
	info, err := os.Lstat(dbusPath)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			linkTarget, lerr := os.Readlink(dbusPath)
			if lerr == nil && filepath.Clean(linkTarget) == filepath.Clean(etcPath) {
				// Symlink already points to /etc/machine-id.
				return nil
			}
		}
		return writeFileEnsuringDir(dbusPath, []byte(machineID+"\n"), 0444)
	}
	// Only create dbus machine-id if parent dir exists (standard Linux layout or test fixture).
	if _, derr := os.Stat(filepath.Dir(dbusPath)); derr == nil {
		return writeFileEnsuringDir(dbusPath, []byte(machineID+"\n"), 0444)
	}
	return nil
}

func updateHostsFile(hostsPath, oldHostname, newHostname string) error {
	existing, err := os.ReadFile(hostsPath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var lines []string
	if len(existing) > 0 {
		lines = strings.Split(strings.ReplaceAll(string(existing), "\r\n", "\n"), "\n")
	}

	updated127011 := false
	hasLocalhost := false
	out := make([]string, 0, len(lines)+2)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			out = append(out, line)
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) >= 2 && fields[0] == "127.0.0.1" {
			hasLocalhost = true
			// Replace old hostname if appended on 127.0.0.1 line, keeping localhost intact.
			if oldHostname != "" && oldHostname != "localhost" {
				newFields := []string{fields[0]}
				for _, tok := range fields[1:] {
					if tok == oldHostname {
						newFields = append(newFields, newHostname)
					} else {
						newFields = append(newFields, tok)
					}
				}
				out = append(out, strings.Join(newFields, "\t"))
				continue
			}
		}
		if len(fields) >= 2 && fields[0] == "127.0.1.1" {
			out = append(out, "127.0.1.1\t"+newHostname)
			updated127011 = true
			continue
		}
		out = append(out, line)
	}

	// Trim trailing blank lines before appending missing entries
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	if !hasLocalhost {
		out = append(out, "127.0.0.1\tlocalhost")
	}
	if !updated127011 {
		out = append(out, "127.0.1.1\t"+newHostname)
	}

	content := strings.Join(out, "\n") + "\n"
	return writeFileEnsuringDir(hostsPath, []byte(content), 0644)
}

func regenerateSSHHostKeys(sshDir string, runCmd func(name string, args ...string) error) error {
	if sshDir == "" {
		return nil
	}
	entries, err := os.ReadDir(sshDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, "ssh_host_") && (strings.HasSuffix(name, "_key") || strings.HasSuffix(name, "_key.pub")) {
			_ = os.Remove(filepath.Join(sshDir, name))
		}
	}
	return runCmd("ssh-keygen", "-A")
}

func buildCleanupCandidates(opts ResetOptions) []string {
	var paths []string
	home := opts.HomeDir
	if home == "" {
		return paths
	}
	if opts.CleanClaude {
		paths = append(paths,
			filepath.Join(home, ".claude"),
			filepath.Join(home, ".claude.json"),
			filepath.Join(home, ".config", "claude"),
			filepath.Join(home, ".config", "Claude"),
		)
	}
	if opts.CleanBrowser {
		paths = append(paths,
			filepath.Join(home, ".config", "google-chrome"),
			filepath.Join(home, ".config", "chromium"),
			filepath.Join(home, ".config", "BraveSoftware"),
			filepath.Join(home, ".mozilla"),
			filepath.Join(home, ".cache", "google-chrome"),
			filepath.Join(home, ".cache", "chromium"),
			filepath.Join(home, ".cache", "mozilla"),
		)
	}
	if opts.CleanCaches {
		paths = append(paths,
			filepath.Join(home, ".cache"),
			filepath.Join(home, ".npm", "_cacache"),
		)
	}
	return paths
}
