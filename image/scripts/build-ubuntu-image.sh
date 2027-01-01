#!/usr/bin/env bash
set -euo pipefail

# Build a clean, secret-free Ubuntu Server 24.04 LTS Cage base image on GitHub Actions ubuntu-latest
# without requiring nested virtualization (uses losetup -fP + chroot + qemu-img).

OS_NAME="${OS_NAME:-ubuntu-24.04-server}"
ARCH="${ARCH:-amd64}"
FORMAT="${FORMAT:-vhdx}"
ALSO_BUILD_QCOW2="${ALSO_BUILD_QCOW2:-false}"
TOOLS_CSV="${TOOLS_CSV:-claude-code,codex,antigravity,git,gh,node,python-uv,tmux,ripgrep}"
DISK_SIZE_GB="${DISK_SIZE_GB:-16}"
OUT_DIR="${OUT_DIR:-$(pwd)/dist-image}"
WORK_DIR="${WORK_DIR:-$(pwd)/work-image}"

mkdir -p "$OUT_DIR" "$WORK_DIR/bin" "$WORK_DIR/mnt"

REPO_ROOT="$(pwd)"

echo "=== [1/7] Cross-compiling cage-netd & cage-net for linux/${ARCH} ==="
CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" go build -ldflags="-s -w" -o "$WORK_DIR/bin/cage-netd" ./cmd/cage-netd
CGO_ENABLED=0 GOOS=linux GOARCH="${ARCH}" go build -ldflags="-s -w" -o "$WORK_DIR/bin/cage-net" ./cmd/cage-net

echo "=== [2/7] Downloading official MetaCubeX/mihomo binary for linux/${ARCH} ==="
MIHOMO_ARCH="amd64"
if [[ "$ARCH" == "arm64" ]]; then
  MIHOMO_ARCH="arm64"
fi

AUTH_HEADER=()
if [[ -n "${GITHUB_TOKEN:-}" ]]; then
  AUTH_HEADER=(-H "Authorization: Bearer ${GITHUB_TOKEN}")
fi

MIHOMO_URL="$(curl -fsSL "${AUTH_HEADER[@]}" https://api.github.com/repos/MetaCubeX/mihomo/releases/latest \
  | jq -r --arg arch "$MIHOMO_ARCH" '
      .assets[]
      | select(.name | test("^mihomo-linux-" + $arch + "(-compatible)?-v[0-9].*\\.gz$"))
      | .browser_download_url' \
  | head -n 1)"

if [[ -z "$MIHOMO_URL" || "$MIHOMO_URL" == "null" ]]; then
  # Fallback to standard non-compatible amd64/arm64 asset pattern
  MIHOMO_URL="$(curl -fsSL "${AUTH_HEADER[@]}" https://api.github.com/repos/MetaCubeX/mihomo/releases/latest \
    | jq -r --arg arch "$MIHOMO_ARCH" '
        .assets[]
        | select(.name | test("^mihomo-linux-" + $arch + "-v[0-9].*\\.gz$"))
        | .browser_download_url' \
    | head -n 1)"
fi

if [[ -z "$MIHOMO_URL" || "$MIHOMO_URL" == "null" ]]; then
  echo "ERROR: Failed to locate MetaCubeX/mihomo release asset for ${MIHOMO_ARCH}" >&2
  exit 1
fi

echo "Downloading Mihomo from: $MIHOMO_URL"
curl -fsSL "$MIHOMO_URL" -o "$WORK_DIR/mihomo.gz"
gzip -dc "$WORK_DIR/mihomo.gz" > "$WORK_DIR/bin/mihomo"
chmod 0755 "$WORK_DIR/bin/mihomo"

echo "=== [3/7] Downloading Ubuntu 24.04 LTS Cloud Image (${ARCH}) ==="
CLOUD_IMG_NAME="noble-server-cloudimg-${ARCH}.img"
CLOUD_IMG_URL="https://cloud-images.ubuntu.com/noble/current/${CLOUD_IMG_NAME}"
curl -fsSL "$CLOUD_IMG_URL" -o "$WORK_DIR/${CLOUD_IMG_NAME}"

echo "=== [4/7] Converting to raw disk (${DISK_SIZE_GB}G, 1 MiB aligned) and expanding rootfs ==="
RAW_DISK="$WORK_DIR/disk.raw"
qemu-img convert -f qcow2 -O raw "$WORK_DIR/${CLOUD_IMG_NAME}" "$RAW_DISK"
qemu-img resize -f raw "$RAW_DISK" "${DISK_SIZE_GB}G"

LOOP_DEV=""
MNT="$WORK_DIR/mnt"
ORIG_RESOLV=""

