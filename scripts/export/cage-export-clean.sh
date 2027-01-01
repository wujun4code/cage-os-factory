#!/usr/bin/env bash
set -euo pipefail

# cage-export-clean.sh
# Offline guest rootfs sysprep, Cage OS / plain network configuration, and
# cross-hypervisor bootability hardening for a raw Linux VM disk image.
# Supports Debian 13 (original Claude Cage / Lima), Ubuntu 24.04 (Cage OS),
# and generic GPT/UEFI or MBR Linux disk images.

RAW_DISK=""
MODE="clean"
NETWORK="cage-os"
CAGE_ASSETS_DIR=""
TARGET_ARCH="amd64"

usage() {
  cat <<'EOF'
Usage: cage-export-clean.sh --raw <disk.raw> [options]

Options:
  --raw <path>          Path to standalone raw disk image (required)
  --mode <mode>         clean (default) | migrate
  --network <mode>      cage-os (default) | plain
  --cage-assets <dir>   Directory containing staged Cage OS binaries & systemd units
  --arch <arch>         Target CPU arch: amd64 (default) | arm64
  -h, --help            Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --raw)
      RAW_DISK="$2"
      shift 2
      ;;
    --mode)
      MODE="$2"
      shift 2
      ;;
    --network)
      NETWORK="$2"
      shift 2
      ;;
    --cage-assets)
      CAGE_ASSETS_DIR="$2"
      shift 2
      ;;
    --arch)
      TARGET_ARCH="$2"
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "[cage-export-clean] ERROR: Unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [[ -z "$RAW_DISK" ]]; then
  echo "[cage-export-clean] ERROR: --raw is required" >&2
  exit 2
fi
if [[ ! -f "$RAW_DISK" ]]; then
  echo "[cage-export-clean] ERROR: Raw disk not found: $RAW_DISK" >&2
  exit 1
fi
if [[ "$MODE" != "clean" && "$MODE" != "migrate" ]]; then
  echo "[cage-export-clean] ERROR: Unsupported --mode '$MODE' (expected clean or migrate)" >&2
  exit 2
fi
if [[ "$NETWORK" != "cage-os" && "$NETWORK" != "plain" ]]; then
  echo "[cage-export-clean] ERROR: Unsupported --network '$NETWORK' (expected cage-os or plain)" >&2
  exit 2
fi
if [[ "$(id -u)" -ne 0 ]]; then
  echo "[cage-export-clean] ERROR: Root privileges are required for losetup/mount/chroot." >&2
  exit 1
fi

LOOP_DEV=""
WORK_MNT="$(mktemp -d /tmp/cage-export-mnt.XXXXXX)"
PROBE_MNT="$(mktemp -d /tmp/cage-export-probe.XXXXXX)"

cleanup() {
  set +e
  if [[ -n "${PROBE_MNT:-}" ]] && mountpoint -q "$PROBE_MNT" 2>/dev/null; then
    umount -lf "$PROBE_MNT" 2>/dev/null || true
  fi
  if [[ -n "${WORK_MNT:-}" ]]; then
    for sub in dev/pts dev proc sys run boot/efi boot; do
      if mountpoint -q "$WORK_MNT/$sub" 2>/dev/null; then
        umount -lf "$WORK_MNT/$sub" 2>/dev/null || true
      fi
    done
    if mountpoint -q "$WORK_MNT" 2>/dev/null; then
      umount -lf "$WORK_MNT" 2>/dev/null || true
    fi
    rmdir "$WORK_MNT" 2>/dev/null || true
  fi
  if [[ -n "${PROBE_MNT:-}" ]]; then
    rmdir "$PROBE_MNT" 2>/dev/null || true
  fi
  if [[ -n "${LOOP_DEV:-}" ]]; then
    losetup -d "$LOOP_DEV" 2>/dev/null || true
  fi
}
trap cleanup EXIT INT TERM

echo "[cage-export-clean] Attaching loop device for $RAW_DISK ..."
LOOP_DEV="$(losetup -fP --show "$RAW_DISK")"
echo "[cage-export-clean] Loop device: $LOOP_DEV"

if command -v partprobe >/dev/null 2>&1; then
  partprobe "$LOOP_DEV" 2>/dev/null || true
fi
if command -v udevadm >/dev/null 2>&1; then
  udevadm settle 2>/dev/null || true
fi
sleep 1

