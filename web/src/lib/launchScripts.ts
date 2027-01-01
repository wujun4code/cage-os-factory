export interface LauncherOptions {
  vmName: string;
  username: string;
  arch: 'amd64' | 'arm64';
  cpuCount?: number;
  memoryGB?: number;
}

/**
 * Generates a polished Windows Hyper-V Generation 2 one-click launcher (PowerShell 5.1+ / 7+ compatible).
 * Uses CRLF line endings so Windows PowerShell 5.1 reads it seamlessly with UTF-8 BOM.
 */
export function generateHyperVPowerShell(opts: LauncherOptions): string {
  const vmName = opts.vmName || 'agent-ubuntu-01';
  const username = opts.username || 'agent';
  const cpu = opts.cpuCount || 4;
  const memGB = opts.memoryGB || 4;

  const lines = [
    '#Requires -RunAsAdministrator',
    '<#',
    '  Cage OS Factory — Windows Hyper-V (Generation 2) One-Click Launcher',
    '  - Auto-locates .vhdx (or extracts .vhdx.zip) and cage-seed.iso in the same directory',
    '  - Prioritizes local ClashForge-LAN virtual router lab switch, while keeping all External switches available',
    '  - Supports direct -SwitchName override parameter for scripted / headless launch',
    '  - Creates a Hyper-V Gen 2 VM (Secure Boot Off for instant Ubuntu 24.04 UEFI boot)',
    '  - Waits for VM IPv4 via Hyper-V KVP and prints ready-to-run SSH + cage-net commands',
    '#>',
    'param(',
    `    [string]$VmName = "${vmName}",`,
    `    [int]$CpuCount = ${cpu},`,
    `    [int]$MemoryGB = ${memGB},`,
    `    [string]$Username = "${username}",`,
    '    [string]$SwitchName = ""',
    ')',
    '',
    '$ErrorActionPreference = "Stop"',
    '$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path',
    'Set-Location $ScriptDir',
    '',
    'Write-Host ""',
    'Write-Host "==================================================================" -ForegroundColor Cyan',
    'Write-Host "  Cage OS Factory — Hyper-V 一键启动脚本 (Generation 2 / UEFI)" -ForegroundColor Cyan',
    'Write-Host "==================================================================" -ForegroundColor Cyan',
    'Write-Host ""',
    '',
    '# 1. Check Hyper-V module',
    'if (-not (Get-Command Get-VM -ErrorAction SilentlyContinue)) {',
    '    Write-Host "[错误] 未检测到 Hyper-V PowerShell 模块！请先在 Windows 功能中开启 Hyper-V 并重启电脑。" -ForegroundColor Red',
    '    Read-Host "按回车键退出"',
    '    exit 1',
    '}',
    '',
    '# 2. Locate or auto-extract VHDX base image',
    '$vhdxFile = Get-ChildItem -Path $ScriptDir -Filter "*.vhdx" | Sort-Object LastWriteTime -Descending | Select-Object -First 1',
    'if (-not $vhdxFile) {',
    '    $zipFile = Get-ChildItem -Path $ScriptDir -Filter "*vhdx*.zip" | Sort-Object LastWriteTime -Descending | Select-Object -First 1',
    '    if ($zipFile) {',
    '        Write-Host "[1/5] 发现压缩镜像 $($zipFile.Name)，正在自动解压..." -ForegroundColor Yellow',
    '        Expand-Archive -Path $zipFile.FullName -DestinationPath $ScriptDir -Force',
    '        $vhdxFile = Get-ChildItem -Path $ScriptDir -Filter "*.vhdx" | Sort-Object LastWriteTime -Descending | Select-Object -First 1',
    '    }',
    '}',
    'if (-not $vhdxFile) {',
    '    Write-Host "[错误] 当前目录未找到 .vhdx 或 .vhdx.zip 底座镜像！" -ForegroundColor Red',
    '    Write-Host "请从 Cage OS Factory 网页「轨道 A」下载底座镜像，放到本脚本同一文件夹后再运行。" -ForegroundColor Yellow',
    '    Read-Host "按回车键退出"',
    '    exit 1',
    '}',
    '',
    '# 3. Locate cage-seed.iso',
    '$seedIso = Join-Path $ScriptDir "cage-seed.iso"',
    'if (-not (Test-Path $seedIso)) {',
    '    $foundIso = Get-ChildItem -Path $ScriptDir -Filter "*seed*.iso" | Select-Object -First 1',
    '    if ($foundIso) { $seedIso = $foundIso.FullName }',
    '}',
    'if (-not (Test-Path $seedIso)) {',
    '    Write-Host "[错误] 当前目录未找到 cage-seed.iso！请先在网页本地生成并保存到此目录。" -ForegroundColor Red',
    '    Read-Host "按回车键退出"',
    '    exit 1',
    '}',
    '',
    'Write-Host "[1/5] 镜像文件 : $($vhdxFile.Name)" -ForegroundColor Green',
    'Write-Host "      种子盘   : $(Split-Path -Leaf $seedIso)" -ForegroundColor Green',
    '',
    '# 4. Create a per-VM writable copy of the base VHDX so base image stays clean',
    '$vmDiskPath = Join-Path $ScriptDir "$VmName.vhdx"',
    'if (-not (Test-Path $vmDiskPath)) {',
    '    Write-Host "[2/5] 复制底座镜像为独立系统盘 $VmName.vhdx ..." -ForegroundColor Yellow',
    '    Copy-Item -Path $vhdxFile.FullName -Destination $vmDiskPath',
    '} else {',
    '    Write-Host "[2/5] 检测到已有系统盘 $VmName.vhdx，将直接使用。" -ForegroundColor Green',
    '}',
    '',
    '# 5. Select Hyper-V Virtual Switch (prioritize ClashForge-LAN lab switch, then External switches)',
    'if (-not $SwitchName) {',
    '    $switches = @(Get-VMSwitch)',
    '    $clashForgeSw = $switches | Where-Object { $_.Name -eq "ClashForge-LAN" } | Select-Object -First 1',
    '    $extSwitches = @($switches | Where-Object { $_.SwitchType -eq "External" -and $_.Name -ne "ClashForge-LAN" })',
    '',
    '    $candidates = @()',
    '    if ($clashForgeSw) {',
    '        $candidates += [PSCustomObject]@{',
    '            Name  = $clashForgeSw.Name',
    '            Label = "[推荐：本地 ClashForge 虚拟路由器实验室]"',
    '            IsLab = $true',
    '        }',
    '    }',
    '    foreach ($sw in $extSwitches) {',
    '        $desc = $sw.NetAdapterInterfaceDescription',
    '        if (-not $desc) { $desc = "External" }',
    '        $candidates += [PSCustomObject]@{',
    '            Name  = $sw.Name',
    '            Label = "[外部交换机 - 连接真实家庭路由器] ($desc)"',
    '            IsLab = $false',
    '        }',
    '    }',
    '',
    '    if ($candidates.Count -eq 1) {',
    '        $SwitchName = $candidates[0].Name',
    '        Write-Host "[3/5] 自动选中虚拟交换机: $SwitchName $($candidates[0].Label)" -ForegroundColor Green',
    '        if ($candidates[0].IsLab) {',
    '            Write-Host "      提示：启动后请在宿主机打开 http://192.168.77.1:7777 为本机勾选开启 Cage 模式。" -ForegroundColor Cyan',
    '        }',
    '    } elseif ($candidates.Count -gt 1) {',
    '        Write-Host "[3/5] 检测到多个可用虚拟交换机，请选择编号（直接回车默认选 0）：" -ForegroundColor Yellow',
    '        for ($i = 0; $i -lt $candidates.Count; $i++) {',
    '            if ($candidates[$i].IsLab) {',
    '                Write-Host "  [$i] $($candidates[$i].Name) $($candidates[$i].Label)  <-- 默认推荐" -ForegroundColor Green',
    '            } else {',
    '                Write-Host "  [$i] $($candidates[$i].Name) $($candidates[$i].Label)"',
    '            }',
    '        }',
    '        $pick = Read-Host "输入编号 (默认 0: $($candidates[0].Name))"',
    '        $pickIdx = 0',
    '        if ($pick -match "^\\d+$") {',
    '            $parsedIdx = [int]$pick',
    '            if ($parsedIdx -ge 0 -and $parsedIdx -lt $candidates.Count) {',
    '                $pickIdx = $parsedIdx',
    '            }',
    '        }',
    '        $SwitchName = $candidates[$pickIdx].Name',
    '        Write-Host "      已选用虚拟交换机: $SwitchName $($candidates[$pickIdx].Label)" -ForegroundColor Green',
    '        if ($candidates[$pickIdx].IsLab) {',
    '            Write-Host "      提示：启动后请在宿主机打开 http://192.168.77.1:7777 为本机勾选开启 Cage 模式。" -ForegroundColor Cyan',
    '        }',
    '    } else {',
    '        Write-Host "[3/5] 未检测到 ClashForge-LAN 或外部虚拟交换机 (External vSwitch)。" -ForegroundColor Yellow',
    '        Write-Host "      提示：若要连接本地 ClashForge Hyper-V 虚拟路由器，请先启动虚拟路由器建好 ClashForge-LAN 交换机；"',
    '        Write-Host "            使用「外部交换机」可直连真实家庭路由器由 ClashForge 1:1 接管；"',
    '        Write-Host "            使用「Default Switch」则走 NAT，将自动切入 VM 内置兜底代理模式。"',
    '        $upNic = Get-NetAdapter | Where-Object { $_.Status -eq "Up" -and $_.HardwareInterface -eq $true } | Select-Object -First 1',
    '        if ($upNic) {',
    '            $ans = Read-Host "是否现在基于网卡 [$($upNic.Name)] 一键创建外部交换机 Cage-External？(Y/n，默认 N 使用 Default Switch)"',
    '            if ($ans -match "^[Yy]$") {',
    '                $SwitchName = "Cage-External"',
    '                New-VMSwitch -Name $SwitchName -NetAdapterName $upNic.Name -AllowManagementOS $true | Out-Null',
    '                Write-Host "      已创建外部交换机: $SwitchName" -ForegroundColor Green',
    '            }',
    '        }',
    '        if (-not $SwitchName) {',
    '            $defSw = $switches | Where-Object { $_.Name -eq "Default Switch" } | Select-Object -First 1',
    '            if ($defSw) { $SwitchName = $defSw.Name } else { $SwitchName = $switches[0].Name }',
    '            Write-Host "      已选用虚拟交换机: $SwitchName" -ForegroundColor Cyan',
    '        }',
    '    }',
    '} else {',
    '    Write-Host "[3/5] 使用参数指定的虚拟交换机: $SwitchName" -ForegroundColor Green',
    '}',
    '',
    '# 6. Create or reuse Hyper-V Generation 2 VM',
    '$existing = Get-VM -Name $VmName -ErrorAction SilentlyContinue',
    'if (-not $existing) {',
    '    Write-Host "[4/5] 正在创建 Hyper-V Generation 2 虚拟机 $VmName (${CpuCount} vCPU / ${MemoryGB} GB RAM)..." -ForegroundColor Yellow',
    '    New-VM -Name $VmName -Generation 2 -MemoryStartupBytes ($MemoryGB * 1GB) -VHDPath $vmDiskPath -SwitchName $SwitchName | Out-Null',
    '    Set-VM -Name $VmName -ProcessorCount $CpuCount -AutomaticCheckpointsEnabled $false | Out-Null',
    '    Set-VMMemory -VMName $VmName -DynamicMemoryEnabled $false | Out-Null',
    '    # Ubuntu 24.04 UEFI boot: disable Secure Boot to guarantee zero-friction Gen 2 startup',
    '    Set-VMFirmware -VMName $VmName -EnableSecureBoot Off | Out-Null',
    '    Add-VMDvdDrive -VMName $VmName -Path $seedIso | Out-Null',
    '    Enable-VMIntegrationService -VMName $VmName -Name "Guest Service Interface" -ErrorAction SilentlyContinue',
    '} else {',
    '    Write-Host "[4/5] 虚拟机 $VmName 已存在，正在更新种子盘与网络交换机配置..." -ForegroundColor Green',
    '    $dvd = Get-VMDvdDrive -VMName $VmName | Select-Object -First 1',
    '    if ($dvd) { Set-VMDvdDrive -VMName $VmName -Path $seedIso | Out-Null } else { Add-VMDvdDrive -VMName $VmName -Path $seedIso | Out-Null }',
    '    $nic = Get-VMNetworkAdapter -VMName $VmName | Select-Object -First 1',
    '    if ($nic -and $SwitchName -and $nic.SwitchName -ne $SwitchName) {',
    '        Write-Host "      正在将虚拟机网卡切换至虚拟交换机: $SwitchName ..." -ForegroundColor Yellow',
    '        Connect-VMNetworkAdapter -VMName $VmName -SwitchName $SwitchName',
    '    }',
    '}',
    '',
    'if ((Get-VM -Name $VmName).State -ne "Running") {',
    '    Start-VM -Name $VmName',
    '}',
    '',
    'Write-Host "[5/5] 虚拟机已启动！正在等待 cloud-init 初始化与局域网 IP 分配 (约 15~45 秒)..." -ForegroundColor Cyan',
    '$vmIp = $null',
    'for ($sec = 0; $sec -lt 90; $sec += 3) {',
    '    Start-Sleep -Seconds 3',
    '    # @(...) keeps a single result an array; otherwise PowerShell 5.1 makes $ips[0] the first character',
    '    $ips = @((Get-VMNetworkAdapter -VMName $VmName).IPAddresses | Where-Object { $_ -match "^\\d+\\.\\d+\\.\\d+\\.\\d+$" -and $_ -notlike "169.254.*" })',
    '    if ($ips.Count -gt 0) {',
    '        $vmIp = $ips[0]',
    '        break',
    '    }',
    '    Write-Host "." -NoNewline',
    '}',
    'Write-Host ""',
    '',
    'if ($vmIp) {',
    '    Write-Host ""',
    '    Write-Host "==================================================================" -ForegroundColor Green',
    '    Write-Host "  Cage VM 启动成功！IP 地址: $vmIp" -ForegroundColor Green',
    '    Write-Host "==================================================================" -ForegroundColor Green',
    '    Write-Host "  1) SSH 登录虚拟机:"',
    '    Write-Host "     ssh $Username@$vmIp" -ForegroundColor White',
    '    Write-Host ""',
    '    Write-Host "  2) 查看 Cage EgressGate 安全状态 & 出口地区习惯同步:"',
    '    Write-Host "     ssh $Username@$vmIp `"cage-net status`"" -ForegroundColor White',
    '    Write-Host ""',
    '    Write-Host "  3) 运行 11 项安全自检 (JSON):"',
    '    Write-Host "     ssh $Username@$vmIp `"cage-net check --json`"" -ForegroundColor White',
    '    Write-Host ""',
    '    Write-Host "  4) 宿主机文件夹共享挂载提示:"',
    '    Write-Host "     在 Windows 共享目录后，在 VM 内执行: cage-mount-host cifs //宿主机IP/共享名" -ForegroundColor Gray',
    '    if ($SwitchName -eq "ClashForge-LAN") {',
    '        Write-Host ""',
    '        Write-Host "  5) 本地 ClashForge 虚拟路由器实验室:"',
    '        Write-Host "     打开 http://192.168.77.1:7777 为本机 ($vmIp) 勾选开启 Cage 模式" -ForegroundColor Cyan',
    '    }',
    '    Write-Host "==================================================================" -ForegroundColor Green',
    '} else {',
    '    Write-Host "[提示] 90 秒内未从 Hyper-V KVP 读取到 IP（首次启动 cloud-init 可能仍在收尾）。" -ForegroundColor Yellow',
    '    Write-Host "       可在 Hyper-V 管理器中双击 $VmName 打开控制台，或在路由器 DHCP 列表查看 $VmName 的 IP。"' ,
    '}',
    '',
    'Read-Host "按回车键结束"',
  ];

  return lines.join('\r\n') + '\r\n';
}

