#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory — Linux KVM/QEMU One-Click Identity Rotation & Hardware Fingerprint Reset
# Modes:
#   fast  (快速换机 / 原地重置, ~10-30s):
#         Keeps system disk & installed dev tools; rotates UUID, SMBIOS Type 1/2/3, MAC,
#         hostname, machine-id, SSH host keys & audio/display profile (+ optional app cleanup).
#         Keeps Linux username, host project folder, proxy config & SSH public keys untouched.
#   fresh (彻底换新机 / 模板重建):
#         Recreates clean working disk from cached base .qcow2 with zero leftover state;
#         rotates Linux username + home dir + ALL hardware & OS fingerprints.
#         Permanently preserves host project folder, proxy config & SSH public keys.

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
WORK_DIR="${CAGE_WORK_DIR:-$PWD}"

MODE="fast"
VM_NAME="${VM_NAME:-agent-ubuntu-01}"
BASE_IMAGE="${BASE_IMAGE:-}"
VM_DISK="${VM_DISK:-}"
SEED_ISO="${SEED_ISO:-${WORK_DIR}/cage-seed.iso}"
HOST_PROJECT_DIR="${HOST_PROJECT_DIR:-${WORK_DIR}/host-project}"
PROFILE_FILE="${PROFILE_FILE:-}"
SSH_HOST="${SSH_HOST:-}"
SSH_PORT="${SSH_PORT:-22}"
SSH_USER="${SSH_USER:-}"
CLEAN_CLAUDE=0
CLEAN_BROWSER=0
CLEAN_CACHES=0
FULL_CLONE=0
NO_START=0
DRY_RUN=0
NETWORK_MODE="${NETWORK_MODE:-auto}"
BRIDGE_NAME="${BRIDGE_NAME:-}"
PARENT_IFACE="${PARENT_IFACE:-}"
CPU_COUNT="${CPU_COUNT:-4}"
MEMORY_GB="${MEMORY_GB:-4}"

usage() {
  cat <<'EOF'
Usage: Rotate-CageVM-KVM.sh [options]

Modes:
  --mode fast                In-place hardware + guest identity rotation (~10-30s, keeps dev tools & username)
  --mode fresh               Rebuild clean disk from cached base .qcow2 (rotates username + all fingerprints)

Options:
  --vm-name <name>           VM instance name (default: agent-ubuntu-01)
  --base-image <path>        Cached base .qcow2 image (required for fresh mode; auto-detected if omitted)
  --disk <path>              Working VM .qcow2 disk (default: ./<vm-name>.qcow2)
  --seed-iso <path>          CIDATA cage-seed.iso path (default: ./cage-seed.iso)
  --host-project <dir>       Persistent host project folder (NEVER touched; default: ./host-project)
  --profile <json>           Fingerprint JSON path (default: ./<vm-name>.fingerprint.json)
  --ssh-host <ip>            Optional VM IP/host to automatically run in-guest 'sudo cage-net reset-identity'
  --ssh-port <port>          SSH port for in-guest reset (default: 22; use 2222 for user-mode NAT)
  --ssh-user <user>          SSH username for fast mode in-guest reset
  --clean-claude             (fast mode) Also clear Claude Code local auth/session files (~/.claude*)
  --clean-browser            (fast mode) Also clear Chrome/Chromium/Firefox profile data
  --clean-caches             (fast mode) Also clear ~/.cache and npm cache
  --full-clone               (fresh mode) Copy full base image instead of thin qcow2 backing overlay
  --network-mode <mode>      Pass through to Start-CageVM-KVM.sh (auto | bridge | macvtap | user)
  --bridge <br0>             Pass through Linux bridge name
  --parent-iface <eth0>      Pass through macvtap parent NIC
  --cpu <n>                  vCPU count (default: 4)
  --memory <gb>              RAM in GB (default: 4)
  --no-start                 Rotate disk & fingerprint without starting VM immediately
  --dry-run                  Preview rotation plan without modifying files or stopping VM
  -h, --help                 Show this help
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode) MODE="$2"; shift 2 ;;
    --vm-name) VM_NAME="$2"; shift 2 ;;
    --base-image) BASE_IMAGE="$2"; shift 2 ;;
    --disk) VM_DISK="$2"; shift 2 ;;
    --seed-iso) SEED_ISO="$2"; shift 2 ;;
    --host-project) HOST_PROJECT_DIR="$2"; shift 2 ;;
    --profile) PROFILE_FILE="$2"; shift 2 ;;
    --ssh-host) SSH_HOST="$2"; shift 2 ;;
    --ssh-port) SSH_PORT="$2"; shift 2 ;;
    --ssh-user) SSH_USER="$2"; shift 2 ;;
    --clean-claude) CLEAN_CLAUDE=1; shift ;;
    --clean-browser) CLEAN_BROWSER=1; shift ;;
    --clean-caches) CLEAN_CACHES=1; shift ;;
    --full-clone) FULL_CLONE=1; shift ;;
    --network-mode) NETWORK_MODE="$2"; shift 2 ;;
    --bridge) BRIDGE_NAME="$2"; shift 2 ;;
    --parent-iface) PARENT_IFACE="$2"; shift 2 ;;
    --cpu) CPU_COUNT="$2"; shift 2 ;;
    --memory) MEMORY_GB="$2"; shift 2 ;;
    --no-start) NO_START=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "[ERROR] Unknown argument: $1" >&2; usage; exit 2 ;;
  esac