cleanup() {
  set +e
  if [[ -n "$ORIG_RESOLV" && -f "$WORK_DIR/resolv.bak" ]]; then
    cp -a "$WORK_DIR/resolv.bak" "$MNT/etc/resolv.conf" 2>/dev/null || true
  fi
  rm -f "$MNT/usr/bin/qemu-aarch64-static" 2>/dev/null || true
  for sub in dev/pts dev proc sys run boot/efi boot; do
    if mountpoint -q "$MNT/$sub"; then
      umount -lf "$MNT/$sub" 2>/dev/null || true
    fi
  done
  if mountpoint -q "$MNT"; then
    umount -lf "$MNT" 2>/dev/null || true
  fi
  if [[ -n "$LOOP_DEV" ]]; then
    losetup -d "$LOOP_DEV" 2>/dev/null || true
  fi
}
trap cleanup EXIT

# Fix GPT backup header after resize
sgdisk -e "$RAW_DISK" || true

LOOP_DEV="$(losetup -fP --show "$RAW_DISK")"
echo "Attached loop device: $LOOP_DEV"
partprobe "$LOOP_DEV" || true
sleep 2
lsblk -f "$LOOP_DEV"

# Dynamically detect rootfs, /boot, and /boot/efi partitions by label
ROOT_PART="$(blkid -t LABEL=cloudimg-rootfs -o device "${LOOP_DEV}"p* | head -n 1 || true)"
if [[ -z "$ROOT_PART" ]]; then
  ROOT_PART="${LOOP_DEV}p1"
fi
BOOT_PART="$(blkid -t LABEL=BOOT -o device "${LOOP_DEV}"p* | head -n 1 || true)"
EFI_PART="$(blkid -t LABEL=UEFI -o device "${LOOP_DEV}"p* | head -n 1 || true)"

echo "Detected partitions: ROOT=${ROOT_PART} BOOT=${BOOT_PART:-none} EFI=${EFI_PART:-none}"

ROOT_PART_NUM="${ROOT_PART#${LOOP_DEV}p}"
growpart "$LOOP_DEV" "$ROOT_PART_NUM" || true
e2fsck -fy "$ROOT_PART" || true
resize2fs "$ROOT_PART"

echo "=== [5/7] Mounting rootfs and injecting Cage binaries + systemd units ==="
mount "$ROOT_PART" "$MNT"
if [[ -n "$BOOT_PART" ]]; then
  mkdir -p "$MNT/boot"
  mount "$BOOT_PART" "$MNT/boot"
fi
if [[ -n "$EFI_PART" ]]; then
  mkdir -p "$MNT/boot/efi"
  mount "$EFI_PART" "$MNT/boot/efi"
fi

# Inject binaries and scripts
mkdir -p "$MNT/usr/local/bin" "$MNT/usr/local/lib/cage" "$MNT/etc/cage-net" "$MNT/etc/systemd/system"
cp "$WORK_DIR/bin/cage-netd" "$MNT/usr/local/bin/cage-netd"
cp "$WORK_DIR/bin/cage-net" "$MNT/usr/local/bin/cage-net"
cp "$WORK_DIR/bin/mihomo" "$MNT/usr/local/bin/mihomo"
cp "$REPO_ROOT/image/scripts/apply-seed.sh" "$MNT/usr/local/lib/cage/apply-seed.sh"
cp "$REPO_ROOT/image/scripts/cage-mount-host.sh" "$MNT/usr/local/bin/cage-mount-host"
cp "$REPO_ROOT/image/systemd/boot-lock.nft" "$MNT/etc/cage-net/boot-lock.nft"
cp "$REPO_ROOT/image/systemd/cage-boot-lock.service" "$MNT/etc/systemd/system/cage-boot-lock.service"
cp "$REPO_ROOT/image/systemd/cage-seed.service" "$MNT/etc/systemd/system/cage-seed.service"
cp "$REPO_ROOT/image/systemd/cage-netd.service" "$MNT/etc/systemd/system/cage-netd.service"
cp "$REPO_ROOT/image/scripts/customize-root.sh" "$MNT/tmp/customize-root.sh"
chmod 0755 "$MNT/tmp/customize-root.sh"

# Prepare chroot mounts & DNS
mount --bind /dev "$MNT/dev"
mount --bind /dev/pts "$MNT/dev/pts"
mount -t proc proc "$MNT/proc"
mount -t sysfs sysfs "$MNT/sys"
mount -t tmpfs tmpfs "$MNT/run"

if [[ -L "$MNT/etc/resolv.conf" || -f "$MNT/etc/resolv.conf" ]]; then
  cp -a "$MNT/etc/resolv.conf" "$WORK_DIR/resolv.bak"
  ORIG_RESOLV="1"
  rm -f "$MNT/etc/resolv.conf"
fi
cp /etc/resolv.conf "$MNT/etc/resolv.conf"

if [[ "$ARCH" == "arm64" && "$(uname -m)" != "aarch64" && -f /usr/bin/qemu-aarch64-static ]]; then
  cp /usr/bin/qemu-aarch64-static "$MNT/usr/bin/qemu-aarch64-static"
fi

echo "=== [6/7] Running chroot customization ==="
chroot "$MNT" /usr/bin/env \
  TOOLS_CSV="$TOOLS_CSV" \
  TARGET_ARCH="$ARCH" \
  TARGET_FORMAT="$FORMAT" \
  /tmp/customize-root.sh

