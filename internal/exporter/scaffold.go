package exporter

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ScaffoldConfig controls generation of per-hypervisor import helper scripts.
type ScaffoldConfig struct {
	VMName      string
	Arch        string
	CPUs        int
	MemoryGB    int
	Username    string
	NetworkMode NetworkMode
	Formats     []Format
}

func (c ScaffoldConfig) normalized() ScaffoldConfig {
	out := c
	out.VMName = sanitizeName(out.VMName)
	if strings.TrimSpace(out.Arch) == "" {
		out.Arch = "amd64"
	}
	if out.CPUs <= 0 {
		out.CPUs = 4
	}
	if out.MemoryGB <= 0 {
		out.MemoryGB = 4
	}
	if strings.TrimSpace(out.Username) == "" {
		out.Username = "agent"
	}
	if out.NetworkMode == "" {
		out.NetworkMode = NetworkCageOS
	}
	return out
}

// PlannedScaffoldFiles returns the helper script filenames that will be emitted
// for the requested target formats.
func PlannedScaffoldFiles(formats []Format) []string {
	var files []string
	if HasFormat(formats, FormatVHDX) {
		files = append(files, "Import-HyperV.ps1")
	}
	if HasFormat(formats, FormatVDI) || HasFormat(formats, FormatOVA) {
		files = append(files, "Import-VirtualBox.sh")
	}
	if HasFormat(formats, FormatQCOW2) || HasFormat(formats, FormatRaw) {
		files = append(files, "Start-KVM.sh")
	}
	if HasFormat(formats, FormatVMDK) {
		files = append(files, "Import-VMware.vmx")
	}
	return files
}

// GenerateScaffolds writes ready-to-run per-platform import helper scripts into outDir.
func GenerateScaffolds(outDir string, cfg ScaffoldConfig) ([]string, error) {
	c := cfg.normalized()
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return nil, fmt.Errorf("create output directory: %w", err)
	}

	var written []string

	if HasFormat(c.Formats, FormatVHDX) {
		p := filepath.Join(outDir, "Import-HyperV.ps1")
		content := RenderImportHyperVPS1(c)
		// Write UTF-8 with BOM + CRLF for Windows PowerShell 5.1 compatibility.
		bomContent := append([]byte{0xEF, 0xBB, 0xBF}, []byte(content)...)
		if err := os.WriteFile(p, bomContent, 0o644); err != nil {
			return nil, fmt.Errorf("write Import-HyperV.ps1: %w", err)
		}
		written = append(written, "Import-HyperV.ps1")
	}

	if HasFormat(c.Formats, FormatVDI) || HasFormat(c.Formats, FormatOVA) {
		p := filepath.Join(outDir, "Import-VirtualBox.sh")
		if err := os.WriteFile(p, []byte(RenderImportVirtualBoxSH(c)), 0o755); err != nil {
			return nil, fmt.Errorf("write Import-VirtualBox.sh: %w", err)
		}
		written = append(written, "Import-VirtualBox.sh")
	}

	if HasFormat(c.Formats, FormatQCOW2) || HasFormat(c.Formats, FormatRaw) {
		p := filepath.Join(outDir, "Start-KVM.sh")
		if err := os.WriteFile(p, []byte(RenderStartKVMSH(c)), 0o755); err != nil {
			return nil, fmt.Errorf("write Start-KVM.sh: %w", err)
		}
		written = append(written, "Start-KVM.sh")
	}

	if HasFormat(c.Formats, FormatVMDK) {
		p := filepath.Join(outDir, "Import-VMware.vmx")
		if err := os.WriteFile(p, []byte(RenderVMwareVMX(c)), 0o644); err != nil {
			return nil, fmt.Errorf("write Import-VMware.vmx: %w", err)
		}
		written = append(written, "Import-VMware.vmx")
	}

	return written, nil
}

