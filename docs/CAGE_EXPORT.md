# `cage-export` — Cross-Platform Clean VM Image Exporter & Multi-Format Converter

`cage-export` turns an existing **Claude Cage** (`Lee-xeo/Claude-Cage`, Lima v2 + Debian 13), an `age`-encrypted `.tar.gz.age` backup, or any standalone Linux VM disk (`.qcow2`, `.vhdx`, `.vmdk`, `.vdi`, `.raw`, `.img`) into a clean, bootable, portable VM image in one command across **6 hypervisor formats**:

| Format | Target Hypervisor(s) | Output File | Auto-Generated Helper |
| --- | --- | --- | --- |
| `vhdx` | Windows Hyper-V Generation 2 (UEFI, dynamic, 1 MiB aligned) | `<name>.vhdx` | `Import-HyperV.ps1` (PS 5.1+ compatible) |
| `vdi` | Oracle VirtualBox | `<name>.vdi` | `Import-VirtualBox.sh` |
| `ova` | VirtualBox / VMware Workstation / Fusion / ESXi (one-click import) | `<name>.ova` | `Import-VirtualBox.sh` |
| `vmdk` | VMware Workstation / Fusion / ESXi (`streamOptimized`) | `<name>.vmdk` | `Import-VMware.vmx` |
| `qcow2` | QEMU / KVM / Proxmox / macOS UTM (compressed) | `<name>.qcow2` | `Start-KVM.sh` |
| `raw` | Universal raw image (`dd` / cloud / KVM) | `<name>.img` | `Start-KVM.sh` |

Every run also emits `SHA256SUMS.txt` covering all exported images.

---

## Quick Start

### 1. Check Host Prerequisites (`doctor`)

```bash
cage-export doctor
# Or machine-readable JSON:
cage-export doctor --json
```

### 2. Preview Without Touching Any Disk (`--dry-run`)

```bash
cage-export \
  --input ~/.lima/claude-cage \
  --format vhdx,ova,qcow2 \
  --mode clean \
  --network cage-os \
  --dry-run
```

### 3. Export from Original Claude Cage / Lima Directory

```bash
# Stop the VM first (cage-export refuses to run if ha.pid/lock/sock indicates a running VM, unless --force)
limactl stop claude-cage

# Produce Hyper-V VHDX + VirtualBox/VMware OVA in one command
cage-export \
  --input ~/.lima/claude-cage \
  --format vhdx,ova \
  --output ./dist-export/claude-cage
```

### 4. Export from `age`-Encrypted Backup (`.tar.gz.age`)

```bash
# Interactive hidden passphrase prompt (password is NEVER passed in argv or logged)
cage-export \
  --input ./claude-cage-backup.tar.gz.age \
  --format vhdx,qcow2 \
  --output ./dist-export/from-backup

# Non-interactive via password file (chmod 600)
cage-export \
  --input ./claude-cage-backup.tar.gz.age \
  --password-file ./backup-pass.txt \
  --format ova,vdi \
  --output ./dist-export/from-backup
```

### 5. Fast Pure Format Conversion (`--skip-clean`)

Skip offline mount/chroot sysprep when you already have a clean disk and only need multi-format conversion + OVA packaging + import scripts:

```bash
cage-export \
  --input ./existing-cage.qcow2 \
  --format vhdx,ova,vdi \
  --skip-clean \
  --output ./dist-export/converted
```

### 6. Windows Host Usage (`cage-export.exe`)

On Windows, `cage-export.exe` automatically bridges Linux `losetup` + `mount` + `chroot` + `qemu-img` steps via **WSL2** (preferred) or **Docker** (`--privileged`, using `scripts/export/Dockerfile.exporter`), transparently translating paths (`D:\vms\disk.qcow2` → `/mnt/d/vms/disk.qcow2`) and writing final artifacts directly to your Windows `--output` folder:

```powershell
# Auto-detect WSL2 (preferred) or Docker fallback
.\cage-export.exe --input D:\Backups\claude-cage.tar.gz.age --format vhdx,ova --output D:\ExportedVM

# Explicitly force WSL2 with a specific distro
.\cage-export.exe --input D:\Backups\disk.qcow2 --format vhdx --backend wsl --wsl-distro Ubuntu-24.04 --output D:\ExportedVM

# Explicitly force Docker fallback
.\cage-export.exe --input D:\Backups\disk.qcow2 --format vhdx --backend docker --output D:\ExportedVM

# Fast format conversion with native qemu-img.exe (no WSL2/Docker required)
.\cage-export.exe --input D:\Backups\disk.qcow2 --format vhdx,ova --skip-clean --output D:\ExportedVM
```

---

## Cleaning Modes (`--mode`)

| Mode | What Is Preserved | What Is Scrubbed |
| --- | --- | --- |
| `clean` *(default)* | Installed dev toolchains (`apt` packages, Node.js, Python/`uv`, Claude Code, Codex, `git`, `gh`, `tmux`, `ripgrep`) | `/etc/machine-id`, `/var/lib/dbus/machine-id`, `/etc/ssh/ssh_host_*`, `/var/log/*`, `/tmp/*`, apt `.deb` caches, shell histories, personal credentials (`~/.claude`, `~/.claude.json`, `~/.codex`, `~/.config/gh`, `~/.aws`, `~/.kube`, `~/.ssh/id_*`, `~/.ssh/authorized_keys`, `~/.netrc`, `~/.git-credentials`), browser profiles/cookies, original Claude Cage / Lima proxy secrets & env vars, cloud-init instance locks |
| `migrate` | User workspace, dev toolchains, and personal configs/credentials (`~/.claude`, `~/.codex`, `~/.ssh`, etc.) | Only original Claude Cage / Lima host-coupling artifacts (`lima-guestagent`, stale host mounts, conflicting Lima network/firewall daemons) and cloud-init instance locks |