done

if [[ "$MODE" != "fast" && "$MODE" != "fresh" ]]; then
  echo "[ERROR] --mode must be 'fast' or 'fresh' (got: $MODE)" >&2
  exit 2
fi

VM_DISK="${VM_DISK:-${WORK_DIR}/${VM_NAME}.qcow2}"
PROFILE_FILE="${PROFILE_FILE:-${WORK_DIR}/${VM_NAME}.fingerprint.json}"
QMP_SOCK="${WORK_DIR}/${VM_NAME}.qmp"
PID_FILE="${WORK_DIR}/${VM_NAME}.pid"

if [[ -z "$BASE_IMAGE" ]]; then
  BASE_IMAGE="$(find "$WORK_DIR" -maxdepth 1 -type f -name 'cage-*.qcow2' ! -name "${VM_NAME}.qcow2" | sort -r | head -n 1 || true)"
fi

echo "=================================================================="
echo "  Cage OS Factory — KVM/QEMU 一键换机与指纹重置 (mode=${MODE})"
echo "=================================================================="
echo "  [永久保留承诺] 绝不触碰以下资产："
echo "    - 宿主机项目目录 : $HOST_PROJECT_DIR"
echo "    - 代理配置凭证   : /etc/cage-net/fallback.yaml & config.yaml"
echo "    - SSH 公钥授权   : ~/.ssh/authorized_keys"
if [[ "$MODE" == "fast" ]]; then
  echo "    - VM 工作区与工具: ~/workspace & 已安装 AI/开发工具"
fi
echo "=================================================================="

# Read current username so fast mode preserves it
CURRENT_USER="${SSH_USER:-}"
if [[ -z "$CURRENT_USER" && -f "$PROFILE_FILE" ]]; then
  CURRENT_USER="$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("username","agent"))' "$PROFILE_FILE" 2>/dev/null || echo "agent")"
fi
CURRENT_USER="${CURRENT_USER:-agent}"

# Generate brand-new consumer hardware fingerprint
NEW_PROFILE_TMP="$(mktemp)"
trap 'rm -f "$NEW_PROFILE_TMP"' EXIT

if command -v cage-net >/dev/null 2>&1; then
  cage-net fingerprint --json > "$NEW_PROFILE_TMP"
  if [[ "$MODE" == "fast" ]]; then
    python3 - "$NEW_PROFILE_TMP" "$CURRENT_USER" <<'PYEOF'
import json, sys
p = json.load(open(sys.argv[1], "r", encoding="utf-8"))
p["username"] = sys.argv[2]
json.dump(p, open(sys.argv[1], "w", encoding="utf-8"), indent=2, ensure_ascii=False)
PYEOF
  fi
else
  python3 - "$NEW_PROFILE_TMP" "$MODE" "$CURRENT_USER" <<'PYEOF'
import json, secrets, sys, uuid