rm -f "$MNT/tmp/customize-root.sh"
if [[ -n "$ORIG_RESOLV" && -f "$WORK_DIR/resolv.bak" ]]; then
  rm -f "$MNT/etc/resolv.conf"
  cp -a "$WORK_DIR/resolv.bak" "$MNT/etc/resolv.conf"
  ORIG_RESOLV=""
fi

sync
fstrim -v "$MNT" || true

# Cleanly detach before qemu-img convert
cleanup
trap - EXIT

echo "=== [7/7] Converting disk image to format=${FORMAT} ==="
BASE_NAME="cage-${OS_NAME}-${ARCH}"
ASSET_FILE=""

case "$FORMAT" in
  vhdx)
    VHDX_PATH="$OUT_DIR/${BASE_NAME}.vhdx"
    qemu-img convert -p -f raw -O vhdx -o subformat=dynamic "$RAW_DISK" "$VHDX_PATH"
    (cd "$OUT_DIR" && zip -q -1 "${BASE_NAME}.vhdx.zip" "${BASE_NAME}.vhdx")
    rm -f "$VHDX_PATH"
    ASSET_FILE="${BASE_NAME}.vhdx.zip"
    ;;
  vmdk)
    VMDK_PATH="$OUT_DIR/${BASE_NAME}.vmdk"
    qemu-img convert -p -f raw -O vmdk -o subformat=streamOptimized "$RAW_DISK" "$VMDK_PATH"
    ASSET_FILE="${BASE_NAME}.vmdk"
    ;;
  qcow2)
    QCOW2_PATH="$OUT_DIR/${BASE_NAME}.qcow2"
    qemu-img convert -p -f raw -O qcow2 -c "$RAW_DISK" "$QCOW2_PATH"
    ASSET_FILE="${BASE_NAME}.qcow2"
    ;;
  *)
    echo "ERROR: Unsupported format '$FORMAT' (expected vhdx, vmdk, or qcow2)" >&2
    exit 1
    ;;
esac

(
  cd "$OUT_DIR"
  sha256sum "$ASSET_FILE" > SHA256SUMS.txt
)

TOOLS_HASH="$(printf '%s' "$TOOLS_CSV" | tr ',' '\n' | sort -u | tr '\n' ',' | sha256sum | awk '{print $1}')"
ASSET_SHA256="$(awk '{print $1}' "$OUT_DIR/SHA256SUMS.txt")"
ASSET_SIZE="$(stat -c%s "$OUT_DIR/$ASSET_FILE")"

cat <<JSONEOF > "$OUT_DIR/release-manifest.json"
{
  "os": "${OS_NAME}",
  "arch": "${ARCH}",
  "format": "${FORMAT}",
  "tools": "${TOOLS_CSV}",
  "tools_hash": "${TOOLS_HASH}",
  "asset_name": "${ASSET_FILE}",
  "asset_size_bytes": ${ASSET_SIZE},
  "sha256": "${ASSET_SHA256}",
  "built_at": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "hyperv_generation": 2,
  "secure_boot": "disabled",
  "kvm_smbios_ready": true
}
JSONEOF

if [[ "${ALSO_BUILD_QCOW2}" == "true" && "${FORMAT}" != "qcow2" ]]; then
  echo "=== [7b/7] Also converting disk image to companion qcow2 for Linux KVM/QEMU ==="
  QCOW2_OUT_DIR="${OUT_DIR}-qcow2"
  mkdir -p "$QCOW2_OUT_DIR"
  QCOW2_ASSET="${BASE_NAME}.qcow2"
  qemu-img convert -p -f raw -O qcow2 -c "$RAW_DISK" "$QCOW2_OUT_DIR/${QCOW2_ASSET}"
  (
    cd "$QCOW2_OUT_DIR"
    sha256sum "$QCOW2_ASSET" > SHA256SUMS.txt
  )
  QCOW2_SHA256="$(awk '{print $1}' "$QCOW2_OUT_DIR/SHA256SUMS.txt")"
  QCOW2_SIZE="$(stat -c%s "$QCOW2_OUT_DIR/$QCOW2_ASSET")"
  cat <<JSONEOF > "$QCOW2_OUT_DIR/release-manifest.json"
{
  "os": "${OS_NAME}",
  "arch": "${ARCH}",
  "format": "qcow2",
  "tools": "${TOOLS_CSV}",
  "tools_hash": "${TOOLS_HASH}",
  "asset_name": "${QCOW2_ASSET}",
  "asset_size_bytes": ${QCOW2_SIZE},
  "sha256": "${QCOW2_SHA256}",
  "built_at": "$(date -u +%Y-%m-%dT%H:%M:%SZ)",
  "hyperv_generation": 2,
  "secure_boot": "disabled",
  "kvm_smbios_ready": true
}
JSONEOF
fi

echo "=== Build finished successfully ==="
ls -lh "$OUT_DIR"
cat "$OUT_DIR/release-manifest.json"
