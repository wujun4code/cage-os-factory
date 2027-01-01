#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory — Linux KVM/QEMU Full Hardware Fingerprint Spoofing Launcher
# Boots Ubuntu 24.04 Cage .qcow2 with:
#   - Full SMBIOS Type 1 / Type 2 / Type 3 consumer motherboard identity + UUID (zero QEMU/KVM strings)
#   - Realistic consumer NIC vendor OUI MAC address
#   - Direct LAN bridge or macvtap networking (default) so ClashForge router can 1:1 adopt the VM
#   - Custom audio & display device profile
#   - Persistent host project folder sharing (virtiofs or virtio-9p), permanently preserved across resets

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK_DIR="${CAGE_WORK_DIR:-$PWD}"

VM_NAME="${VM_NAME:-agent-ubuntu-01}"
BASE_IMAGE="${BASE_IMAGE:-}"
VM_DISK="${VM_DISK:-}"
SEED_ISO="${SEED_ISO:-}"
HOST_PROJECT_DIR="${HOST_PROJECT_DIR:-${WORK_DIR}/host-project}"
PROFILE_FILE="${PROFILE_FILE:-}"
CPU_COUNT="${CPU_COUNT:-4}"
MEMORY_GB="${MEMORY_GB:-4}"
NETWORK_MODE="${NETWORK_MODE:-auto}"       # auto | bridge | macvtap | user
BRIDGE_NAME="${BRIDGE_NAME:-}"             # e.g. br0 / virbr0
PARENT_IFACE="${PARENT_IFACE:-}"           # for macvtap mode, e.g. enp3s0
VIRTIOFS_SOCKET="${VIRTIOFS_SOCKET:-}"     # optional virtiofsd socket path
HEADLESS="${HEADLESS:-0}"
DAEMONIZE="${DAEMONIZE:-0}"
SSH_FWD_PORT="${SSH_FWD_PORT:-2222}"       # only used in user-mode NAT fallback
ALLOW_NO_KVM="${ALLOW_NO_KVM:-0}"

usage() {
  cat <<'EOF'
Usage: Start-CageVM-KVM.sh [options]

Options:
  --vm-name <name>           VM instance name (default: agent-ubuntu-01)
  --base-image <path>        Base .qcow2 image (auto-detected in current dir if omitted)
  --disk <path>              Working VM .qcow2 disk (default: ./<vm-name>.qcow2)
  --seed-iso <path>          CIDATA cage-seed.iso path (default: ./cage-seed.iso)
  --host-project <dir>       Persistent host project directory (default: ./host-project)
  --profile <json>           Hardware fingerprint profile JSON (default: ./<vm-name>.fingerprint.json)
  --cpu <n>                  vCPU count (default: 4)
  --memory <gb>              RAM in GB (default: 4)
  --network-mode <mode>      auto | bridge | macvtap | user (default: auto -> prefers LAN bridge/macvtap)
  --bridge <br0>             Linux bridge name for bridged LAN networking
  --parent-iface <eth0>      Host NIC for macvtap direct LAN networking
  --virtiofs-socket <path>   Optional virtiofsd Unix socket for virtiofs sharing (default uses virtio-9p)
  --ssh-port <port>          Host port forwarded to guest :22 in user-mode fallback (default: 2222)
  --headless                 Run without graphical display window (-display none)
  --daemon                   Start QEMU in background with PID & QMP control socket
  --allow-no-kvm             Allow TCG software fallback when /dev/kvm is unavailable
  -h, --help                 Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --vm-name) VM_NAME="$2"; shift 2 ;;
    --base-image) BASE_IMAGE="$2"; shift 2 ;;
    --disk) VM_DISK="$2"; shift 2 ;;
    --seed-iso) SEED_ISO="$2"; shift 2 ;;
    --host-project) HOST_PROJECT_DIR="$2"; shift 2 ;;
    --profile) PROFILE_FILE="$2"; shift 2 ;;
    --cpu) CPU_COUNT="$2"; shift 2 ;;
    --memory) MEMORY_GB="$2"; shift 2 ;;
    --network-mode) NETWORK_MODE="$2"; shift 2 ;;
    --bridge) BRIDGE_NAME="$2"; shift 2 ;;
    --parent-iface) PARENT_IFACE="$2"; shift 2 ;;
    --virtiofs-socket) VIRTIOFS_SOCKET="$2"; shift 2 ;;
    --ssh-port) SSH_FWD_PORT="$2"; shift 2 ;;
    --headless) HEADLESS=1; shift ;;
    --daemon) DAEMONIZE=1; shift ;;
    --allow-no-kvm) ALLOW_NO_KVM=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "[ERROR] Unknown argument: $1" >&2; usage; exit 2 ;;
  esac