out_path, mode, keep_user = sys.argv[1], sys.argv[2], sys.argv[3]
boards = [
    ("b850ilt", "ASUSTeK COMPUTER INC.", "ROG STRIX B850-I GAMING WIFI", "Rev 1.xx", "90MB1JS0-M0EAY0", "ROG STRIX", "ASUSTeK COMPUTER INC.", "ROG STRIX B850-I GAMING WIFI", "Rev 1.xx", "ASUS", "S9M0CX", "240938"),
    ("b760tuf", "ASUSTeK COMPUTER INC.", "TUF GAMING B760M-PLUS WIFI", "Rev 1.xx", "90MB1ER0-M0EAY0", "TUF GAMING", "ASUSTeK COMPUTER INC.", "TUF GAMING B760M-PLUS WIFI", "Rev 1.xx", "ASUS", "S7M0CY", "231145"),
    ("b650tom", "Micro-Star International Co., Ltd.", "MS-7D75", "1.0", "7D75-001R", "MAG Series", "Micro-Star International Co., Ltd.", "MAG B650 TOMAHAWK WIFI (MS-7D75)", "1.0", "Micro-Star International Co., Ltd.", "07D7511_", "07D7511_N"),
    ("z790pro", "Micro-Star International Co., Ltd.", "MS-7E07", "2.0", "7E07-003R", "PRO Series", "Micro-Star International Co., Ltd.", "PRO Z790-A MAX WIFI (MS-7E07)", "2.0", "Micro-Star International Co., Ltd.", "07E0721_", "07E0721_M"),
    ("b650ael", "Gigabyte Technology Co., Ltd.", "B650 AORUS ELITE AX", "1.2", "B650-AORUS-ELITE-AX", "AORUS", "Gigabyte Technology Co., Ltd.", "B650 AORUS ELITE AX", "x.x", "Gigabyte Technology Co., Ltd.", "SN2418", "MB2418"),
    ("b650prs", "ASRock", "B650M Pro RS", "1.0", "90-MXBLP0-A0UAYZ", "Pro Series", "ASRock", "B650M Pro RS", "1.0", "ASRock", "E80-", "M80-"),
]
ouis = [
    ("00:1b:21", "Intel Corporate"),
    ("68:05:ca", "Intel Corporate"),
    ("a4:bf:01", "Intel Corporate"),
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
    ("Realtek ALC4080", "2560x1600", 2560, 1600),
    ("Audient iD14 MKII", "3440x1440", 3440, 1440),
    ("MOTU M2", "1920x1080", 1920, 1080),
]
names = ["kai", "casey", "alex", "devon", "samir", "noah", "riley", "morgan", "jordan", "quinn", "parker", "ethan"]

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
username = keep_user if mode == "fast" else f"{secrets.choice(names)}{secrets.randbelow(89) + 11:02d}"
asset = rs(digits, 6)

prof = {
    "hostname": hostname,
    "username": username,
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
fi

eval "$(python3 - "$NEW_PROFILE_TMP" <<'PYEOF'
import json, shlex, sys
p = json.load(open(sys.argv[1], "r", encoding="utf-8"))
vals = {
    "NEW_HOSTNAME": p["hostname"],
    "NEW_USERNAME": p["username"],
    "NEW_MACHINE_ID": p["machine_id"],
    "NEW_UUID": p["uuid"],
    "NEW_MAC": p["mac_address"],
    "NEW_MAC_VENDOR": p["mac_vendor"],
    "NEW_BOARD": f"{p['smbios']['baseboard']['manufacturer']} {p['smbios']['baseboard']['product']}",
    "NEW_AUDIO": p["audio_display"]["summary"],
}
for k, v in vals.items():
    print(f"{k}={shlex.quote(v)}")
PYEOF
)"

echo "[1/5] 新硬件指纹已生成（零 QEMU/KVM/Hyper-V 特征）："
echo "      Hostname      : $NEW_HOSTNAME"
echo "      Linux User    : $NEW_USERNAME"
echo "      Machine ID    : $NEW_MACHINE_ID"
echo "      SMBIOS UUID   : $NEW_UUID"
echo "      NIC MAC       : $NEW_MAC ($NEW_MAC_VENDOR)"
echo "      Motherboard   : $NEW_BOARD"
echo "      Audio/Display : $NEW_AUDIO"

if [[ "$DRY_RUN" == "1" ]]; then
  echo "[DRY-RUN] Preview complete. No VM stopped, no disk modified, no files written."
  exit 0
fi