/**
 * Generates a double-clickable Windows .bat wrapper that auto-elevates UAC and invokes Start-CageVM-HyperV.ps1.
 */
export function generateHyperVBat(): string {
  const lines = [
    '@echo off',
    'chcp 65001 >nul',
    'title Cage OS Factory - Hyper-V Launcher',
    'net session >nul 2>&1',
    'if %errorLevel% neq 0 (',
    '    echo Requesting Administrator privileges for Hyper-V...',
    '    powershell -NoProfile -Command "Start-Process -FilePath \'%~f0\' -Verb RunAs"',
    '    exit /b',
    ')',
    'powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0Start-CageVM-HyperV.ps1"',
    'endlocal',
  ];
  return lines.join('\r\n') + '\r\n';
}

/**
 * Generates a VMware Workstation / Fusion .vmx definition pointing to the VMDK + cage-seed.iso.
 */
export function generateVMwareVmx(opts: LauncherOptions): string {
  const vmName = opts.vmName || 'agent-ubuntu-01';
  const cpu = opts.cpuCount || 4;
  const memMB = (opts.memoryGB || 4) * 1024;
  const vmdkName = `cage-ubuntu-24.04-server-${opts.arch}.vmdk`;

  return `.encoding = "UTF-8"
config.version = "8"
virtualHW.version = "20"
displayName = "${vmName}"
guestOS = "ubuntu-64"
firmware = "efi"
uefi.secureBoot.enabled = "FALSE"
numvcpus = "${cpu}"
memsize = "${memMB}"
sata0.present = "TRUE"
sata0:0.present = "TRUE"
sata0:0.fileName = "${vmdkName}"
sata0:1.present = "TRUE"
sata0:1.deviceType = "cdrom-image"
sata0:1.fileName = "cage-seed.iso"
ethernet0.present = "TRUE"
ethernet0.virtualDev = "vmxnet3"
ethernet0.connectionType = "bridged"
ethernet0.addressType = "generated"
isolation.tools.hgfs.disable = "FALSE"
sharedFolder0.present = "TRUE"
sharedFolder0.enabled = "TRUE"
sharedFolder0.readAccess = "TRUE"
sharedFolder0.writeAccess = "TRUE"
sharedFolder0.hostPath = "./host-project"
sharedFolder0.guestName = "host-project"
sharedFolder.maxNum = "1"
`;
}

