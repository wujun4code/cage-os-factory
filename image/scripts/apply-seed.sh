#!/usr/bin/env bash
set -euo pipefail

# Zero-knowledge first-boot seed applier.
# Reads cage-config.yaml from CIDATA ISO (or /var/lib/cloud/seed/nocloud/cage-config.yaml),
# securely installs /etc/cage-net/fallback.yaml as root:root 0600, writes /etc/cage-net/config.yaml,
# prepares ~/workspace and /mnt/host-project, and removes any temporary plaintext copies.

SEED_MOUNT="/run/cage-seed"
CONFIG_SRC=""
MOUNTED_HERE=0

cleanup() {
  if [[ "$MOUNTED_HERE" -eq 1 ]]; then
    umount "$SEED_MOUNT" 2>/dev/null || true
    rmdir "$SEED_MOUNT" 2>/dev/null || true
  fi
}
trap cleanup EXIT

mkdir -p /etc/cage-net /run/cage-net

# 1. Locate CIDATA seed volume
CIDATA_DEV="$(blkid -L CIDATA 2>/dev/null || blkid -L cidata 2>/dev/null || true)"
if [[ -n "$CIDATA_DEV" ]]; then
  mkdir -p "$SEED_MOUNT"
  if mount -o ro "$CIDATA_DEV" "$SEED_MOUNT" 2>/dev/null; then
    MOUNTED_HERE=1
    for candidate in "$SEED_MOUNT/cage-config.yaml" "$SEED_MOUNT/CAGE-CONFIG.YAML" "$SEED_MOUNT/cage_config.yaml"; do
      if [[ -f "$candidate" ]]; then
        CONFIG_SRC="$candidate"
        break
      fi
    done
  fi
fi

# Fallback path if cloud-init copied seed data locally
if [[ -z "$CONFIG_SRC" && -f /var/lib/cloud/seed/nocloud/cage-config.yaml ]]; then
  CONFIG_SRC="/var/lib/cloud/seed/nocloud/cage-config.yaml"
fi

if [[ -z "$CONFIG_SRC" ]]; then
  echo "[cage-seed] No cage-config.yaml found on CIDATA volume; keeping existing /etc/cage-net configuration."
  exit 0
fi

echo "[cage-seed] Applying configuration from $CONFIG_SRC ..."

python3 - "$CONFIG_SRC" <<'PYEOF'
import os
import pwd
import re
import subprocess
import sys
import yaml

src = sys.argv[1]
with open(src, "r", encoding="utf-8") as f:
    data = yaml.safe_load(f) or {}

mode = str(data.get("mode", "auto")).strip().lower()
if mode not in ("auto", "local", "upstream"):
    mode = "auto"

policy = str(data.get("identity_policy", "en_US_exit_locale")).strip()
if policy not in ("en_US_exit_locale", "follow_exit_full"):
    policy = "en_US_exit_locale"

username = str(data.get("username", "agent")).strip() or "agent"
hostname = str(data.get("hostname", "")).strip().lower()
machine_id = str(data.get("machine_id", "")).strip().lower()
mgmt_target = str(data.get("mgmt_probe_target", "auto")).strip() or "auto"
mgmt_ports = data.get("mgmt_probe_ports")
if not isinstance(mgmt_ports, list) or len(mgmt_ports) == 0:
    mgmt_ports = [7777, 22, 80]
disallowed = data.get("disallowed_exit_countries", ["CN"])
if not isinstance(disallowed, list):
    disallowed = ["CN"]

cfg = {
    "mode": mode,
    "identity_policy": policy,
    "fallback_path": "/etc/cage-net/fallback.yaml",
    "runtime_mihomo_path": "/run/cage-net/mihomo.yaml",
    "state_path": "/run/cage-net/state.json",
    "socket_path": "/run/cage-net/cage-netd.sock",
    "mihomo_binary": "/usr/local/bin/mihomo",
    "proxy_user": "cage-proxy",
    "mixed_port": 7890,
    "redir_port": 7892,
    "doh_listen_addr": "127.0.0.1:53",
    "doh_endpoints": [
        "https://1.1.1.1/dns-query",
        "https://8.8.8.8/dns-query",
    ],
    "lease_seconds": 90,
    "mgmt_probe_target": mgmt_target,
    "mgmt_probe_ports": mgmt_ports,
    "disallowed_exit_countries": disallowed,
    "allow_ssh_inbound": True,
    "ssh_port": 22,
}