# Build in-guest reset command for fast mode
RESET_FLAGS=(--hostname "$NEW_HOSTNAME" --machine-id "$NEW_MACHINE_ID" --user "$CURRENT_USER")
if [[ "$CLEAN_CLAUDE" == "1" ]]; then RESET_FLAGS+=(--clean-claude); fi
if [[ "$CLEAN_BROWSER" == "1" ]]; then RESET_FLAGS+=(--clean-browser); fi
if [[ "$CLEAN_CACHES" == "1" ]]; then RESET_FLAGS+=(--clean-caches); fi

IN_GUEST_DONE=0
if [[ "$MODE" == "fast" && -n "$SSH_HOST" ]]; then
  echo "[2/5] Running in-guest safe identity reset via SSH (${CURRENT_USER}@${SSH_HOST}:${SSH_PORT})..."
  if ssh -o BatchMode=yes -o ConnectTimeout=8 -o StrictHostKeyChecking=accept-new -p "$SSH_PORT" \
      "${CURRENT_USER}@${SSH_HOST}" \
      "sudo cage-net reset-identity ${RESET_FLAGS[*]}"; then
    IN_GUEST_DONE=1
  else
    echo "[WARN] Could not reach VM via SSH before shutdown; will provide post-boot reset command."
  fi
fi

# Gracefully stop running VM via QMP or PID
stop_vm() {
  local pid=""
  if [[ -f "$PID_FILE" ]]; then
    pid="$(cat "$PID_FILE" 2>/dev/null || true)"
  fi
  if [[ -n "$pid" ]] && kill -0 "$pid" 2>/dev/null; then
    echo "[3/5] Stopping running VM ($VM_NAME, PID $pid)..."
    if [[ -S "$QMP_SOCK" ]]; then
      python3 - "$QMP_SOCK" <<'PYEOF' || true
import socket, sys, time
s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
s.settimeout(3)
s.connect(sys.argv[1])
s.recv(4096)
s.sendall(b'{"execute":"qmp_capabilities"}\n')
time.sleep(0.2)
s.sendall(b'{"execute":"system_powerdown"}\n')
s.close()
PYEOF
    else
      kill -TERM "$pid" 2>/dev/null || true
    fi
    for _ in $(seq 1 20); do
      if ! kill -0 "$pid" 2>/dev/null; then
        break
      fi
      sleep 1
    done
    if kill -0 "$pid" 2>/dev/null; then
      kill -KILL "$pid" 2>/dev/null || true
    fi
  else
    echo "[3/5] VM $VM_NAME is not currently running."
  fi
}

stop_vm

# Save new hardware fingerprint JSON
cp "$NEW_PROFILE_TMP" "$PROFILE_FILE"

if [[ "$MODE" == "fresh" ]]; then
  echo "[4/5] Fresh mode: rebuilding zero-leftover system disk from cached base .qcow2..."
  if [[ -z "$BASE_IMAGE" || ! -f "$BASE_IMAGE" ]]; then
    echo "[ERROR] Cached base .qcow2 image not found. Pass --base-image <path/to/cage-*.qcow2>." >&2
    exit 1
  fi
  rm -f "$VM_DISK" "${WORK_DIR}/${VM_NAME}.OVMF_VARS.fd"
  if [[ "$FULL_CLONE" == "1" ]]; then
    cp "$BASE_IMAGE" "$VM_DISK"
  else
    qemu-img create -f qcow2 -F qcow2 -b "$BASE_IMAGE" "$VM_DISK" >/dev/null
  fi
  echo "      Rebuilt clean disk: $VM_DISK (base: $BASE_IMAGE)"

  # Automatically refresh cage-seed.iso hostname/machine_id/username while preserving proxies & SSH keys if tools exist
  if [[ -f "$SEED_ISO" ]] && command -v xorriso >/dev/null 2>&1; then
    SEED_TMP="$(mktemp -d)"
    if xorriso -osirrox on -indev "$SEED_ISO" -extract / "$SEED_TMP" >/dev/null 2>&1; then
      chmod -R u+w "$SEED_TMP"
      python3 - "$SEED_TMP" "$NEW_HOSTNAME" "$NEW_USERNAME" "$NEW_MACHINE_ID" <<'PYEOF'
import os, sys, time, yaml