detect_partitions() {
  ROOT_PART=""
  BOOT_PART=""
  EFI_PART=""

  # 1. Try common cloud image rootfs labels first (Ubuntu & Debian cloud images)
  for lbl in cloudimg-rootfs rootfs debian-root ubuntu-root root; do
    cand="$(blkid -t "LABEL=${lbl}" -o device "${LOOP_DEV}"p* 2>/dev/null | head -n 1 || true)"
    if [[ -n "$cand" ]]; then
      ROOT_PART="$cand"
      break
    fi
  done

  # 2. Fallback: probe every Linux filesystem partition for /etc/os-release or /etc/fstab
  if [[ -z "$ROOT_PART" ]]; then
    for part in "${LOOP_DEV}"p*; do
      [[ -b "$part" ]] || continue
      fstype="$(blkid -s TYPE -o value "$part" 2>/dev/null || true)"
      case "$fstype" in
        ext4|ext3|ext2|xfs|btrfs)
          if mount -o ro "$part" "$PROBE_MNT" 2>/dev/null; then
            if [[ -f "$PROBE_MNT/etc/os-release" || -f "$PROBE_MNT/etc/fstab" ]]; then
              ROOT_PART="$part"
              umount "$PROBE_MNT" 2>/dev/null || true
              break
            fi
            umount "$PROBE_MNT" 2>/dev/null || true
          fi
          ;;
      esac
    done
  fi

  # 3. Last resort: check unpartitioned raw filesystem directly on $LOOP_DEV
  if [[ -z "$ROOT_PART" ]]; then
    fstype="$(blkid -s TYPE -o value "$LOOP_DEV" 2>/dev/null || true)"
    if [[ -n "$fstype" ]]; then
      ROOT_PART="$LOOP_DEV"
    fi
  fi

  if [[ -z "$ROOT_PART" ]]; then
    echo "[cage-export-clean] ERROR: Unable to locate Linux rootfs partition on $LOOP_DEV" >&2
    lsblk -f "$LOOP_DEV" >&2 || true
    exit 1
  fi

  # Detect separate /boot partition (e.g. Ubuntu 24.04 cloudimg partition 16)
  for lbl in BOOT boot; do
    cand="$(blkid -t "LABEL=${lbl}" -o device "${LOOP_DEV}"p* 2>/dev/null | head -n 1 || true)"
    if [[ -n "$cand" && "$cand" != "$ROOT_PART" ]]; then
      BOOT_PART="$cand"
      break
    fi
  done

  # Detect EFI System Partition (vfat/fat32)
  for lbl in UEFI EFI ESP uefi efi; do
    cand="$(blkid -t "LABEL=${lbl}" -o device "${LOOP_DEV}"p* 2>/dev/null | head -n 1 || true)"
    if [[ -n "$cand" && "$cand" != "$ROOT_PART" ]]; then
      EFI_PART="$cand"
      break
    fi
  done

  if [[ -z "$EFI_PART" ]]; then
    for part in "${LOOP_DEV}"p*; do
      [[ -b "$part" && "$part" != "$ROOT_PART" && "$part" != "$BOOT_PART" ]] || continue
      fstype="$(blkid -s TYPE -o value "$part" 2>/dev/null || true)"
      if [[ "$fstype" == "vfat" || "$fstype" == "fat32" ]]; then
        EFI_PART="$part"
        break
      fi
    done
  fi
}

detect_partitions
echo "[cage-export-clean] Detected partitions: ROOT=${ROOT_PART} BOOT=${BOOT_PART:-none} EFI=${EFI_PART:-none}"

ROOT_FSTYPE="$(blkid -s TYPE -o value "$ROOT_PART" 2>/dev/null || echo ext4)"
if [[ "$ROOT_FSTYPE" == "ext4" || "$ROOT_FSTYPE" == "ext3" || "$ROOT_FSTYPE" == "ext2" ]]; then
  e2fsck -fy "$ROOT_PART" >/dev/null 2>&1 || true
fi

mount "$ROOT_PART" "$WORK_MNT"
if [[ -n "$BOOT_PART" ]]; then
  mkdir -p "$WORK_MNT/boot"
  mount "$BOOT_PART" "$WORK_MNT/boot"
fi
if [[ -n "$EFI_PART" ]]; then
  mkdir -p "$WORK_MNT/boot/efi"
  mount "$EFI_PART" "$WORK_MNT/boot/efi"
