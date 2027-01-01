package fingerprint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateProfileZeroHypervisorLeaksAndValidFields(t *testing.T) {
	seenHosts := make(map[string]bool)
	seenUUIDs := make(map[string]bool)
	seenMACs := make(map[string]bool)

	for i := 0; i < 64; i++ {
		p, err := Generate()
		if err != nil {
			t.Fatalf("Generate() #%d failed: %v", i, err)
		}
		if err := ValidateProfile(p); err != nil {
			t.Fatalf("ValidateProfile() #%d failed: %v", i, err)
		}
		if p.SMBIOS.Chassis.Type != 3 {
			t.Fatalf("expected desktop chassis type 3, got %d", p.SMBIOS.Chassis.Type)
		}
		if p.AudioDisplay.Summary == "" || !strings.Contains(p.AudioDisplay.Summary, "·") {
			t.Fatalf("unexpected audio/display summary: %q", p.AudioDisplay.Summary)
		}
		seenHosts[p.Hostname] = true
		seenUUIDs[p.UUID] = true
		seenMACs[p.MACAddress] = true

		// Ensure QEMU args contain -uuid and all three SMBIOS types with zero hypervisor strings.
		args := QEMUArgs(p)
		joined := strings.ToLower(strings.Join(args, " "))
		if !strings.Contains(joined, "-uuid "+strings.ToLower(p.UUID)) {
			t.Fatalf("QEMUArgs missing -uuid: %v", args)
		}
		for _, typ := range []string{"type=1,", "type=2,", "type=3,"} {
			if !strings.Contains(joined, typ) {
				t.Fatalf("QEMUArgs missing %s: %v", typ, args)
			}
		}
		for _, forbidden := range []string{"qemu", "kvm", "hyper-v", "microsoft", "vmware", "virtualbox", "virtual"} {
			if strings.Contains(joined, forbidden) {
				t.Fatalf("QEMUArgs leaked forbidden string %q: %s", forbidden, joined)
			}
		}
	}

	if len(seenUUIDs) < 60 || len(seenMACs) < 60 || len(seenHosts) < 60 {
		t.Fatalf("expected high entropy across 64 profiles, got hosts=%d uuids=%d macs=%d",
			len(seenHosts), len(seenUUIDs), len(seenMACs))
	}
}

func TestValidateMAC(t *testing.T) {
	valid := []string{
		"00:1b:21:4a:9c:12",
		"04:d4:c4:ab:cd:ef",
		"d8:cb:8a:11:22:33",
		"b4:2e:99:fe:dc:ba",
		"70:85:c2:01:02:03",
		"00:e0:4c:55:66:77",
	}
	for _, mac := range valid {
		if err := ValidateMAC(mac); err != nil {
			t.Errorf("expected valid consumer MAC %s, got error: %v", mac, err)
		}
	}

	invalid := []string{
		"00:15:5d:12:34:56", // Hyper-V
		"52:54:00:ab:cd:ef", // QEMU/KVM
		"00:0c:29:11:22:33", // VMware
		"00:50:56:44:55:66", // VMware
		"08:00:27:77:88:99", // VirtualBox
		"00:16:3e:01:02:03", // Xen
		"00:1c:42:aa:bb:cc", // Parallels
		"01:1b:21:11:22:33", // Multicast bit set
		"00:00:00:00:00:00", // All zero
		"ff:ff:ff:ff:ff:ff", // Broadcast
		"not-a-mac",
	}
	for _, mac := range invalid {
		if err := ValidateMAC(mac); err == nil {
			t.Errorf("expected MAC %s to be rejected", mac)
		}
	}
}

func TestQEMUArgsEscapesCommasInVendorNames(t *testing.T) {
	p, err := Generate()
	if err != nil {
		t.Fatal(err)
	}
	p.SMBIOS.System.Manufacturer = "Micro-Star International Co., Ltd."
	p.SMBIOS.Baseboard.Manufacturer = "Gigabyte Technology Co., Ltd."
	args := QEMUArgs(p)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "Micro-Star International Co.,, Ltd.") {
		t.Fatalf("expected comma escaping in type=1 manufacturer: %s", joined)
	}
	if !strings.Contains(joined, "Gigabyte Technology Co.,, Ltd.") {
		t.Fatalf("expected comma escaping in type=2 manufacturer: %s", joined)
	}
}