done

VM_DISK="${VM_DISK:-${WORK_DIR}/${VM_NAME}.qcow2}"
PROFILE_FILE="${PROFILE_FILE:-${WORK_DIR}/${VM_NAME}.fingerprint.json}"
QMP_SOCK="${WORK_DIR}/${VM_NAME}.qmp"
PID_FILE="${WORK_DIR}/${VM_NAME}.pid"

if [[ -z "$SEED_ISO" ]]; then
  if [[ -f "${WORK_DIR}/cage-seed.iso" ]]; then
    SEED_ISO="${WORK_DIR}/cage-seed.iso"
  else
    SEED_ISO="$(find "$WORK_DIR" -maxdepth 1 -type f -name '*seed*.iso' | head -n 1 || true)"
  fi
fi

if [[ -z "$BASE_IMAGE" ]]; then
  BASE_IMAGE="$(find "$WORK_DIR" -maxdepth 1 -type f -name 'cage-*.qcow2' ! -name "${VM_NAME}.qcow2" | sort -r | head -n 1 || true)"
fi

if ! command -v qemu-system-x86_64 >/dev/null 2>&1; then
  echo "[ERROR] qemu-system-x86_64 not found. Install QEMU/KVM first:" >&2
  echo "  sudo apt-get update && sudo apt-get install -y qemu-system-x86 qemu-utils ovmf python3" >&2
  exit 1
fi

if ! command -v python3 >/dev/null 2>&1; then
  echo "[ERROR] python3 is required to parse/generate hardware fingerprint JSON." >&2
  exit 1
fi

if [[ -z "$SEED_ISO" || ! -f "$SEED_ISO" ]]; then
  echo "[ERROR] cage-seed.iso not found in $WORK_DIR. Generate it in Cage OS Factory Web UI first." >&2
  exit 1
fi

if [[ ! -f "$VM_DISK" ]]; then
  if [[ -z "$BASE_IMAGE" || ! -f "$BASE_IMAGE" ]]; then
    echo "[ERROR] Neither working disk ($VM_DISK) nor base .qcow2 image found in $WORK_DIR." >&2
    exit 1
  fi
  echo "[1/5] Creating copy-on-write VM disk $VM_DISK backed by $BASE_IMAGE ..."
  qemu-img create -f qcow2 -F qcow2 -b "$BASE_IMAGE" "$VM_DISK" >/dev/null
else
  echo "[1/5] Reusing existing VM disk: $VM_DISK"
fi

# Always ensure persistent host project folder exists (NEVER deleted across resets)
mkdir -p "$HOST_PROJECT_DIR"