fi

# Detect guest OS & architecture hints
GUEST_OS_ID="linux"
if [[ -f "$WORK_MNT/etc/os-release" ]]; then
  GUEST_OS_ID="$(awk -F= '/^ID=/{gsub(/"/,"",$2); print $2}' "$WORK_MNT/etc/os-release" || echo linux)"
fi
echo "[cage-export-clean] Guest OS detected: ${GUEST_OS_ID} (mode=${MODE}, network=${NETWORK})"

# Helper to test if chroot binary execution works (same arch or binfmt_misc available)
CAN_CHROOT_EXEC=0
mount --bind /dev "$WORK_MNT/dev"
mount --bind /dev/pts "$WORK_MNT/dev/pts"
mount -t proc proc "$WORK_MNT/proc"
mount -t sysfs sysfs "$WORK_MNT/sys"
mount -t tmpfs tmpfs "$WORK_MNT/run"
if chroot "$WORK_MNT" /bin/true 2>/dev/null; then
  CAN_CHROOT_EXEC=1
fi
echo "[cage-export-clean] Chroot execution capability: ${CAN_CHROOT_EXEC}"

enable_systemd_unit() {
  local unit="$1"
  local target="$2"
  if [[ "$CAN_CHROOT_EXEC" -eq 1 ]] && chroot "$WORK_MNT" command -v systemctl >/dev/null 2>&1; then
    chroot "$WORK_MNT" systemctl enable "$unit" >/dev/null 2>&1 || true
  fi
  mkdir -p "$WORK_MNT/etc/systemd/system/${target}.wants"
  if [[ -f "$WORK_MNT/etc/systemd/system/${unit}" ]]; then
    ln -sf "/etc/systemd/system/${unit}" "$WORK_MNT/etc/systemd/system/${target}.wants/${unit}"
  elif [[ -f "$WORK_MNT/lib/systemd/system/${unit}" ]]; then
    ln -sf "/lib/systemd/system/${unit}" "$WORK_MNT/etc/systemd/system/${target}.wants/${unit}"
  elif [[ -f "$WORK_MNT/usr/lib/systemd/system/${unit}" ]]; then
    ln -sf "/usr/lib/systemd/system/${unit}" "$WORK_MNT/etc/systemd/system/${target}.wants/${unit}"
  fi
}

disable_systemd_unit() {
  local unit="$1"
  if [[ "$CAN_CHROOT_EXEC" -eq 1 ]] && chroot "$WORK_MNT" command -v systemctl >/dev/null 2>&1; then
    chroot "$WORK_MNT" systemctl disable "$unit" >/dev/null 2>&1 || true
  fi
  find "$WORK_MNT/etc/systemd/system" -maxdepth 2 -name "$unit" -type l -delete 2>/dev/null || true
}

# ==============================================================================
# Step 1: Strip original Claude Cage / Lima host-coupling artifacts (both modes)
# ==============================================================================
echo "[cage-export-clean] Removing original Claude Cage / Lima host-coupling artifacts ..."

for svc in \
  lima-guestagent.service \
  lima-init.service \
  lima-init-local.service \
  claude-cage.service \
  claude-cage-proxy.service \
  claude-cage-net.service \
  claude-cage-firewall.service; do
  disable_systemd_unit "$svc"
  rm -f "$WORK_MNT/etc/systemd/system/$svc"
done

# Remove Lima-created host mount units & stale mountpoints
find "$WORK_MNT/etc/systemd/system" -maxdepth 2 -name "*lima*.mount" -delete 2>/dev/null || true
rm -rf "$WORK_MNT/mnt/lima-cidata" 2>/dev/null || true
rm -f "$WORK_MNT/etc/netplan/"*lima* 2>/dev/null || true
rm -f "$WORK_MNT/etc/nftables.d/"*lima* "$WORK_MNT/etc/nftables.d/"*claude-cage* 2>/dev/null || true