seed_dir, new_host, new_user, new_mid = sys.argv[1:5]
meta_path = os.path.join(seed_dir, "meta-data")
user_path = os.path.join(seed_dir, "user-data")
cage_path = os.path.join(seed_dir, "cage-config.yaml")

with open(meta_path, "w", encoding="utf-8") as f:
    f.write(f"instance-id: cage-{new_host}-{int(time.time())}\nlocal-hostname: {new_host}\n")

if os.path.exists(user_path):
    raw = open(user_path, "r", encoding="utf-8").read()
    doc = yaml.safe_load(raw) or {}
    doc["hostname"] = new_host
    if isinstance(doc.get("users"), list) and doc["users"]:
        doc["users"][0]["name"] = new_user
    if isinstance(doc.get("chpasswd"), dict) and isinstance(doc["chpasswd"].get("users"), list) and doc["chpasswd"]["users"]:
        doc["chpasswd"]["users"][0]["name"] = new_user
    with open(user_path, "w", encoding="utf-8") as f:
        f.write("#cloud-config\n" + yaml.safe_dump(doc, sort_keys=False, allow_unicode=True))

if os.path.exists(cage_path):
    cfg = yaml.safe_load(open(cage_path, "r", encoding="utf-8")) or {}
    cfg["hostname"] = new_host
    cfg["username"] = new_user
    cfg["machine_id"] = new_mid
    with open(cage_path, "w", encoding="utf-8") as f:
        f.write(yaml.safe_dump(cfg, sort_keys=False, allow_unicode=True))
PYEOF
      xorriso -as mkisofs -output "${SEED_ISO}.new" -volid CIDATA -joliet -rock "$SEED_TMP" >/dev/null 2>&1 \
        && mv "${SEED_ISO}.new" "$SEED_ISO" \
        && echo "      Refreshed $SEED_ISO (new user=$NEW_USERNAME, hostname=$NEW_HOSTNAME; proxies & SSH keys preserved!)"
    fi
    rm -rf "$SEED_TMP"
  else
    echo "      [NOTE] Install 'xorriso' to auto-rewrite cage-seed.iso, or download a fresh cage-seed.iso from Web UI."
  fi
else
  echo "[4/5] Fast mode: preserved existing system disk ($VM_DISK) and installed dev tools."
fi

if [[ "$NO_START" == "1" ]]; then
  echo "[5/5] Rotation completed (--no-start). Start later with: $SCRIPT_DIR/Start-CageVM-KVM.sh --vm-name $VM_NAME"
  exit 0
fi

START_SCRIPT="${SCRIPT_DIR}/Start-CageVM-KVM.sh"
if [[ ! -x "$START_SCRIPT" ]]; then
  START_SCRIPT="${WORK_DIR}/Start-CageVM-KVM.sh"
fi

echo "[5/5] Restarting VM $VM_NAME with rotated hardware fingerprint..."
START_ARGS=(
  --vm-name "$VM_NAME"
  --disk "$VM_DISK"
  --seed-iso "$SEED_ISO"
  --host-project "$HOST_PROJECT_DIR"
  --profile "$PROFILE_FILE"
  --cpu "$CPU_COUNT"
  --memory "$MEMORY_GB"
  --network-mode "$NETWORK_MODE"
  --daemon
)
if [[ -n "$BRIDGE_NAME" ]]; then START_ARGS+=(--bridge "$BRIDGE_NAME"); fi
if [[ -n "$PARENT_IFACE" ]]; then START_ARGS+=(--parent-iface "$PARENT_IFACE"); fi

bash "$START_SCRIPT" "${START_ARGS[@]}"

if [[ "$MODE" == "fast" && "$IN_GUEST_DONE" == "0" ]]; then
  echo ""
  echo "=================================================================="
  echo "  VM 已启用全新 SMBIOS/UUID/MAC 指纹！若开机前未通过 SSH 执行系统内重置，"
  echo "  请在 SSH 登录后执行以下命令完成 Guest machine-id / hostname / SSH 主机密钥重置："
  echo "    sudo cage-net reset-identity ${RESET_FLAGS[*]}"
  echo "=================================================================="
else
  echo ""
  echo "=================================================================="
  echo "  一键换机完成！(mode=${MODE})"
  echo "  Verify inside VM: cage-net fingerprint --inspect && cage-net check --json"
  echo "=================================================================="
fi