generate_default_profile() {
  local target_file="$1"
  if command -v cage-net >/dev/null 2>&1; then
    cage-net fingerprint --json > "$target_file"
    return
  fi
  python3 - "$target_file" "$VM_NAME" <<'PYEOF'
import json, secrets, sys, uuid

out_path, default_host = sys.argv[1], sys.argv[2]
boards = [
    ("b850ilt", "ASUSTeK COMPUTER INC.", "ROG STRIX B850-I GAMING WIFI", "Rev 1.xx", "90MB1JS0-M0EAY0", "ROG STRIX", "ASUSTeK COMPUTER INC.", "ROG STRIX B850-I GAMING WIFI", "Rev 1.xx", "ASUS", "S9M0CX", "240938"),
    ("b650tom", "Micro-Star International Co., Ltd.", "MS-7D75", "1.0", "7D75-001R", "MAG Series", "Micro-Star International Co., Ltd.", "MAG B650 TOMAHAWK WIFI (MS-7D75)", "1.0", "Micro-Star International Co., Ltd.", "07D7511_", "07D7511_N"),
    ("b650ael", "Gigabyte Technology Co., Ltd.", "B650 AORUS ELITE AX", "1.2", "B650-AORUS-ELITE-AX", "AORUS", "Gigabyte Technology Co., Ltd.", "B650 AORUS ELITE AX", "x.x", "Gigabyte Technology Co., Ltd.", "SN2418", "MB2418"),
    ("b650prs", "ASRock", "B650M Pro RS", "1.0", "90-MXBLP0-A0UAYZ", "Pro Series", "ASRock", "B650M Pro RS", "1.0", "ASRock", "E80-", "M80-"),
]
ouis = [
    ("00:1b:21", "Intel Corporate"),
    ("68:05:ca", "Intel Corporate"),
    ("04:d4:c4", "ASUSTek Computer"),
    ("d8:cb:8a", "Micro-Star Intl"),
    ("b4:2e:99", "Giga-Byte Technology"),
    ("70:85:c2", "ASRock Incorporation"),
    ("00:e0:4c", "Realtek Semiconductor"),
]
presets = [
    ("Steinberg UR22C", "2880x1800", 2880, 1800),
    ("Focusrite Scarlett 2i2", "2560x1440", 2560, 1440),
    ("Realtek ALC1220-VB", "3840x2160", 3840, 2160),
    ("Audient iD14 MKII", "3440x1440", 3440, 1440),
]
b = secrets.choice(boards)
oui, vendor = secrets.choice(ouis)
audio, res, w, h = secrets.choice(presets)
uid = str(uuid.uuid4())
mid = secrets.token_hex(16)
tail = [secrets.randbelow(254) + 1 for _ in range(3)]
mac = f"{oui}:{tail[0]:02x}:{tail[1]:02x}:{tail[2]:02x}"
alnum_u = "ABCDEFGHJKLMNPQRSTUVWXYZ0123456789"
alnum_l = "abcdefghjkmnpqrstuvwxyz23456789"
digits = "0123456789"
rs = lambda alpha, n: "".join(secrets.choice(alpha) for _ in range(n))
hostname = f"{b[0]}-{rs(alnum_l, 6)}"
asset = rs(digits, 6)

prof = {
    "hostname": hostname,
    "username": "agent",
    "machine_id": mid,
    "uuid": uid,
    "mac_address": mac,
    "mac_vendor": vendor,
    "smbios": {
        "system": {
            "manufacturer": b[1], "product": b[2], "version": b[3],
            "serial": b[10] + rs(alnum_u, 8), "uuid": uid, "sku": b[4], "family": b[5],
        },
        "baseboard": {
            "manufacturer": b[6], "product": b[7], "version": b[8],
            "serial": b[11] + rs(digits, 8), "asset_tag": "MB-" + asset,
        },
        "chassis": {
            "manufacturer": b[9], "type": 3, "version": "1.0",
            "serial": "CH-" + rs(alnum_u, 8), "asset_tag": "AT-" + asset,
        },
    },
    "audio_display": {
        "audio_device": audio, "resolution": res, "width": w, "height": h,
        "summary": f"{audio} · {res}",
        "qemu_audio": "ich9-intel-hda",
        "qemu_display": f"virtio-vga,xres={w},yres={h}",
    },
}
with open(out_path, "w", encoding="utf-8") as f:
    json.dump(prof, f, indent=2, ensure_ascii=False)
PYEOF
}

if [[ ! -f "$PROFILE_FILE" ]]; then
  echo "[2/5] Generating realistic consumer hardware fingerprint -> $PROFILE_FILE"
  generate_default_profile "$PROFILE_FILE"
else
  echo "[2/5] Loaded hardware fingerprint profile: $PROFILE_FILE"
fi

# Extract escaped QEMU SMBIOS & hardware values from JSON profile
eval "$(python3 - "$PROFILE_FILE" <<'PYEOF'
import json, shlex, sys

with open(sys.argv[1], "r", encoding="utf-8") as f:
    p = json.load(f)

def esc(val):
    return str(val or "").replace(",", ",,")

t1 = p["smbios"]["system"]
t2 = p["smbios"]["baseboard"]
t3 = p["smbios"]["chassis"]
ad = p.get("audio_display", {})