# ==============================================================================
# Step 2: Mode-specific scrubbing (clean vs migrate)
# ==============================================================================
scrub_user_home() {
  local home_dir="$1"
  [[ -d "$home_dir" ]] || return 0

  # Shell & REPL histories
  rm -f \
    "$home_dir/.bash_history" \
    "$home_dir/.zsh_history" \
    "$home_dir/.sh_history" \
    "$home_dir/.python_history" \
    "$home_dir/.node_repl_history" \
    "$home_dir/.lesshst" \
    "$home_dir/.viminfo" \
    "$home_dir/.wget-hsts"

  # Personal AI agent & developer credentials
  rm -rf \
    "$home_dir/.claude" \
    "$home_dir/.claude.json" \
    "$home_dir/.claude.json.backup" \
    "$home_dir/.codex" \
    "$home_dir/.config/codex" \
    "$home_dir/.config/anthropic" \
    "$home_dir/.config/gh" \
    "$home_dir/.config/gcloud" \
    "$home_dir/.aws" \
    "$home_dir/.kube" \
    "$home_dir/.azure" \
    "$home_dir/.netrc" \
    "$home_dir/.git-credentials" \
    "$home_dir/.npmrc" \
    "$home_dir/.pypirc" \
    "$home_dir/.docker/config.json"

  # SSH keys & authorized_keys
  if [[ -d "$home_dir/.ssh" ]]; then
    rm -f \
      "$home_dir/.ssh/id_"* \
      "$home_dir/.ssh/authorized_keys" \
      "$home_dir/.ssh/authorized_keys2" \
      "$home_dir/.ssh/known_hosts" \
      "$home_dir/.ssh/known_hosts.old"
  fi

  # Browser profiles, cookies & caches
  rm -rf \
    "$home_dir/.config/google-chrome" \
    "$home_dir/.config/chromium" \
    "$home_dir/.config/BraveSoftware" \
    "$home_dir/.config/microsoft-edge" \
    "$home_dir/.mozilla" \
    "$home_dir/.cache/google-chrome" \
    "$home_dir/.cache/chromium" \
    "$home_dir/.cache/mozilla" \
    "$home_dir/.cache/ms-playwright" \
    "$home_dir/.cache/pip" \
    "$home_dir/.cache/uv" \
    "$home_dir/.cache/yarn" \
    "$home_dir/.npm/_cacache"
}

if [[ "$MODE" == "clean" ]]; then
  echo "[cage-export-clean] Running FULL clean mode (preserving dev toolchains, scrubbing secrets & host identity) ..."

  # Reset machine-id and SSH host keys so every imported VM gets a unique identity
  truncate -s 0 "$WORK_MNT/etc/machine-id" 2>/dev/null || : > "$WORK_MNT/etc/machine-id"
  rm -f "$WORK_MNT/var/lib/dbus/machine-id"
  rm -f "$WORK_MNT/etc/ssh/ssh_host_"*

  # Clear logs while preserving directory layout
  if [[ -d "$WORK_MNT/var/log" ]]; then
    find "$WORK_MNT/var/log" -type f -name '*.gz' -delete 2>/dev/null || true
    find "$WORK_MNT/var/log" -type f -regex '.*\.[0-9]+$' -delete 2>/dev/null || true
    find "$WORK_MNT/var/log" -type f -exec truncate -s 0 {} + 2>/dev/null || true
  fi

  # Clear temporary caches & apt deb cache (preserve installed packages!)
  rm -rf "$WORK_MNT/tmp/"* "$WORK_MNT/tmp/".[!.]* "$WORK_MNT/tmp/"..?* 2>/dev/null || true
  rm -rf "$WORK_MNT/var/tmp/"* "$WORK_MNT/var/tmp/".[!.]* "$WORK_MNT/var/tmp/"..?* 2>/dev/null || true
  rm -rf "$WORK_MNT/var/cache/apt/archives/"*.deb "$WORK_MNT/var/cache/apt/archives/partial/"* 2>/dev/null || true

  # Scrub root & all user homes
  scrub_user_home "$WORK_MNT/root"
  if [[ -d "$WORK_MNT/home" ]]; then
    for user_home in "$WORK_MNT/home/"*; do
      [[ -d "$user_home" ]] || continue
      scrub_user_home "$user_home"
    done
  fi

  # Scrub original Cage / Lima proxy secrets and hardcoded proxy env vars
  rm -f "$WORK_MNT/etc/cage-net/fallback.yaml" "$WORK_MNT/etc/cage-net/config.yaml"
  rm -rf "$WORK_MNT/etc/claude-cage" "$WORK_MNT/etc/claude-cage.conf" "$WORK_MNT/etc/lima" 2>/dev/null || true
  rm -f "$WORK_MNT/etc/profile.d/"*proxy* "$WORK_MNT/etc/profile.d/"*claude-cage* 2>/dev/null || true
  rm -f "$WORK_MNT/etc/apt/apt.conf.d/"*proxy* 2>/dev/null || true
  if [[ -f "$WORK_MNT/etc/environment" ]]; then
    sed -i -E '/^(http_proxy|https_proxy|HTTP_PROXY|HTTPS_PROXY|all_proxy|ALL_PROXY|no_proxy|NO_PROXY)=/d' "$WORK_MNT/etc/environment" || true
  fi