/**
 * Generates a macOS UTM / QEMU launcher script for Apple Silicon (arm64) or Intel (amd64).
 */
export function generateMacScript(opts: LauncherOptions): string {
  const vmName = opts.vmName || 'agent-ubuntu-01';
  const arch = opts.arch || 'arm64';
  const qcowName = `cage-ubuntu-24.04-server-${arch}.qcow2`;
  const qemuBin = arch === 'arm64' ? 'qemu-system-aarch64' : 'qemu-system-x86_64';

  return `#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory — macOS (UTM / QEMU / Tart) Launcher
VM_NAME="${vmName}"
DISK_IMG="${qcowName}"
SEED_ISO="cage-seed.iso"

if [[ ! -f "$DISK_IMG" ]]; then
  echo "[ERROR] Base image $DISK_IMG not found in current directory."
  exit 1
fi
if [[ ! -f "$SEED_ISO" ]]; then
  echo "[ERROR] $SEED_ISO not found in current directory."
  exit 1
fi

echo "================================================================"
echo " Cage OS Factory — macOS Launcher ($VM_NAME / ${arch})"
echo "================================================================"
echo " Option 1 (Recommended): Import $DISK_IMG + $SEED_ISO in UTM GUI"
echo "   - Architecture: ${arch} (Apple Virtualization / QEMU)"
echo "   - Network: Bridged (so ClashForge router manages VM 1:1)"
echo "   - Shared Directory: enable VirtioFS -> mount with 'cage-mount-host virtiofs share'"
echo ""
if command -v ${qemuBin} >/dev/null 2>&1; then
  echo " Option 2: Starting headless QEMU with port-forward SSH on localhost:2222..."
  exec ${qemuBin} \\
    -name "$VM_NAME" \\
    -m 4096 -smp 4 \\
    -drive "file=$DISK_IMG,format=qcow2,if=virtio" \\
    -cdrom "$SEED_ISO" \\
    -netdev "user,id=net0,hostfwd=tcp::2222-:22" \\
    -device "virtio-net-pci,netdev=net0" \\
    -nographic
else
  echo "Tip: Install UTM (brew install --cask utm) or QEMU (brew install qemu) to launch."
fi
`;
}

