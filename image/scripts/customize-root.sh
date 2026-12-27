#!/usr/bin/env bash
set -euo pipefail

export DEBIAN_FRONTEND=noninteractive
TOOLS_CSV="${TOOLS_CSV:-claude-code,codex,antigravity,git,gh,node,python-uv,tmux,ripgrep}"
TARGET_ARCH="${TARGET_ARCH:-amd64}"

has_tool() {
  echo ",${TOOLS_CSV}," | grep -qi ",${1},"
}

echo "=== [cage-build] Customizing Ubuntu 24.04 rootfs (arch=${TARGET_ARCH}, tools=${TOOLS_CSV}) ==="

apt-get update -y
apt-get install -y --no-install-recommends \
  nftables \
  ca-certificates \
  curl \
  gnupg \
  jq \
  git \
  tmux \
  ripgrep \
  python3 \
  python3-yaml \
  cifs-utils \
  locales \
  openssh-server \
  sudo \
  cloud-init \
  systemd-timesyncd \
  open-vm-tools \
  qemu-guest-agent

# Hyper-V KVP / guest daemons so Hyper-V host immediately sees the VM IPv4 via Get-VMNetworkAdapter
apt-get install -y --no-install-recommends linux-cloud-tools-common linux-cloud-tools-generic || \
  apt-get install -y --no-install-recommends hyperv-daemons || \
  echo "[cage-build] Note: Hyper-V guest cloud-tools package skipped (kernel already includes hv_vmbus/hv_netvsc/hv_storvsc)."

# Pre-generate common exit-country UTF-8 locales for instant Exit Identity Sync
for loc in \
  en_US.UTF-8 \
  ja_JP.UTF-8 \
  en_GB.UTF-8 \
  de_DE.UTF-8 \
  fr_FR.UTF-8 \
  en_SG.UTF-8 \
  zh_HK.UTF-8 \
  zh_TW.UTF-8 \
  ko_KR.UTF-8 \
  en_CA.UTF-8 \
  en_AU.UTF-8 \
  nl_NL.UTF-8 \
  sv_SE.UTF-8; do
  sed -i "s/^# *${loc}/${loc}/" /etc/locale.gen || true
done
locale-gen

# GitHub CLI (gh)
if has_tool "gh"; then
  echo "=== [cage-build] Installing GitHub CLI (gh) ==="
  mkdir -p -m 755 /etc/apt/keyrings
  curl -fsSL https://cli.github.com/packages/githubcli-archive-keyring.gpg | tee /etc/apt/keyrings/githubcli-archive-keyring.gpg >/dev/null
  chmod go+r /etc/apt/keyrings/githubcli-archive-keyring.gpg
  echo "deb [arch=$(dpkg --print-architecture) signed-by=/etc/apt/keyrings/githubcli-archive-keyring.gpg] https://cli.github.com/packages stable main" \
    > /etc/apt/sources.list.d/github-cli.list
  apt-get update -y
  apt-get install -y --no-install-recommends gh
fi

# Node.js 22 LTS (installed if 'node', 'claude-code', or 'codex' requested)
if has_tool "node" || has_tool "claude-code" || has_tool "codex"; then
  echo "=== [cage-build] Installing Node.js 22 LTS ==="
  curl -fsSL https://deb.nodesource.com/setup_22.x | bash -
  apt-get install -y --no-install-recommends nodejs
  node -v
  npm -v
fi

# AI Vibe Coding CLIs
if has_tool "claude-code"; then
  echo "=== [cage-build] Installing @anthropic-ai/claude-code ==="
  npm install -g @anthropic-ai/claude-code
fi

if has_tool "codex"; then
  echo "=== [cage-build] Installing @openai/codex ==="
  npm install -g @openai/codex
fi

if has_tool "antigravity"; then
  echo "=== [cage-build] Configuring Antigravity CLI helper ==="
  cat <<'AGEOF' > /usr/local/bin/antigravity-install
#!/usr/bin/env bash
set -euo pipefail
echo "Antigravity CLI requires Google account sign-in or your organization's package feed."
echo "Visit https://antigravity.google/ to download or authenticate the latest CLI inside this Cage VM."
AGEOF
  chmod 0755 /usr/local/bin/antigravity-install