else
  echo "[cage-export-clean] Running MIGRATE mode (preserving user workspace, toolchains, and credentials) ..."
  # Only clear temporary sockets/caches and reset stale machine-id lock safely
  rm -rf "$WORK_MNT/tmp/"* "$WORK_MNT/var/tmp/"* 2>/dev/null || true
fi

# Always clear old cloud-init instance locks so the exported image initializes cleanly on new hypervisors
rm -rf \
  "$WORK_MNT/var/lib/cloud/instances" \
  "$WORK_MNT/var/lib/cloud/instance" \
  "$WORK_MNT/var/lib/cloud/sem" \
  "$WORK_MNT/var/lib/cloud/data" \
  "$WORK_MNT/var/lib/cloud/seed/nocloud/cage-config.yaml" 2>/dev/null || true

# ==============================================================================
# Step 3: Network & Cage OS configuration (cage-os vs plain)
# ==============================================================================
write_universal_dhcp() {
  local disable_v6="$1"
  local np_dir="$WORK_MNT/etc/netplan"
  local nw_dir="$WORK_MNT/etc/systemd/network"

  mkdir -p "$np_dir" "$nw_dir"
  # Remove conflicting cloud-init / Lima static netplan configs
  rm -f "$np_dir/50-cloud-init.yaml" "$np_dir/50-cage-dhcp.yaml" "$np_dir/50-cage-plain-dhcp.yaml"
  rm -f "$nw_dir/50-cage-dhcp.network" "$nw_dir/50-cage-plain-dhcp.network"

  if [[ "$disable_v6" == "1" ]]; then
    cat <<'NPEOF' > "$np_dir/50-cage-dhcp.yaml"
network:
  version: 2
  ethernets:
    all-eth:
      match:
        name: "e*"
      dhcp4: true
      dhcp6: false
      accept-ra: false
    all-macvlan:
      match:
        name: "mv-*"
      dhcp4: true
      dhcp6: false
      accept-ra: false
NPEOF
    chmod 0600 "$np_dir/50-cage-dhcp.yaml"

    cat <<'NWEOF' > "$nw_dir/50-cage-dhcp.network"
[Match]
Name=e* mv-*

[Network]
DHCP=ipv4
IPv6AcceptRA=no
LinkLocalAddressing=no
NWEOF
    chmod 0644 "$nw_dir/50-cage-dhcp.network"
  else
    cat <<'NPEOF' > "$np_dir/50-cage-plain-dhcp.yaml"
network:
  version: 2
  ethernets:
    all-eth:
      match:
        name: "e*"
      dhcp4: true
    all-macvlan:
      match:
        name: "mv-*"
      dhcp4: true
NPEOF
    chmod 0600 "$np_dir/50-cage-plain-dhcp.yaml"

    cat <<'NWEOF' > "$nw_dir/50-cage-plain-dhcp.network"
[Match]
Name=e* mv-*

[Network]
DHCP=yes
NWEOF
    chmod 0644 "$nw_dir/50-cage-plain-dhcp.network"
  fi
}

ensure_cage_proxy_user() {
  if grep -q '^cage-proxy:' "$WORK_MNT/etc/passwd" 2>/dev/null; then
    return 0
  fi
  if [[ "$CAN_CHROOT_EXEC" -eq 1 ]]; then
    chroot "$WORK_MNT" useradd --system --no-create-home --shell /usr/sbin/nologin cage-proxy 2>/dev/null && return 0 || true
  fi
  # Offline fallback when host cannot execute foreign-arch chroot binaries
  local uid=995
  while awk -F: '{print $3}' "$WORK_MNT/etc/passwd" | grep -qx "$uid"; do
    uid=$((uid - 1))
  done
  echo "cage-proxy:x:${uid}:" >> "$WORK_MNT/etc/group"
  echo "cage-proxy:x:${uid}:${uid}:Cage Proxy System User:/nonexistent:/usr/sbin/nologin" >> "$WORK_MNT/etc/passwd"
  if [[ -f "$WORK_MNT/etc/shadow" ]]; then
    echo "cage-proxy:!:19700::::::" >> "$WORK_MNT/etc/shadow"
  fi
}