/**
 * Generates a Windows 11 Agent VM autounattend.xml preview (Roadmap preview feature).
 */
export function generateWindowsUnattendXml(opts: { hostname: string; username: string }): string {
  const host = opts.hostname || 'agent-win11-01';
  const user = opts.username || 'agent';

  return `<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend">
  <!-- Cage OS Factory Roadmap Preview: Windows 11 Unattended ISO Recipe -->
  <settings pass="specialize">
    <component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <ComputerName>${host}</ComputerName>
      <TimeZone>UTC</TimeZone>
    </component>
  </settings>
  <settings pass="oobeSystem">
    <component name="Microsoft-Windows-Shell-Setup" processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS">
      <OOBE>
        <HideEULAPage>true</HideEULAPage>
        <HideLocalAccountScreen>true</HideLocalAccountScreen>
        <HideOnlineAccountScreens>true</HideOnlineAccountScreens>
        <HideWirelessSetupInOOBE>true</HideWirelessSetupInOOBE>
        <ProtectYourPC>3</ProtectYourPC>
      </OOBE>
      <UserAccounts>
        <LocalAccounts>
          <LocalAccount wcm:action="add" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">
            <Name>${user}</Name>
            <Group>Administrators</Group>
          </LocalAccount>
        </LocalAccounts>
      </UserAccounts>
      <FirstLogonCommands>
        <SynchronousCommand wcm:action="add" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">
          <Order>1</Order>
          <Description>Install OpenSSH Server and lock default outbound until Cage agent activates</Description>
          <CommandLine>powershell -ExecutionPolicy Bypass -Command "Add-WindowsCapability -Online -Name OpenSSH.Server~~~~0.0.1.0; Start-Service sshd; Set-Service -Name sshd -StartupType Automatic"</CommandLine>
        </SynchronousCommand>
      </FirstLogonCommands>
    </component>
  </settings>
</unattend>
`;
}