func TestInspectPathsDetectsHypervisorLeaks(t *testing.T) {
	dmi := t.TempDir()
	machineIDFile := filepath.Join(t.TempDir(), "machine-id")
	_ = os.WriteFile(machineIDFile, []byte("0123456789abcdef0123456789abcdef\n"), 0644)
	_ = os.WriteFile(filepath.Join(dmi, "sys_vendor"), []byte("Microsoft Corporation\n"), 0644)
	_ = os.WriteFile(filepath.Join(dmi, "product_name"), []byte("Virtual Machine\n"), 0644)
	_ = os.WriteFile(filepath.Join(dmi, "bios_vendor"), []byte("SeaBIOS\n"), 0644)

	rep := InspectPaths(dmi, machineIDFile)
	if rep.Clean {
		t.Fatalf("expected leaks to be detected on Hyper-V/SeaBIOS fixture")
	}
	if len(rep.HypervisorLeaks) < 3 {
		t.Fatalf("expected at least 3 leaks, got %v", rep.HypervisorLeaks)
	}
}

func TestResetIdentitySafePreservationAndCleanup(t *testing.T) {
	root := t.TempDir()
	etcDir := filepath.Join(root, "etc")
	dbusDir := filepath.Join(root, "var", "lib", "dbus")
	sshDir := filepath.Join(etcDir, "ssh")
	cageDir := filepath.Join(etcDir, "cage-net")
	homeDir := filepath.Join(root, "home", "agent")
	workspaceDir := filepath.Join(homeDir, "workspace")
	userSSHDir := filepath.Join(homeDir, ".ssh")
	hostProjectDir := filepath.Join(root, "mnt", "host-project")

	for _, d := range []string{etcDir, dbusDir, sshDir, cageDir, workspaceDir, userSSHDir, hostProjectDir} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}

	// Seed existing machine identity & protected files
	machineIDPath := filepath.Join(etcDir, "machine-id")
	dbusMachineIDPath := filepath.Join(dbusDir, "machine-id")
	hostnamePath := filepath.Join(etcDir, "hostname")
	hostsPath := filepath.Join(etcDir, "hosts")
	fallbackPath := filepath.Join(cageDir, "fallback.yaml")
	configPath := filepath.Join(cageDir, "config.yaml")
	authKeysPath := filepath.Join(userSSHDir, "authorized_keys")
	wsFile := filepath.Join(workspaceDir, "important.go")
	hostFile := filepath.Join(hostProjectDir, "README.md")

	_ = os.WriteFile(machineIDPath, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), 0444)
	_ = os.WriteFile(dbusMachineIDPath, []byte("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n"), 0444)
	_ = os.WriteFile(hostnamePath, []byte("old-cage-01\n"), 0644)
	_ = os.WriteFile(hostsPath, []byte("127.0.0.1\tlocalhost\n127.0.1.1\told-cage-01\n"), 0644)
	_ = os.WriteFile(fallbackPath, []byte("proxies:\n  - name: secret\n"), 0600)
	_ = os.WriteFile(configPath, []byte("mode: auto\n"), 0644)
	_ = os.WriteFile(authKeysPath, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest user@pc\n"), 0600)
	_ = os.WriteFile(wsFile, []byte("package main\n"), 0644)
	_ = os.WriteFile(hostFile, []byte("# Host Project\n"), 0644)

	// Seed old SSH host keys and optional app artifacts
	oldHostKey := filepath.Join(sshDir, "ssh_host_ed25519_key")
	oldHostPub := filepath.Join(sshDir, "ssh_host_ed25519_key.pub")
	_ = os.WriteFile(oldHostKey, []byte("old-private-key"), 0600)
	_ = os.WriteFile(oldHostPub, []byte("old-public-key"), 0644)

	claudeDir := filepath.Join(homeDir, ".claude")
	claudeJSON := filepath.Join(homeDir, ".claude.json")
	chromeDir := filepath.Join(homeDir, ".config", "google-chrome")
	cacheDir := filepath.Join(homeDir, ".cache")
	_ = os.MkdirAll(claudeDir, 0755)
	_ = os.WriteFile(filepath.Join(claudeDir, "session.json"), []byte("{}"), 0600)
	_ = os.WriteFile(claudeJSON, []byte(`{"oauth":"token"}`), 0600)
	_ = os.MkdirAll(chromeDir, 0755)
	_ = os.WriteFile(filepath.Join(chromeDir, "Cookies"), []byte("cookie"), 0600)
	_ = os.MkdirAll(cacheDir, 0755)
	_ = os.WriteFile(filepath.Join(cacheDir, "temp.bin"), []byte("cache"), 0644)

	var ranCmds []string
	res, err := ResetIdentity(ResetOptions{
		Hostname:          "b850ilt-7k3m9a",
		MachineID:         "1234567890abcdef1234567890abcdef",
		CleanClaude:       true,
		CleanBrowser:      true,
		CleanCaches:       true,
		MachineIDPath:     machineIDPath,
		DBusMachineIDPath: dbusMachineIDPath,
		HostnamePath:      hostnamePath,
		HostsPath:         hostsPath,
		SSHDir:            sshDir,
		HomeDir:           homeDir,
		CageConfigDir:     cageDir,
		HostProjectDir:    hostProjectDir,
		RunCmd: func(name string, args ...string) error {
			ranCmds = append(ranCmds, name+" "+strings.Join(args, " "))
			if name == "ssh-keygen" {
				// Simulate regenerating host key
				_ = os.WriteFile(filepath.Join(sshDir, "ssh_host_ed25519_key"), []byte("new-private-key"), 0600)
			}
			return nil
		},
	})
	if err != nil {
		t.Fatalf("ResetIdentity failed: %v", err)
	}

	if res.OldHostname != "old-cage-01" || res.NewHostname != "b850ilt-7k3m9a" {
		t.Fatalf("unexpected hostname transition: %+v", res)
	}
	if res.OldMachineID != "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || res.NewMachineID != "1234567890abcdef1234567890abcdef" {
		t.Fatalf("unexpected machine-id transition: %+v", res)
	}
	if !res.SSHHostKeysReset {
		t.Fatalf("expected SSHHostKeysReset=true")
	}

	// Verify rotated files
	if got := readTrimmed(machineIDPath); got != "1234567890abcdef1234567890abcdef" {
		t.Fatalf("machine-id not updated: %q", got)
	}
	if got := readTrimmed(dbusMachineIDPath); got != "1234567890abcdef1234567890abcdef" {
		t.Fatalf("dbus machine-id not updated: %q", got)
	}
	if got := readTrimmed(hostnamePath); got != "b850ilt-7k3m9a" {
		t.Fatalf("hostname file not updated: %q", got)
	}
	hostsData, _ := os.ReadFile(hostsPath)
	if !strings.Contains(string(hostsData), "127.0.1.1\tb850ilt-7k3m9a") || strings.Contains(string(hostsData), "old-cage-01") {
		t.Fatalf("/etc/hosts not properly updated:\n%s", string(hostsData))
	}
	if got := readTrimmed(oldHostKey); got != "new-private-key" {
		t.Fatalf("expected regenerated SSH host key, got %q", got)
	}
	if _, err := os.Stat(oldHostPub); !os.IsNotExist(err) {
		t.Fatalf("expected old ssh_host_ed25519_key.pub to be removed")
	}

	// Verify optional app artifacts were cleaned
	for _, removed := range []string{claudeDir, claudeJSON, chromeDir, cacheDir} {
		if _, err := os.Stat(removed); !os.IsNotExist(err) {
			t.Errorf("expected %s to be cleaned", removed)
		}
	}

	// CRITICAL: Verify all protected files are 100% untouched!
	mustKeep := map[string]string{
		fallbackPath: "proxies:\n  - name: secret\n",
		configPath:   "mode: auto\n",
		authKeysPath: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITest user@pc\n",
		wsFile:       "package main\n",
		hostFile:     "# Host Project\n",
	}
	for path, want := range mustKeep {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("PROTECTED FILE MISSING %s: %v", path, err)
		}
		if string(got) != want {
			t.Fatalf("PROTECTED FILE MODIFIED %s: got %q want %q", path, string(got), want)
		}
	}

	// Verify commands were invoked
	joinedCmds := strings.Join(ranCmds, " | ")
	if !strings.Contains(joinedCmds, "hostnamectl set-hostname b850ilt-7k3m9a") {
		t.Errorf("expected hostnamectl call, got %s", joinedCmds)
	}
	if !strings.Contains(joinedCmds, "ssh-keygen -A") {
		t.Errorf("expected ssh-keygen -A call, got %s", joinedCmds)
	}
}

func TestIsProtectedPathPreventsAccidentalDeletion(t *testing.T) {
	opts := ResetOptions{
		CageConfigDir:  "/etc/cage-net",
		HostProjectDir: "/mnt/host-project",
		HomeDir:        "/home/agent",
	}
	protected := ProtectedPaths(opts)

	blocked := []string{
		"/etc/cage-net/fallback.yaml",
		"/etc/cage-net/config.yaml",
		"/etc/cage-net",
		"/mnt/host-project",
		"/mnt/host-project/my-repo",
		"/home/agent/workspace",
		"/home/agent/workspace/project",
		"/home/agent/.ssh/authorized_keys",
		"/home/agent/.ssh",
		"/home/agent", // ancestor of protected workspace & .ssh!
	}
	for _, p := range blocked {
		if !IsProtectedPath(p, protected) {
			t.Errorf("expected %s to be protected", p)
		}
	}

	allowed := []string{
		"/home/agent/.claude",
		"/home/agent/.claude.json",
		"/home/agent/.config/google-chrome",
		"/home/agent/.cache",
	}
	for _, p := range allowed {
		if IsProtectedPath(p, protected) {
			t.Errorf("expected %s to be cleanable (not protected)", p)
		}
	}
}