if [[ "$NETWORK" == "cage-os" ]]; then
  echo "[cage-export-clean] Configuring Cage OS networking, Fail-Closed boot lock, and CIDATA seed support ..."

  mkdir -p \
    "$WORK_MNT/usr/local/bin" \
    "$WORK_MNT/usr/local/lib/cage" \
    "$WORK_MNT/etc/cage-net" \
    "$WORK_MNT/etc/systemd/system" \
    "$WORK_MNT/etc/cloud/cloud.cfg.d" \
    "$WORK_MNT/etc/sysctl.d" \
    "$WORK_MNT/etc/systemd/resolved.conf.d"

  ensure_cage_proxy_user

  if [[ -n "$CAGE_ASSETS_DIR" && -d "$CAGE_ASSETS_DIR" ]]; then
    echo "[cage-export-clean] Injecting staged Cage OS assets from $CAGE_ASSETS_DIR ..."
    for bin_name in cage-netd cage-net mihomo; do
      if [[ -f "$CAGE_ASSETS_DIR/$bin_name" ]]; then
        cp -f "$CAGE_ASSETS_DIR/$bin_name" "$WORK_MNT/usr/local/bin/$bin_name"
        chmod 0755 "$WORK_MNT/usr/local/bin/$bin_name"
      fi
    done
    if [[ -f "$CAGE_ASSETS_DIR/apply-seed.sh" ]]; then
      cp -f "$CAGE_ASSETS_DIR/apply-seed.sh" "$WORK_MNT/usr/local/lib/cage/apply-seed.sh"
      chmod 0755 "$WORK_MNT/usr/local/lib/cage/apply-seed.sh"
    fi
    if [[ -f "$CAGE_ASSETS_DIR/cage-mount-host.sh" ]]; then
      cp -f "$CAGE_ASSETS_DIR/cage-mount-host.sh" "$WORK_MNT/usr/local/bin/cage-mount-host"
      chmod 0755 "$WORK_MNT/usr/local/bin/cage-mount-host"
    fi
    if [[ -f "$CAGE_ASSETS_DIR/boot-lock.nft" ]]; then
      cp -f "$CAGE_ASSETS_DIR/boot-lock.nft" "$WORK_MNT/etc/cage-net/boot-lock.nft"
      chmod 0644 "$WORK_MNT/etc/cage-net/boot-lock.nft"
    fi
    for unit_name in cage-boot-lock.service cage-seed.service cage-netd.service; do
      if [[ -f "$CAGE_ASSETS_DIR/$unit_name" ]]; then
        cp -f "$CAGE_ASSETS_DIR/$unit_name" "$WORK_MNT/etc/systemd/system/$unit_name"
        chmod 0644 "$WORK_MNT/etc/systemd/system/$unit_name"
      fi
    done
  fi

  # Enable Cage OS units if present in the rootfs
  [[ -f "$WORK_MNT/etc/systemd/system/cage-boot-lock.service" ]] && enable_systemd_unit cage-boot-lock.service sysinit.target
  [[ -f "$WORK_MNT/etc/systemd/system/cage-seed.service" ]] && enable_systemd_unit cage-seed.service multi-user.target
  [[ -f "$WORK_MNT/etc/systemd/system/cage-netd.service" ]] && enable_systemd_unit cage-netd.service multi-user.target

  # Configure cloud-init NoCloud CIDATA seed support
  rm -f "$WORK_MNT/etc/cloud/cloud-init.disabled"
  cat <<'CCEOF' > "$WORK_MNT/etc/cloud/cloud.cfg.d/90_cage_nocloud.cfg"
datasource_list: [ NoCloud, None ]
datasource:
  NoCloud:
    fs_label: CIDATA
network:
  config: disabled
CCEOF

  # Universal DHCP (IPv4 only, matching e* and mv-*)
  write_universal_dhcp 1

  # Disable IPv6 at sysctl layer (defense in depth alongside nftables)
  cat <<'SYSEOF' > "$WORK_MNT/etc/sysctl.d/99-cage-disable-ipv6.conf"