with open("/etc/cage-net/config.yaml", "w", encoding="utf-8") as f:
    yaml.safe_dump(cfg, f, sort_keys=False, allow_unicode=True)
os.chmod("/etc/cage-net/config.yaml", 0o644)

proxies = data.get("fallback_proxies") or data.get("proxies") or []
if isinstance(proxies, list) and len(proxies) > 0:
    fd = os.open("/etc/cage-net/fallback.yaml", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        yaml.safe_dump({"proxies": proxies}, f, sort_keys=False, allow_unicode=True)
    os.chown("/etc/cage-net/fallback.yaml", 0, 0)
    os.chmod("/etc/cage-net/fallback.yaml", 0o600)
    print(f"[cage-seed] Installed {len(proxies)} fallback proxy node(s) into /etc/cage-net/fallback.yaml (root:root 0600)")
else:
    print("[cage-seed] WARNING: No fallback_proxies found in seed; local fallback mode will stay fail-closed.")

# Prepare workspace directories for target user
try:
    pw = pwd.getpwnam(username)
    uid, gid, home = pw.pw_uid, pw.pw_gid, pw.pw_dir
except KeyError:
    uid, gid, home = 0, 0, "/root"

ws = os.path.join(home, "workspace")
os.makedirs(ws, exist_ok=True)
os.chown(ws, uid, gid)

host_mnt = "/mnt/host-project"
os.makedirs(host_mnt, exist_ok=True)
os.chown(host_mnt, uid, gid)

# Apply optional initial hostname from cage-config.yaml
if hostname and re.match(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$", hostname):
    old_host = ""
    if os.path.exists("/etc/hostname"):
        with open("/etc/hostname", "r", encoding="utf-8") as f:
            old_host = f.read().strip()
    with open("/etc/hostname", "w", encoding="utf-8") as f:
        f.write(hostname + "\n")
    os.chmod("/etc/hostname", 0o644)

    hosts_lines = []
    if os.path.exists("/etc/hosts"):
        with open("/etc/hosts", "r", encoding="utf-8") as f:
            hosts_lines = f.read().splitlines()
    out_lines = []
    has_127011 = False
    has_localhost = False
    for line in hosts_lines:
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            out_lines.append(line)
            continue
        parts = stripped.split()
        if len(parts) >= 2 and parts[0] == "127.0.0.1":
            has_localhost = True
            if old_host and old_host != "localhost":
                parts = [parts[0]] + [hostname if tok == old_host else tok for tok in parts[1:]]
                out_lines.append("\t".join(parts))
                continue
        if len(parts) >= 2 and parts[0] == "127.0.1.1":
            out_lines.append(f"127.0.1.1\t{hostname}")
            has_127011 = True
            continue
        out_lines.append(line)
    if not has_localhost:
        out_lines.append("127.0.0.1\tlocalhost")
    if not has_127011:
        out_lines.append(f"127.0.1.1\t{hostname}")
    with open("/etc/hosts", "w", encoding="utf-8") as f:
        f.write("\n".join(out_lines) + "\n")
    try:
        subprocess.run(["hostnamectl", "set-hostname", hostname], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    except FileNotFoundError:
        pass
    print(f"[cage-seed] Applied seed hostname: {hostname}")

# Apply optional initial 32-hex machine_id from cage-config.yaml
if machine_id and re.match(r"^[0-9a-f]{32}$", machine_id) and machine_id != "0" * 32:
    if os.path.exists("/etc/machine-id"):
        os.chmod("/etc/machine-id", 0o644)
    with open("/etc/machine-id", "w", encoding="utf-8") as f:
        f.write(machine_id + "\n")
    os.chmod("/etc/machine-id", 0o444)

    dbus_mid = "/var/lib/dbus/machine-id"
    if os.path.islink(dbus_mid):
        pass
    elif os.path.isdir("/var/lib/dbus"):
        if os.path.exists(dbus_mid):
            os.chmod(dbus_mid, 0o644)
        with open(dbus_mid, "w", encoding="utf-8") as f:
            f.write(machine_id + "\n")
        os.chmod(dbus_mid, 0o444)
    print(f"[cage-seed] Applied seed machine_id: {machine_id[:8]}...")
PYEOF

# Remove any cloud-init plaintext leftover if present
rm -f /var/lib/cloud/seed/nocloud/cage-config.yaml /tmp/cage-config.yaml

echo "[cage-seed] Done."
