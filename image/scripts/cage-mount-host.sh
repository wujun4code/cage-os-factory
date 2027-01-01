#!/usr/bin/env bash
set -euo pipefail

MOUNT_POINT="/mnt/host-project"
sudo mkdir -p "$MOUNT_POINT"

usage() {
  cat <<'EOF'
cage-mount-host — Mount host shared project folder into /mnt/host-project

Usage:
  cage-mount-host cifs //HOST_IP/ShareName [username]   # Hyper-V / Windows SMB share
  cage-mount-host vmware [share_name]                   # VMware Shared Folders (hgfs)
  cage-mount-host virtiofs [tag]                        # Mac UTM / Tart / Linux KVM VirtioFS (default tag: host-project)
  cage-mount-host 9p [tag]                              # Linux KVM/QEMU virtio-9p share (default tag: host-project)
EOF
}

if [[ $# -lt 1 ]]; then
  usage
  exit 1
fi

KIND="$1"
shift

case "$KIND" in
  cifs|smb)
    if [[ $# -lt 1 ]]; then
      usage
      exit 1
    fi
    SHARE="$1"
    USER_NAME="${2:-$USER}"
    echo "Mounting Windows SMB share $SHARE -> $MOUNT_POINT (user=$USER_NAME)..."
    sudo mount -t cifs "$SHARE" "$MOUNT_POINT" -o "username=${USER_NAME},uid=$(id -u),gid=$(id -g),vers=3.0"
    echo "Mounted at $MOUNT_POINT"
    ;;
  vmware)
    SHARE_NAME="${1:-}"
    if [[ -n "$SHARE_NAME" ]]; then
      sudo vmhgfs-fuse ".host:/${SHARE_NAME}" "$MOUNT_POINT" -o allow_other,uid="$(id -u)",gid="$(id -g)"
    else
      sudo vmhgfs-fuse ".host:/" "$MOUNT_POINT" -o allow_other,uid="$(id -u)",gid="$(id -g)"
    fi
    echo "Mounted VMware shared folder at $MOUNT_POINT"
    ;;
  virtiofs|utm|tart)
    TAG="${1:-host-project}"
    sudo mount -t virtiofs "$TAG" "$MOUNT_POINT"
    echo "Mounted VirtioFS tag '$TAG' at $MOUNT_POINT"
    ;;
  9p|kvm|qemu)
    TAG="${1:-host-project}"
    sudo mount -t 9p -o trans=virtio,version=9p2000.L,msize=104857600 "$TAG" "$MOUNT_POINT"
    echo "Mounted KVM 9p share tag '$TAG' at $MOUNT_POINT"
    ;;
  *)
    usage
    exit 1
    ;;
esac