net.ipv6.conf.all.disable_ipv6 = 1
net.ipv6.conf.default.disable_ipv6 = 1
net.ipv6.conf.lo.disable_ipv6 = 1
SYSEOF

  # Disable systemd-resolved stub listener so cage-netd owns 127.0.0.1:53 cleanly
  cat <<'RSEOF' > "$WORK_MNT/etc/systemd/resolved.conf.d/99-cage-nostub.conf"
[Resolve]
DNSStubListener=no
RSEOF
else
  echo "[cage-export-clean] Configuring PLAIN networking (clean DHCP + standard DNS, no Cage firewall lock) ..."

  for svc in cage-boot-lock.service cage-seed.service cage-netd.service; do
    disable_systemd_unit "$svc"
  done
  rm -f \
    "$WORK_MNT/etc/cage-net/boot-lock.nft" \
    "$WORK_MNT/etc/sysctl.d/99-cage-disable-ipv6.conf" \
    "$WORK_MNT/etc/systemd/resolved.conf.d/99-cage-nostub.conf"

  write_universal_dhcp 0

  # Restore standard DNS management
  if [[ -f "$WORK_MNT/lib/systemd/system/systemd-resolved.service" || -f "$WORK_MNT/usr/lib/systemd/system/systemd-resolved.service" ]]; then
    ln -sf /run/systemd/resolve/stub-resolv.conf "$WORK_MNT/etc/resolv.conf"
  else
    rm -f "$WORK_MNT/etc/resolv.conf"
    cat <<'DNSEOF' > "$WORK_MNT/etc/resolv.conf"
nameserver 1.1.1.1
nameserver 8.8.8.8
DNSEOF
  fi
fi

# ==============================================================================
# Step 4: Cross-hypervisor bootability hardening
# ==============================================================================
echo "[cage-export-clean] Hardening /etc/fstab, udev rules, SSH, and UEFI boot fallback ..."

# 4a. Harden /etc/fstab: remove stale host-mount entries and rewrite /dev/vd*|sd*|nvme* to UUID=
if [[ -f "$WORK_MNT/etc/fstab" ]]; then
  ROOT_UUID="$(blkid -s UUID -o value "$ROOT_PART" 2>/dev/null || true)"
  BOOT_UUID=""
  EFI_UUID=""
  [[ -n "$BOOT_PART" ]] && BOOT_UUID="$(blkid -s UUID -o value "$BOOT_PART" 2>/dev/null || true)"
  [[ -n "$EFI_PART" ]] && EFI_UUID="$(blkid -s UUID -o value "$EFI_PART" 2>/dev/null || true)"

  TMP_FSTAB="$(mktemp)"
  while IFS= read -r line || [[ -n "$line" ]]; do
    # Strip stale host virtiofs / 9p / lima mounts that hang non-Lima hypervisors
    if echo "$line" | grep -Eq '^[[:space:]]*[^#].*[[:space:]](9p|virtiofs)[[:space:]]'; then
      echo "# [cage-export removed host mount] $line" >> "$TMP_FSTAB"
      continue
    fi
    if echo "$line" | grep -Eq '^[[:space:]]*[^#].*(/mnt/lima|lima-cidata|host0)'; then
      echo "# [cage-export removed lima mount] $line" >> "$TMP_FSTAB"
      continue
    fi

    # Rewrite hardcoded /dev/vd*, /dev/sd*, /dev/nvme*, /dev/xvd* to UUID= for /, /boot, /boot/efi
    if echo "$line" | grep -Eq '^[[:space:]]*/dev/(vd|sd|nvme|xvd)'; then
      dev_col="$(echo "$line" | awk '{print $1}')"
      mnt_col="$(echo "$line" | awk '{print $2}')"
      rest_cols="$(echo "$line" | awk '{$1=""; $2=""; sub(/^[[:space:]]+/, ""); print}')"
      case "$mnt_col" in
        /)
          if [[ -n "$ROOT_UUID" ]]; then
            echo "UUID=${ROOT_UUID} / ${rest_cols}" >> "$TMP_FSTAB"
            continue
          fi
          ;;
        /boot)
          if [[ -n "$BOOT_UUID" ]]; then
            echo "UUID=${BOOT_UUID} /boot ${rest_cols}" >> "$TMP_FSTAB"
            continue
          fi
          ;;
        /boot/efi)
          if [[ -n "$EFI_UUID" ]]; then
            echo "UUID=${EFI_UUID} /boot/efi ${rest_cols}" >> "$TMP_FSTAB"
            continue
          fi
          ;;
      esac
    fi
    echo "$line" >> "$TMP_FSTAB"
  done < "$WORK_MNT/etc/fstab"
  mv "$TMP_FSTAB" "$WORK_MNT/etc/fstab"
  chmod 0644 "$WORK_MNT/etc/fstab"