// RenderImportHyperVPS1 generates a Windows PowerShell 5.1+ compatible Hyper-V
// Generation 2 import & launch script using CRLF line endings.
func RenderImportHyperVPS1(cfg ScaffoldConfig) string {
	c := cfg.normalized()
	vhdxName := c.VMName + ".vhdx"

	lines := []string{
		"#Requires -RunAsAdministrator",
		"<#",
		"  Cage OS Factory (cage-export) - Windows Hyper-V Generation 2 Importer",
		"  - Compatible with Windows PowerShell 5.1 and PowerShell 7+",
		"  - Prioritizes ClashForge-LAN virtual router lab switch, then External switches, then Default Switch",
		"  - Disables Secure Boot on Generation 2 UEFI VM for instant Debian/Ubuntu boot",
		"  - Automatically attaches cage-seed.iso if present in the same directory",
		"#>",
		"param(",
		fmt.Sprintf(`    [string]$VmName = "%s",`, c.VMName),
		fmt.Sprintf(`    [string]$DiskFile = "%s",`, vhdxName),
		fmt.Sprintf(`    [int]$CpuCount = %d,`, c.CPUs),
		fmt.Sprintf(`    [int]$MemoryGB = %d,`, c.MemoryGB),
		fmt.Sprintf(`    [string]$Username = "%s",`, c.Username),
		`    [string]$SwitchName = "",`,
		`    [string]$SeedIso = "cage-seed.iso"`,
		")",
		"",
		`$ErrorActionPreference = "Stop"`,
		`$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path`,
		"Set-Location $ScriptDir",
		"",
		`if (-not (Get-Command Get-VM -ErrorAction SilentlyContinue)) {`,
		`    Write-Host "[ERROR] Hyper-V PowerShell module not found. Enable Hyper-V in Windows Features first." -ForegroundColor Red`,
		"    exit 1",
		"}",
		"",
		`$sourceDisk = Join-Path $ScriptDir $DiskFile`,
		`if (-not (Test-Path $sourceDisk)) {`,
		`    $found = Get-ChildItem -Path $ScriptDir -Filter "*.vhdx" | Select-Object -First 1`,
		"    if ($found) {",
		"        $sourceDisk = $found.FullName",
		"    } else {",
		`        Write-Host "[ERROR] VHDX image not found in $ScriptDir" -ForegroundColor Red`,
		"        exit 1",
		"    }",
		"}",
		"",
		`$vmDisk = Join-Path $ScriptDir ("{0}-vm.vhdx" -f $VmName)`,
		`if (-not (Test-Path $vmDisk)) {`,
		`    Write-Host "[1/4] Creating writable VM disk copy: $vmDisk" -ForegroundColor Yellow`,
		"    Copy-Item -Path $sourceDisk -Destination $vmDisk",
		"} else {",
		`    Write-Host "[1/4] Reusing existing VM disk: $vmDisk" -ForegroundColor Green`,
		"}",
		"",
		"if (-not $SwitchName) {",
		"    $switches = @(Get-VMSwitch)",
		`    $labSw = $switches | Where-Object { $_.Name -eq "ClashForge-LAN" } | Select-Object -First 1`,
		`    $extSw = $switches | Where-Object { $_.SwitchType -eq "External" } | Select-Object -First 1`,
		`    $defSw = $switches | Where-Object { $_.Name -eq "Default Switch" } | Select-Object -First 1`,
		"    if ($labSw) {",
		"        $SwitchName = $labSw.Name",
		"    } elseif ($extSw) {",
		"        $SwitchName = $extSw.Name",
		"    } elseif ($defSw) {",
		"        $SwitchName = $defSw.Name",
		"    } elseif ($switches.Count -gt 0) {",
		"        $SwitchName = $switches[0].Name",
		"    } else {",
		`        Write-Host "[ERROR] No Hyper-V virtual switches found. Create one in Hyper-V Manager." -ForegroundColor Red`,
		"        exit 1",
		"    }",
		"}",
		`Write-Host "[2/4] Using Hyper-V switch: $SwitchName" -ForegroundColor Cyan`,
		"",
		`$seedPath = Join-Path $ScriptDir $SeedIso`,
		`$hasSeed = Test-Path $seedPath`,
		"",
		`$existing = Get-VM -Name $VmName -ErrorAction SilentlyContinue`,
		"if (-not $existing) {",
		`    Write-Host "[3/4] Creating Hyper-V Gen 2 VM '$VmName' ($CpuCount vCPU / $MemoryGB GB RAM)..." -ForegroundColor Yellow`,
		"    New-VM -Name $VmName -Generation 2 -MemoryStartupBytes ($MemoryGB * 1GB) -VHDPath $vmDisk -SwitchName $SwitchName | Out-Null",
		"    Set-VM -Name $VmName -ProcessorCount $CpuCount -AutomaticCheckpointsEnabled $false | Out-Null",
		"    Set-VMMemory -VMName $VmName -DynamicMemoryEnabled $false | Out-Null",
		"    Set-VMFirmware -VMName $VmName -EnableSecureBoot Off | Out-Null",
		"    if ($hasSeed) {",
		"        Add-VMDvdDrive -VMName $VmName -Path $seedPath | Out-Null",
		`        Write-Host "      Attached CIDATA seed ISO: $SeedIso" -ForegroundColor Green`,
		"    }",
		`    Enable-VMIntegrationService -VMName $VmName -Name "Guest Service Interface" -ErrorAction SilentlyContinue`,
		"} else {",
		`    Write-Host "[3/4] Reusing existing VM '$VmName' and updating switch/seed settings..." -ForegroundColor Green`,
		"    if ($hasSeed) {",
		"        $dvd = Get-VMDvdDrive -VMName $VmName | Select-Object -First 1",
		"        if ($dvd) {",
		"            Set-VMDvdDrive -VMName $VmName -Path $seedPath | Out-Null",
		"        } else {",
		"            Add-VMDvdDrive -VMName $VmName -Path $seedPath | Out-Null",
		"        }",
		"    }",
		"    $nic = Get-VMNetworkAdapter -VMName $VmName | Select-Object -First 1",
		"    if ($nic -and $nic.SwitchName -ne $SwitchName) {",
		"        Connect-VMNetworkAdapter -VMName $VmName -SwitchName $SwitchName",
		"    }",
		"}",
		"",
		`if ((Get-VM -Name $VmName).State -ne "Running") {`,
		"    Start-VM -Name $VmName",
		"}",
		"",
		`Write-Host "[4/4] VM started! Waiting for IPv4 address via Hyper-V KVP (up to 60s)..." -ForegroundColor Cyan`,
		"$vmIp = $null",
		"for ($sec = 0; $sec -lt 60; $sec += 3) {",
		"    Start-Sleep -Seconds 3",
		`    $ips = (Get-VMNetworkAdapter -VMName $VmName).IPAddresses | Where-Object { $_ -match "^\d+\.\d+\.\d+\.\d+$" -and $_ -notlike "169.254.*" }`,
		"    if ($ips) {",
		"        $vmIp = $ips[0]",
		"        break",
		"    }",
		`    Write-Host "." -NoNewline`,
		"}",
		`Write-Host ""`,
		"",
		"if ($vmIp) {",
		`    Write-Host "VM IP Address: $vmIp" -ForegroundColor Green`,
		`    Write-Host "  SSH   : ssh $Username@$vmIp" -ForegroundColor White`,
		"    Write-Host \"  Check : ssh $Username@$vmIp `\"cage-net status`\"\" -ForegroundColor White",
		"} else {",
		`    Write-Host "Could not detect IP via KVP within 60s. Open Hyper-V console or check DHCP leases." -ForegroundColor Yellow`,
		"}",
	}

	return strings.Join(lines, "\r\n") + "\r\n"
}