smbios_t1 = f"type=1,manufacturer={esc(t1['manufacturer'])},product={esc(t1['product'])},version={esc(t1['version'])},serial={esc(t1['serial'])},uuid={esc(t1.get('uuid') or p['uuid'])},sku={esc(t1.get('sku',''))},family={esc(t1.get('family',''))}"
smbios_t2 = f"type=2,manufacturer={esc(t2['manufacturer'])},product={esc(t2['product'])},version={esc(t2['version'])},serial={esc(t2['serial'])},asset={esc(t2.get('asset_tag',''))}"
smbios_t3 = f"type=3,manufacturer={esc(t3['manufacturer'])},type={int(t3.get('type', 3))},version={esc(t3.get('version','1.0'))},serial={esc(t3['serial'])},asset={esc(t3.get('asset_tag',''))}"

vals = {
    "FP_HOSTNAME": p.get("hostname", "agent-ubuntu-01"),
    "FP_USERNAME": p.get("username", "agent"),
    "FP_UUID": p["uuid"],
    "FP_MAC": p["mac_address"],
    "FP_MAC_VENDOR": p.get("mac_vendor", ""),
    "FP_BOARD": f"{t2['manufacturer']} {t2['product']}",
    "FP_AUDIO_SUMMARY": ad.get("summary", "Steinberg UR22C · 2880x1800"),
    "FP_DISP_W": str(ad.get("width", 2880)),
    "FP_DISP_H": str(ad.get("height", 1800)),
    "SMBIOS_T1": smbios_t1,
    "SMBIOS_T2": smbios_t2,
    "SMBIOS_T3": smbios_t3,
}
for k, v in vals.items():
    print(f"{k}={shlex.quote(v)}")
PYEOF
)"

echo "      Hostname      : $FP_HOSTNAME (user: $FP_USERNAME)"
echo "      SMBIOS UUID   : $FP_UUID"
echo "      Motherboard   : $FP_BOARD"
echo "      NIC MAC       : $FP_MAC ($FP_MAC_VENDOR)"
echo "      Audio/Display : $FP_AUDIO_SUMMARY"
echo "      Host Project  : $HOST_PROJECT_DIR (preserved across resets)"

# Detect KVM acceleration
ACCEL_ARGS=()
if [[ -r /dev/kvm && -w /dev/kvm ]]; then
  ACCEL_ARGS=(-enable-kvm -cpu "host,kvm=off")
elif [[ "$ALLOW_NO_KVM" == "1" ]]; then
  echo "[WARN] /dev/kvm unavailable; falling back to TCG software emulation (--allow-no-kvm)."
  ACCEL_ARGS=(-accel tcg -cpu max)
else
  echo "[ERROR] /dev/kvm is not accessible. Add your user to 'kvm' group or run with sudo (or pass --allow-no-kvm)." >&2
  exit 1
fi

# Detect OVMF UEFI firmware for Ubuntu 24.04 GPT/UEFI boot
OVMF_CODE=""
OVMF_VARS_SRC=""
for pair in \
  "/usr/share/OVMF/OVMF_CODE_4M.fd:/usr/share/OVMF/OVMF_VARS_4M.fd" \
  "/usr/share/OVMF/OVMF_CODE.fd:/usr/share/OVMF/OVMF_VARS.fd" \
  "/usr/share/edk2/ovmf/OVMF_CODE.fd:/usr/share/edk2/ovmf/OVMF_VARS.fd" \
  "/usr/share/edk2/x64/OVMF_CODE.4m.fd:/usr/share/edk2/x64/OVMF_VARS.4m.fd"; do
  code_p="${pair%%:*}"
  vars_p="${pair##*:}"
  if [[ -f "$code_p" && -f "$vars_p" ]]; then
    OVMF_CODE="$code_p"
    OVMF_VARS_SRC="$vars_p"
    break
  fi
done

FIRMWARE_ARGS=()
if [[ -n "$OVMF_CODE" ]]; then
  VM_OVMF_VARS="${WORK_DIR}/${VM_NAME}.OVMF_VARS.fd"
  if [[ ! -f "$VM_OVMF_VARS" ]]; then
    cp "$OVMF_VARS_SRC" "$VM_OVMF_VARS"
  fi
  FIRMWARE_ARGS=(
    -drive "if=pflash,format=raw,readonly=on,file=${OVMF_CODE}"
    -drive "if=pflash,format=raw,file=${VM_OVMF_VARS}"
  )