fi

# 4b. Remove hardcoded NIC MAC/name udev rules
rm -f \
  "$WORK_MNT/etc/udev/rules.d/70-persistent-net.rules" \
  "$WORK_MNT/etc/udev/rules.d/75-persistent-net-generator.rules" \
  "$WORK_MNT/etc/udev/rules.d/"*-net-name*.rules 2>/dev/null || true

# 4c. Ensure UEFI fallback bootloader exists (critical for Hyper-V Gen 2, VirtualBox EFI, VMware EFI)
if [[ -n "$EFI_PART" && -d "$WORK_MNT/boot/efi/EFI" ]]; then
  if [[ "$TARGET_ARCH" == "arm64" ]]; then
    FALLBACK_EFI="$WORK_MNT/boot/efi/EFI/BOOT/BOOTAA64.EFI"
    CANDIDATES=(
      "$WORK_MNT/boot/efi/EFI/ubuntu/shimaa64.efi"
      "$WORK_MNT/boot/efi/EFI/ubuntu/grubaa64.efi"
      "$WORK_MNT/boot/efi/EFI/debian/shimaa64.efi"
      "$WORK_MNT/boot/efi/EFI/debian/grubaa64.efi"
    )
  else
    FALLBACK_EFI="$WORK_MNT/boot/efi/EFI/BOOT/BOOTX64.EFI"
    CANDIDATES=(
      "$WORK_MNT/boot/efi/EFI/ubuntu/shimx64.efi"
      "$WORK_MNT/boot/efi/EFI/ubuntu/grubx64.efi"
      "$WORK_MNT/boot/efi/EFI/debian/shimx64.efi"
      "$WORK_MNT/boot/efi/EFI/debian/grubx64.efi"
    )
  fi
  if [[ ! -f "$FALLBACK_EFI" ]]; then
    mkdir -p "$WORK_MNT/boot/efi/EFI/BOOT"
    for cand in "${CANDIDATES[@]}"; do
      if [[ -f "$cand" ]]; then
        cp -f "$cand" "$FALLBACK_EFI"
        echo "[cage-export-clean] Installed UEFI fallback bootloader: $FALLBACK_EFI (from $(basename "$cand"))"
        break
      fi
    done
  fi
fi

# 4d. Ensure SSH server stays enabled
if [[ -f "$WORK_MNT/lib/systemd/system/ssh.service" || -f "$WORK_MNT/usr/lib/systemd/system/ssh.service" ]]; then
  enable_systemd_unit ssh.service multi-user.target
elif [[ -f "$WORK_MNT/lib/systemd/system/sshd.service" || -f "$WORK_MNT/usr/lib/systemd/system/sshd.service" ]]; then
  enable_systemd_unit sshd.service multi-user.target
fi

# 4e. Ensure systemd-networkd is enabled on Debian images without netplan
if [[ ! -x "$WORK_MNT/usr/sbin/netplan" && ! -x "$WORK_MNT/sbin/netplan" ]]; then
  if [[ -f "$WORK_MNT/lib/systemd/system/systemd-networkd.service" || -f "$WORK_MNT/usr/lib/systemd/system/systemd-networkd.service" ]]; then
    enable_systemd_unit systemd-networkd.service multi-user.target
  fi
fi

# ==============================================================================
# Step 5: Sync & compact free space via fstrim before final conversion
# ==============================================================================
echo "[cage-export-clean] Syncing filesystems and running fstrim compaction ..."
sync
if command -v fstrim >/dev/null 2>&1; then
  fstrim -v "$WORK_MNT" || true
  if [[ -n "$BOOT_PART" ]]; then
    fstrim -v "$WORK_MNT/boot" || true
  fi
fi
sync

echo "[cage-export-clean] Offline guest sysprep & hardening complete."