// RenderImportVirtualBoxSH generates a VirtualBox import script supporting .ova and .vdi.
func RenderImportVirtualBoxSH(cfg ScaffoldConfig) string {
	c := cfg.normalized()
	memMB := c.MemoryGB * 1024
	ovaFile := c.VMName + ".ova"
	vdiFile := c.VMName + ".vdi"

	return fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory (cage-export) — VirtualBox Importer
VM_NAME="${VM_NAME:-%s}"
CPUS="${CPUS:-%d}"
MEMORY_MB="${MEMORY_MB:-%d}"
OVA_FILE="${OVA_FILE:-%s}"
VDI_FILE="${VDI_FILE:-%s}"
SEED_ISO="${SEED_ISO:-cage-seed.iso}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if ! command -v VBoxManage >/dev/null 2>&1; then
  echo "[ERROR] VBoxManage not found. Install VirtualBox first." >&2
  exit 1
fi

if [[ -f "${SCRIPT_DIR}/${OVA_FILE}" ]]; then
  echo "[1/2] Importing OVA appliance ${OVA_FILE} as VM '${VM_NAME}'..."
  VBoxManage import "${SCRIPT_DIR}/${OVA_FILE}" \
    --vsys 0 --vmname "${VM_NAME}" \
    --vsys 0 --cpus "${CPUS}" \
    --vsys 0 --memory "${MEMORY_MB}"
  VBoxManage modifyvm "${VM_NAME}" --firmware efi
elif [[ -f "${SCRIPT_DIR}/${VDI_FILE}" ]]; then
  echo "[1/2] Creating VirtualBox VM '${VM_NAME}' from ${VDI_FILE}..."
  VBoxManage createvm --name "${VM_NAME}" --ostype Ubuntu_64 --register
  VBoxManage modifyvm "${VM_NAME}" \
    --cpus "${CPUS}" \
    --memory "${MEMORY_MB}" \
    --firmware efi \
    --nic1 nat \
    --natpf1 "ssh,tcp,127.0.0.1,2222,,22"
  VBoxManage storagectl "${VM_NAME}" --name "SATA" --add sata --controller IntelAhci
  VBoxManage storageattach "${VM_NAME}" --storagectl "SATA" --port 0 --device 0 --type hdd --medium "${SCRIPT_DIR}/${VDI_FILE}"
else
  echo "[ERROR] Neither ${OVA_FILE} nor ${VDI_FILE} found in ${SCRIPT_DIR}" >&2
  exit 1
fi

if [[ -f "${SCRIPT_DIR}/${SEED_ISO}" ]]; then
  echo "[2/2] Attaching CIDATA seed ISO ${SEED_ISO}..."
  VBoxManage storageattach "${VM_NAME}" --storagectl "SATA" --port 1 --device 0 --type dvddrive --medium "${SCRIPT_DIR}/${SEED_ISO}" || true
fi

echo "Done! Start VM with: VBoxManage startvm \"${VM_NAME}\" --type headless"
`, c.VMName, c.CPUs, memMB, ovaFile, vdiFile)
}

// RenderStartKVMSH generates a QEMU/KVM launcher script for .qcow2 or .img outputs.
func RenderStartKVMSH(cfg ScaffoldConfig) string {
	c := cfg.normalized()
	memMB := c.MemoryGB * 1024
	diskFile := c.VMName + ".qcow2"
	diskFormat := "qcow2"
	if !HasFormat(c.Formats, FormatQCOW2) && HasFormat(c.Formats, FormatRaw) {
		diskFile = c.VMName + ".img"
		diskFormat = "raw"
	}
	qemuBin := "qemu-system-x86_64"
	if c.Arch == "arm64" {
		qemuBin = "qemu-system-aarch64"
	}

	return fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory (cage-export) — QEMU / KVM Launcher
VM_NAME="${VM_NAME:-%s}"
DISK_FILE="${DISK_FILE:-%s}"
DISK_FORMAT="${DISK_FORMAT:-%s}"
CPUS="${CPUS:-%d}"
MEMORY_MB="${MEMORY_MB:-%d}"
SSH_PORT="${SSH_PORT:-2222}"
SEED_ISO="${SEED_ISO:-cage-seed.iso}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

QEMU_BIN="${QEMU_BIN:-%s}"
if ! command -v "${QEMU_BIN}" >/dev/null 2>&1; then
  echo "[ERROR] ${QEMU_BIN} not found. Install qemu-system first." >&2
  exit 1
fi

DISK_PATH="${SCRIPT_DIR}/${DISK_FILE}"
if [[ ! -f "${DISK_PATH}" ]]; then
  echo "[ERROR] Disk image not found: ${DISK_PATH}" >&2
  exit 1
fi

ARGS=(
  -name "${VM_NAME}"
  -smp "${CPUS}"
  -m "${MEMORY_MB}"
  -drive "file=${DISK_PATH},format=${DISK_FORMAT},if=virtio"
  -netdev "user,id=net0,hostfwd=tcp:127.0.0.1:${SSH_PORT}-:22"
  -device "virtio-net-pci,netdev=net0"
  -nographic
)

if [[ -e /dev/kvm && -r /dev/kvm && -w /dev/kvm ]]; then
  ARGS+=(-enable-kvm -cpu host)
fi

# Auto-detect UEFI OVMF firmware if installed
for fw in \
  /usr/share/OVMF/OVMF_CODE.fd \
  /usr/share/OVMF/OVMF_CODE_4M.fd \
  /usr/share/edk2/ovmf/OVMF_CODE.fd \
  /usr/share/qemu/OVMF.fd; do
  if [[ -f "$fw" ]]; then
    ARGS+=(-bios "$fw")
    break
  fi
done

if [[ -f "${SCRIPT_DIR}/${SEED_ISO}" ]]; then
  ARGS+=(-cdrom "${SCRIPT_DIR}/${SEED_ISO}")
fi

echo "Starting ${VM_NAME} (SSH on 127.0.0.1:${SSH_PORT})..."
exec "${QEMU_BIN}" "${ARGS[@]}"
`, c.VMName, diskFile, diskFormat, c.CPUs, memMB, qemuBin)
}

// RenderVMwareVMX generates an EFI-enabled VMware Workstation/Fusion .vmx descriptor.
func RenderVMwareVMX(cfg ScaffoldConfig) string {
	c := cfg.normalized()
	memMB := c.MemoryGB * 1024
	vmdkFile := c.VMName + ".vmdk"

	return fmt.Sprintf(`.encoding = "UTF-8"
config.version = "8"
virtualHW.version = "20"
displayName = "%s"
guestOS = "ubuntu-64"
firmware = "efi"
uefi.secureBoot.enabled = "FALSE"
numvcpus = "%d"
memsize = "%d"
sata0.present = "TRUE"
sata0:0.present = "TRUE"
sata0:0.fileName = "%s"
sata0:1.present = "TRUE"
sata0:1.deviceType = "cdrom-image"
sata0:1.fileName = "cage-seed.iso"
ethernet0.present = "TRUE"
ethernet0.virtualDev = "e1000"
ethernet0.connectionType = "bridged"
ethernet0.addressType = "generated"
`, c.VMName, c.CPUs, memMB, vmdkFile)
}