else
  echo "[WARN] OVMF UEFI firmware not found; booting with default firmware. Install 'ovmf' for best Ubuntu 24.04 UEFI support."
fi

# Configure direct LAN networking (bridge or macvtap) so ClashForge router can 1:1 adopt this VM
NET_ARGS=()
MACVTAP_DEV=""
MACVTAP_FD_PATH=""

cleanup_net() {
  if [[ -n "$MACVTAP_DEV" ]] && ip link show "$MACVTAP_DEV" >/dev/null 2>&1; then
    ip link delete "$MACVTAP_DEV" 2>/dev/null || true
  fi
}

if [[ "$NETWORK_MODE" == "auto" ]]; then
  if [[ -n "$BRIDGE_NAME" ]]; then
    NETWORK_MODE="bridge"
  elif [[ -n "$PARENT_IFACE" ]]; then
    NETWORK_MODE="macvtap"
  else
    # Auto-detect existing LAN bridge (br0, br-lan, etc.)
    DETECTED_BR="$(ip -o link show type bridge 2>/dev/null | awk -F': ' '{print $2}' | grep -Ev '^(docker|br-|virbr)' | head -n 1 || true)"
    if [[ -n "$DETECTED_BR" ]]; then
      BRIDGE_NAME="$DETECTED_BR"
      NETWORK_MODE="bridge"
    else
      NETWORK_MODE="user"
    fi
  fi
fi

echo "[3/5] Network mode  : $NETWORK_MODE"
case "$NETWORK_MODE" in
  bridge)
    BRIDGE_NAME="${BRIDGE_NAME:-br0}"
    echo "      Bridge        : $BRIDGE_NAME (direct LAN — ClashForge router 1:1 adoption ready)"
    NET_ARGS=(
      -netdev "bridge,id=net0,br=${BRIDGE_NAME}"
      -device "virtio-net-pci,netdev=net0,mac=${FP_MAC}"
    )
    ;;
  macvtap)
    if [[ -z "$PARENT_IFACE" ]]; then
      PARENT_IFACE="$(ip route show default 2>/dev/null | awk '/default/ {print $5; exit}' || true)"
    fi
    if [[ -z "$PARENT_IFACE" ]]; then
      echo "[ERROR] --parent-iface required for macvtap mode (could not auto-detect default NIC)." >&2
      exit 1
    fi
    if [[ "$EUID" -ne 0 ]]; then
      echo "[ERROR] macvtap creation requires root (run with sudo)." >&2
      exit 1
    fi
    MACVTAP_DEV="cagevtap$(printf '%04x' $((RANDOM % 65535)))"
    ip link add link "$PARENT_IFACE" name "$MACVTAP_DEV" address "$FP_MAC" type macvtap mode bridge
    ip link set "$MACVTAP_DEV" up
    TAP_INDEX="$(cat "/sys/class/net/${MACVTAP_DEV}/ifindex")"
    MACVTAP_FD_PATH="/dev/tap${TAP_INDEX}"
    trap cleanup_net EXIT
    echo "      Macvtap       : $MACVTAP_DEV on $PARENT_IFACE ($MACVTAP_FD_PATH — direct LAN ClashForge 1:1 ready)"
    NET_ARGS=(
      -netdev "tap,id=net0,fd=3"
      -device "virtio-net-pci,netdev=net0,mac=${FP_MAC}"
    )
    ;;
  user)
    echo "      User-mode NAT : SSH forwarded at 127.0.0.1:${SSH_FWD_PORT} -> guest:22 (local Fail-Closed Mihomo fallback)"
    echo "      Tip           : Pass --network-mode bridge --bridge br0 (or --network-mode macvtap) for direct LAN ClashForge 1:1 adoption."
    NET_ARGS=(
      -netdev "user,id=net0,hostfwd=tcp:127.0.0.1:${SSH_FWD_PORT}-:22"
      -device "virtio-net-pci,netdev=net0,mac=${FP_MAC}"
    )
    ;;
  *)
    echo "[ERROR] Unsupported --network-mode: $NETWORK_MODE (expected auto, bridge, macvtap, or user)" >&2
    exit 2
    ;;