fi

# Python + uv
if has_tool "python-uv"; then
  echo "=== [cage-build] Installing Astral uv ==="
  # The variable must be set for the installer shell, not for curl; otherwise uv lands in /root/.local/bin.
  curl -LsSf https://astral.sh/uv/install.sh | env UV_UNMANAGED_INSTALL="/usr/local/bin" sh
  chmod 0755 /usr/local/bin/uv /usr/local/bin/uvx 2>/dev/null || true
fi

# Optional Docker engine
if has_tool "docker"; then
  echo "=== [cage-build] Installing Docker ==="
  apt-get install -y --no-install-recommends docker.io
fi

# Create dedicated unprivileged proxy user for nftables meta skuid matching
if ! id -u cage-proxy >/dev/null 2>&1; then
  useradd --system --no-create-home --shell /usr/sbin/nologin cage-proxy
fi

# Configure cloud-init strictly for NoCloud (CIDATA ISO) so boot is instant with no cloud metadata timeout
mkdir -p /etc/cloud/cloud.cfg.d
cat <<'CCEOF' > /etc/cloud/cloud.cfg.d/90_cage_nocloud.cfg
datasource_list: [ NoCloud, None ]
datasource:
  NoCloud:
    fs_label: CIDATA
network:
  config: disabled
CCEOF

# Ensure DHCP on any Ethernet interface (Hyper-V eth0/en*, VMware ens*, UTM enp*)
mkdir -p /etc/netplan
cat <<'NPEOF' > /etc/netplan/50-cage-dhcp.yaml
network:
  version: 2
  ethernets:
    all-eth:
      match:
        name: "e*"
      dhcp4: true
      dhcp6: false
      accept-ra: false
NPEOF
chmod 0600 /etc/netplan/50-cage-dhcp.yaml

# Disable IPv6 at kernel sysctl layer (defense in depth alongside nftables)
cat <<'SYSEOF' > /etc/sysctl.d/99-cage-disable-ipv6.conf
net.ipv6.conf.all.disable_ipv6 = 1
net.ipv6.conf.default.disable_ipv6 = 1
net.ipv6.conf.lo.disable_ipv6 = 1
SYSEOF

# Disable systemd-resolved stub listener so cage-netd owns /etc/resolv.conf & 127.0.0.1:53 cleanly
mkdir -p /etc/systemd/resolved.conf.d
cat <<'RSEOF' > /etc/systemd/resolved.conf.d/99-cage-nostub.conf
[Resolve]
DNSStubListener=no
RSEOF

# Helpful login MOTD
cat <<'MOTDEOF' > /etc/profile.d/99-cage-welcome.sh
if [ -n "${PS1:-}" ] && [ -x /usr/local/bin/cage-net ]; then
  echo "------------------------------------------------------------------"
  echo " Cage OS Factory — Fail-Closed AI Agent VM"
  echo "   Network status : cage-net status"
  echo "   Security check : cage-net check --json"
  echo "   Switch mode    : sudo cage-net mode <auto|local|upstream>"
  echo "   Host share     : cage-mount-host cifs //HOST_IP/Share"
  echo "------------------------------------------------------------------"
fi
MOTDEOF
chmod 0644 /etc/profile.d/99-cage-welcome.sh

# Ensure permissions and enable systemd services
chmod 0755 /usr/local/bin/cage-netd /usr/local/bin/cage-net /usr/local/bin/mihomo /usr/local/bin/cage-mount-host /usr/local/lib/cage/apply-seed.sh
chmod 0644 /etc/cage-net/boot-lock.nft

systemctl enable cage-boot-lock.service
systemctl enable cage-seed.service
systemctl enable cage-netd.service
systemctl enable ssh.service || systemctl enable sshd.service || true

# Fail the build if a requested tool is not visible to the unprivileged agent user
if has_tool "python-uv"; then
  test -x /usr/local/bin/uv
fi

# Clean up image for minimal size and clean first-boot state
apt-get autoremove -y
apt-get clean
rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/* /root/.npm /root/.cache
truncate -s 0 /etc/machine-id
rm -f /var/lib/dbus/machine-id /etc/ssh/ssh_host_*
echo "=== [cage-build] Rootfs customization completed ==="