---

## Network Modes (`--network`)

| Mode | Behavior Inside Exported VM |
| --- | --- |
| `cage-os` *(default)* | Removes original Claude Cage / Lima guestagent and conflicting proxy/nftables rules; creates `cage-proxy` user; injects staged `cage-netd`, `cage-net`, `mihomo` (when provided in `--cage-assets`), `apply-seed.sh`, `boot-lock.nft`, `cage-boot-lock.service`, `cage-seed.service`, and `cage-netd.service`; configures NoCloud `CIDATA` cloud-init, IPv4-only universal DHCP (`e*`, `mv-*`) for both Netplan and `systemd-networkd` (Debian 13), IPv6 sysctl disable, and `DNSStubListener=no`. Ready for zero-knowledge `cage-seed.iso` & ClashForge 1:1 takeover. |
| `plain` | Removes original Cage/Lima network locks and `cage-boot-lock`/`cage-netd` units; restores universal DHCP (`e*`, `mv-*`) and standard DNS so the image boots cleanly with direct internet access on any hypervisor. |

---

## Cross-Hypervisor Bootability Hardening

During offline cleaning (`scripts/export/cage-export-clean.sh`), `cage-export` automatically applies portability fixes so a disk originally built for Lima/QEMU boots smoothly on Hyper-V Gen 2, VirtualBox EFI, VMware EFI, and KVM:

1. **`/etc/fstab` Hardening**: Removes stale `9p`/`virtiofs`/`lima`/`host0` host-mount lines that would block boot, and rewrites hardcoded `/dev/vd*`, `/dev/sd*`, `/dev/nvme*` root/boot/EFI entries to `UUID=` using `blkid`.
2. **NIC Portability**: Removes persistent MAC/interface udev rules (`70-persistent-net.rules`, etc.) and installs wildcard `e*` + `mv-*` DHCP rules for both Netplan (Ubuntu) and `systemd-networkd` (Debian 13).
3. **UEFI Fallback Bootloader**: Copies `EFI/ubuntu|debian/{shim,grub}x64.efi` (or `aa64.efi`) to `EFI/BOOT/BOOTX64.EFI` (or `BOOTAA64.EFI`) if absent — essential because Hyper-V Gen 2, VirtualBox EFI, and VMware EFI do not inherit source NVRAM boot entries.
4. **Loop & Mount Leak Safety**: `trap cleanup EXIT INT TERM` guarantees bind mounts (`/dev`, `/proc`, `/sys`, `/run`, `/boot/efi`, `/boot`, rootfs) and `losetup -d` always release even on failure or `Ctrl+C`.
5. **Compaction & Alignment**: Runs `fstrim` inside the mounted guest before detach, and pads the raw image to an exact **1 MiB boundary** before VHDX conversion (required by Hyper-V Generation 2).

---

## Architecture Overview

```text
Input Source                          Execution Pipeline                          Outputs
------------                          ------------------                          -------
• Lima dir (disk / diffdisk+basedisk)  1. Source detection + running-VM guard     • <name>.vhdx  + Import-HyperV.ps1
• Encrypted backup (.tar.gz.age)   ──► 2. Go-native age scrypt decrypt & untar ──►• <name>.vdi   + Import-VirtualBox.sh
• Direct disk (.qcow2/.vhdx/...)       3. Flatten backing chain -> raw (qemu-img) • <name>.ova   (pure-Go DMTF OVF 1.0)
                                       4. Offline sysprep (cage-export-clean.sh)  • <name>.vmdk  + Import-VMware.vmx
                                       5. 1 MiB align + multi-format convert      • <name>.qcow2 + Start-KVM.sh
                                       6. Pure-Go OVA + SHA256SUMS + scaffolds    • <name>.img   + SHA256SUMS.txt

Host Backends:
• Linux   : native (qemu-img + losetup -fP + mount + chroot)
• Windows : auto-bridge -> WSL2 (/mnt/<drive>/...) -> Docker (--privileged) -> native (--skip-clean)
```

### Pure-Go DMTF OVA Packaging (`internal/exporter/ova.go`)

`cage-export` builds `.ova` files directly in Go without external `ovftool` or VirtualBox dependencies, adhering strictly to DMTF DSP0243:
- Standard **POSIX USTAR** tar archive (`tar.FormatUSTAR`).
- Strict entry ordering: `<name>.ovf` first, `<name>.mf` second, `<name>-disk1.vmdk` (`streamOptimized`) third.
- Streaming SHA256 calculation for `.mf` (`SHA256(<file>)= <hex>`) so multi-gigabyte VMDKs never buffer in memory.
- OVF 1.0 XML with `vmx-14` hardware family, AHCI SATA controller, optional CD/DVD drive for `cage-seed.iso`, `E1000` NIC, and `firmware=efi` hint.

---

## Building from Source

```bash
# Native build
go build -o cage-export ./cmd/cage-export

# Cross-compile for Windows (amd64)
GOOS=windows GOARCH=amd64 go build -o cage-export.exe ./cmd/cage-export

# Cross-compile for Linux (amd64)
GOOS=linux GOARCH=amd64 go build -o cage-export ./cmd/cage-export

# Run unit tests
go test -v ./internal/exporter ./cmd/cage-export
```