esac

# Host project folder sharing (virtiofs if socket provided, otherwise virtio-9p)
MEM_MB=$((MEMORY_GB * 1024))
SHARE_ARGS=()
MEM_ARGS=(-m "${MEM_MB}")
if [[ -n "$VIRTIOFS_SOCKET" ]]; then
  echo "[4/5] Host share    : virtiofs (socket=$VIRTIOFS_SOCKET -> guest: cage-mount-host virtiofs host-project)"
  MEM_ARGS=(
    -m "${MEM_MB}"
    -object "memory-backend-memfd,id=mem,size=${MEM_MB}M,share=on"
    -numa "node,memdev=mem"
  )
  SHARE_ARGS=(
    -chardev "socket,id=char0,path=${VIRTIOFS_SOCKET}"
    -device "vhost-user-fs-pci,queue-size=1024,chardev=char0,tag=host-project"
  )
else
  echo "[4/5] Host share    : virtio-9p ($HOST_PROJECT_DIR -> guest: cage-mount-host 9p host-project)"
  SHARE_ARGS=(
    -virtfs "local,path=${HOST_PROJECT_DIR},mount_tag=host-project,security_model=mapped-xattr,id=hostshare0"
  )
fi

# Audio & Display profile
DISPLAY_ARGS=()
if [[ "$HEADLESS" == "1" || "$DAEMONIZE" == "1" ]]; then
  DISPLAY_ARGS=(-display none -device "virtio-vga,xres=${FP_DISP_W},yres=${FP_DISP_H}")
else
  DISPLAY_ARGS=(-device "virtio-vga,xres=${FP_DISP_W},yres=${FP_DISP_H}")
fi
AUDIO_ARGS=(-device ich9-intel-hda -device hda-duplex)

CONTROL_ARGS=(
  -qmp "unix:${QMP_SOCK},server=on,wait=off"
  -pidfile "$PID_FILE"
)
if [[ "$DAEMONIZE" == "1" ]]; then
  CONTROL_ARGS+=(-daemonize)
fi

rm -f "$QMP_SOCK"

QEMU_CMD=(
  qemu-system-x86_64
  -name "$VM_NAME"
  -machine "q35,accel=kvm:tcg"
  "${ACCEL_ARGS[@]}"
  -smp "$CPU_COUNT"
  "${MEM_ARGS[@]}"
  "${FIRMWARE_ARGS[@]}"
  -uuid "$FP_UUID"
  -smbios "$SMBIOS_T1"
  -smbios "$SMBIOS_T2"
  -smbios "$SMBIOS_T3"
  -drive "file=${VM_DISK},format=qcow2,if=virtio"
  -drive "file=${SEED_ISO},media=cdrom,readonly=on"
  "${NET_ARGS[@]}"
  "${SHARE_ARGS[@]}"
  "${DISPLAY_ARGS[@]}"
  "${AUDIO_ARGS[@]}"
  -device virtio-rng-pci
  "${CONTROL_ARGS[@]}"
)

echo "[5/5] Launching KVM/QEMU Cage VM ($VM_NAME) with full SMBIOS hardware spoofing..."
if [[ "$NETWORK_MODE" == "macvtap" && -n "$MACVTAP_FD_PATH" ]]; then
  exec 3<>"$MACVTAP_FD_PATH"
  if [[ "$DAEMONIZE" == "1" ]]; then
    "${QEMU_CMD[@]}"
    echo "[OK] VM started in background (PID: $(cat "$PID_FILE" 2>/dev/null || echo unknown), QMP: $QMP_SOCK)."
  else
    "${QEMU_CMD[@]}"
  fi
else
  if [[ "$DAEMONIZE" == "1" ]]; then
    "${QEMU_CMD[@]}"
    echo "[OK] VM started in background (PID: $(cat "$PID_FILE" 2>/dev/null || echo unknown), QMP: $QMP_SOCK)."
  else
    exec "${QEMU_CMD[@]}"
  fi
fi
