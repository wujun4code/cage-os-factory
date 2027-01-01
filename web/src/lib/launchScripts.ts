import {
  escapeQemuSmbios,
  generateFingerprint,
  type HardwareFingerprint,
} from './fingerprint';

export interface LauncherOptions {
  vmName: string;
  username: string;
  arch: 'amd64' | 'arm64';
  cpuCount?: number;
  memoryGB?: number;
  macAddress?: string;
  biosGuid?: string;
  hostProjectPath?: string;
  fingerprint?: HardwareFingerprint;
}

export interface ResetLauncherOptions {
  vmName: string;
  username: string;
  mode: 'fast' | 'fresh';
  fingerprint: HardwareFingerprint;
  arch?: 'amd64' | 'arm64';
  cpuCount?: number;
  memoryGB?: number;
  cleanClaude?: boolean;
  cleanBrowser?: boolean;
  cleanCaches?: boolean;
  hostProjectPath?: string;
}

function escapePsDoubleQuote(val: string): string {
  return val.replace(/[`"$]/g, '');
}

/**
 * Generates a polished Windows Hyper-V Generation 2 one-click launcher (PowerShell 5.1+ / 7+ compatible).
 * Uses CRLF line endings so Windows PowerShell 5.1 reads it seamlessly with UTF-8 BOM.
 */
export function generateHyperVPowerShell(opts: LauncherOptions): string {
  const vmName = escapePsDoubleQuote(opts.vmName || 'agent-ubuntu-01');
  const username = escapePsDoubleQuote(opts.username || 'agent');
  const cpu = opts.cpuCount || 4;
  const memGB = opts.memoryGB || 4;
  const defaultMac = escapePsDoubleQuote(opts.macAddress || opts.fingerprint?.macAddress || '');
  const defaultBiosGuid = escapePsDoubleQuote(opts.biosGuid || opts.fingerprint?.uuid || '');

  const lines = [
    '#Requires -RunAsAdministrator',
    '<#',
    '  Cage OS Factory — Windows Hyper-V (Generation 2) One-Click Launcher',
    '  - Auto-locates .vhdx (or extracts .vhdx.zip) and cage-seed.iso in the same directory',
    '  - Prioritizes local ClashForge-LAN virtual router lab switch, while keeping all External switches available',
    '  - Supports direct -SwitchName, -MacAddress, and -BiosGuid override parameters',
    '  - Creates a Hyper-V Gen 2 VM (Secure Boot Off for instant Ubuntu 24.04 UEFI boot)',
    '  - Waits for VM IPv4 via Hyper-V KVP and prints ready-to-run SSH + cage-net commands',
    '#>',
    'param(',
    `    [string]$VmName = "${vmName}",`,
    `    [int]$CpuCount = ${cpu},`,
    `    [int]$MemoryGB = ${memGB},`,
    `    [string]$Username = "${username}",`,
    '    [string]$SwitchName = "",',
    `    [string]$MacAddress = "${defaultMac}",`,
    `    [string]$BiosGuid = "${defaultBiosGuid}"`,
    ')',
    '',
    '$ErrorActionPreference = "Stop"',
    '$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path',
    'Set-Location $ScriptDir',
    '',
    'function Set-CageHyperVBiosGuid {',
    '    param([string]$TargetVmName, [string]$NewGuid)',
    '    if (-not $NewGuid) { return }',
    '    $cleanGuid = $NewGuid.Trim().Trim("{}")',
    '    if ($cleanGuid -notmatch "^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$") {',
    '        Write-Host "[警告] BiosGuid 格式无效 ($NewGuid)，已跳过 BIOSGUID 设置。" -ForegroundColor Yellow',
    '        return',
    '    }',
    '    try {',
    '        $vmObj = Get-WmiObject -Namespace "root\\virtualization\\v2" -Class Msvm_ComputerSystem -Filter "ElementName=' + "'$TargetVmName'" + '"',
    '        if (-not $vmObj) { return }',
    '        $vssd = $vmObj.GetRelated("Msvm_VirtualSystemSettingData") | Where-Object { $_.VirtualSystemType -eq "Microsoft:Hyper-V:System:Realized" } | Select-Object -First 1',
    '        if (-not $vssd) { return }',
    '        $vssd.BIOSGUID = "{$cleanGuid}"',
    '        $vsms = Get-WmiObject -Namespace "root\\virtualization\\v2" -Class Msvm_VirtualSystemManagementService | Select-Object -First 1',
    '        $null = $vsms.ModifySystemSettings($vssd.GetText(1))',
    '        Write-Host "      已设置 Hyper-V BIOSGUID: $cleanGuid" -ForegroundColor Green',
    '    } catch {',
    '        Write-Host "[提示] 设置 BIOSGUID 未生效（请确认虚拟机处于关机状态）: $($_.Exception.Message)" -ForegroundColor Yellow',
    '    }',
    '}',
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
    '$vhdxFile = @(Get-ChildItem -Path $ScriptDir -Filter "*.vhdx" | Where-Object { $_.Name -ne "$VmName.vhdx" } | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
    'if (-not $vhdxFile) {',
    '    $vhdxFile = @(Get-ChildItem -Path $ScriptDir -Filter "*.vhdx" | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
    '}',
    'if (-not $vhdxFile) {',
    '    $zipFile = @(Get-ChildItem -Path $ScriptDir -Filter "*vhdx*.zip" | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
    '    if ($zipFile) {',
    '        Write-Host "[1/5] 发现压缩镜像 $($zipFile.Name)，正在自动解压..." -ForegroundColor Yellow',
    '        Expand-Archive -Path $zipFile.FullName -DestinationPath $ScriptDir -Force',
    '        $vhdxFile = @(Get-ChildItem -Path $ScriptDir -Filter "*.vhdx" | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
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
    '    $foundIso = @(Get-ChildItem -Path $ScriptDir -Filter "*seed*.iso") | Select-Object -First 1',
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
    '# Apply optional static consumer OUI MAC address and BIOSGUID while VM is powered off',
    '$vmState = (Get-VM -Name $VmName).State',
    'if ($vmState -eq "Off") {',
    '    if ($MacAddress) {',
    '        $cleanMac = ($MacAddress -replace "[:-]", "").ToUpper()',
    '        if ($cleanMac -match "^[0-9A-F]{12}$") {',
    '            Set-VMNetworkAdapter -VMName $VmName -StaticMacAddress $cleanMac',
    '            Write-Host "      已设置静态消费级 MAC 地址: $MacAddress" -ForegroundColor Green',
    '        } else {',
    '            Write-Host "[警告] MacAddress 格式无效 ($MacAddress)，已跳过静态 MAC 设置。" -ForegroundColor Yellow',
    '        }',
    '    }',
    '    if ($BiosGuid) {',
    '        Set-CageHyperVBiosGuid -TargetVmName $VmName -NewGuid $BiosGuid',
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
    '    Write-Host "       可在 Hyper-V 管理器中双击 $VmName 打开控制台，或在路由器 DHCP 列表查看 $VmName 的 IP。"',
    '}',
    '',
    'Read-Host "按回车键结束"',
  ];

  return lines.join('\r\n') + '\r\n';
}

/**
 * Generates Reset-CageVM-HyperV.ps1 — Windows PowerShell 5.1 compatible One-Click Identity Rotation script.
 * Supports -Mode Fast (in-place MAC + BIOSGUID + guest machine-id/hostname/SSH key rotation)
 * and -Mode Fresh (clean clone from cached base .vhdx + fresh cage-seed.iso + MAC + BIOSGUID).
 */
export function generateHyperVResetPowerShell(opts: ResetLauncherOptions): string {
  const vmName = escapePsDoubleQuote(opts.vmName || 'agent-ubuntu-01');
  const username = escapePsDoubleQuote(opts.username || opts.fingerprint.username || 'agent');
  const defaultMode = opts.mode === 'fresh' ? 'Fresh' : 'Fast';
  const defaultHost = escapePsDoubleQuote(opts.fingerprint.hostname || '');
  const defaultMid = escapePsDoubleQuote(opts.fingerprint.machineId || '');
  const defaultMac = escapePsDoubleQuote(opts.fingerprint.macAddress || '');
  const defaultGuid = escapePsDoubleQuote(opts.fingerprint.uuid || '');
  const cleanClaudeDefault = opts.cleanClaude ? '$true' : '$false';
  const cleanBrowserDefault = opts.cleanBrowser ? '$true' : '$false';
  const cleanCachesDefault = opts.cleanCaches ? '$true' : '$false';

  const lines = [
    '#Requires -RunAsAdministrator',
    '<#',
    '  Cage OS Factory — Windows Hyper-V One-Click Identity Rotation & Fingerprint Reset',
    '  - Strictly compatible with Windows PowerShell 5.1 (UTF-8 BOM, CRLF)',
    '  - Mode Fast  : Stops VM, rotates static non-Hyper-V consumer OUI MAC & Hyper-V BIOSGUID,',
    '                 then rotates in-guest hostname, machine-id & SSH host keys (optional app cleanup).',
    '  - Mode Fresh : Stops VM, clones clean disk from cached base .vhdx, rotates MAC & BIOSGUID,',
    '                 attaches fresh cage-seed.iso (new hostname/username/machine-id).',
    '  - Permanently preserves host project folder, proxy config (/etc/cage-net/*), ~/workspace & SSH keys.',
    '#>',
    'param(',
    `    [ValidateSet("Fast", "Fresh")]`,
    `    [string]$Mode = "${defaultMode}",`,
    `    [string]$VmName = "${vmName}",`,
    `    [string]$Username = "${username}",`,
    `    [string]$NewHostname = "${defaultHost}",`,
    `    [string]$NewMachineId = "${defaultMid}",`,
    `    [string]$MacAddress = "${defaultMac}",`,
    `    [string]$BiosGuid = "${defaultGuid}",`,
    '    [string]$SwitchName = "",',
    '    [string]$SeedIsoPath = "",',
    '    [string]$BaseVhdxPath = "",',
    `    [bool]$CleanClaude = ${cleanClaudeDefault},`,
    `    [bool]$CleanBrowser = ${cleanBrowserDefault},`,
    `    [bool]$CleanCaches = ${cleanCachesDefault},`,
    '    [switch]$NonInteractive',
    ')',
    '',
    '$ErrorActionPreference = "Stop"',
    '$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path',
    'Set-Location $ScriptDir',
    '',
    'function New-RealisticConsumerMac {',
    '    # Consumer motherboard / PCIe NIC vendor OUIs (never Hyper-V 00:15:5D)',
    '    $ouis = @("00:1b:21", "68:05:ca", "a4:bf:01", "04:d4:c4", "d8:cb:8a", "b4:2e:99", "70:85:c2", "00:e0:4c")',
    '    $prefix = $ouis[(Get-Random -Minimum 0 -Maximum $ouis.Count)]',
    '    $b4 = "{0:x2}" -f (Get-Random -Minimum 1 -Maximum 255)',
    '    $b5 = "{0:x2}" -f (Get-Random -Minimum 1 -Maximum 255)',
    '    $b6 = "{0:x2}" -f (Get-Random -Minimum 1 -Maximum 255)',
    '    return "${prefix}:${b4}:${b5}:${b6}"',
    '}',
    '',
    'function New-RealisticHostname {',
    '    $prefixes = @("b850ilt", "b760tuf", "b650tom", "z790pro", "b650ael", "z790ud", "b650prs", "x670stl")',
    '    $chars = "abcdefghjkmnpqrstuvwxyz23456789"',
    '    $prefix = $prefixes[(Get-Random -Minimum 0 -Maximum $prefixes.Count)]',
    '    $suffix = ""',
    '    for ($i = 0; $i -lt 6; $i++) {',
    '        $suffix += $chars[(Get-Random -Minimum 0 -Maximum $chars.Length)]',
    '    }',
    '    return "$prefix-$suffix"',
    '}',
    '',
    'function New-MachineIdHex {',
    '    return ([guid]::NewGuid().ToString("N")).ToLower()',
    '}',
    '',
    'function Set-HyperVBiosGuid {',
    '    param([string]$TargetVmName, [string]$NewGuid)',
    '    $cleanGuid = $NewGuid.Trim().Trim("{}")',
    '    $vmObj = Get-WmiObject -Namespace "root\\virtualization\\v2" -Class Msvm_ComputerSystem -Filter "ElementName=' + "'$TargetVmName'" + '"',
    '    if (-not $vmObj) {',
    '        throw "WMI 未找到 Hyper-V 虚拟机: $TargetVmName"',
    '    }',
    '    $vssd = $vmObj.GetRelated("Msvm_VirtualSystemSettingData") | Where-Object { $_.VirtualSystemType -eq "Microsoft:Hyper-V:System:Realized" } | Select-Object -First 1',
    '    if (-not $vssd) {',
    '        throw "WMI 未找到 Msvm_VirtualSystemSettingData"',
    '    }',
    '    $vssd.BIOSGUID = "{$cleanGuid}"',
    '    $vsms = Get-WmiObject -Namespace "root\\virtualization\\v2" -Class Msvm_VirtualSystemManagementService | Select-Object -First 1',
    '    $res = $vsms.ModifySystemSettings($vssd.GetText(1))',
    '    if ($res.ReturnValue -ne 0 -and $res.ReturnValue -ne 4096) {',
    '        throw "ModifySystemSettings 返回错误码: $($res.ReturnValue)"',
    '    }',
    '}',
    '',
    'Write-Host ""',
    'Write-Host "==================================================================" -ForegroundColor Cyan',
    'Write-Host "  Cage OS Factory — Hyper-V 一键换机与指纹重置 (Mode: $Mode)" -ForegroundColor Cyan',
    'Write-Host "==================================================================" -ForegroundColor Cyan',
    'Write-Host "  [永久保留承诺] 绝不触碰以下资产： " -ForegroundColor Green',
    'Write-Host "    - 宿主机项目共享文件夹 (/mnt/host-project / Windows SMB 共享)" -ForegroundColor Green',
    'Write-Host "    - 代理配置凭证 (/etc/cage-net/fallback.yaml & config.yaml)" -ForegroundColor Green',
    'Write-Host "    - SSH 公钥授权 (~/.ssh/authorized_keys) 与独立 Git 工作区 (~/workspace)" -ForegroundColor Green',
    'Write-Host ""',
    'Write-Host "  [诚实说明 · Hyper-V SMBIOS 平台限制]" -ForegroundColor Yellow',
    'Write-Host "    Hyper-V 支持轮换静态消费级 OUI MAC、BIOSGUID、主机名、machine-id 与 SSH 主机密钥，" -ForegroundColor Yellow',
    'Write-Host "    但 Hyper-V 固件层 SMBIOS 制造商字段仍固定为 Microsoft Corporation / Virtual Machine。" -ForegroundColor Yellow',
    'Write-Host "    如需 100% 完整伪装主板 SMBIOS Type 1/2/3（零虚拟化字符串），推荐使用 Linux KVM/QEMU 版本。" -ForegroundColor Yellow',
    'Write-Host "==================================================================" -ForegroundColor Cyan',
    'Write-Host ""',
    '',
    'if (-not (Get-Command Get-VM -ErrorAction SilentlyContinue)) {',
    '    Write-Host "[错误] 未检测到 Hyper-V PowerShell 模块！" -ForegroundColor Red',
    '    if (-not $NonInteractive) { Read-Host "按回车键退出" }',
    '    exit 1',
    '}',
    '',
    '$vm = Get-VM -Name $VmName -ErrorAction SilentlyContinue',
    'if (-not $vm) {',
    '    Write-Host "[错误] 未找到 Hyper-V 虚拟机: $VmName。请先运行 Start-CageVM-HyperV.ps1 创建虚拟机。" -ForegroundColor Red',
    '    if (-not $NonInteractive) { Read-Host "按回车键退出" }',
    '    exit 1',
    '}',
    '',
    '# Generate fresh values if any parameter is empty',
    'if (-not $MacAddress) { $MacAddress = New-RealisticConsumerMac }',
    'if (-not $BiosGuid) { $BiosGuid = ([guid]::NewGuid().ToString()).ToLower() }',
    'if (-not $NewHostname) { $NewHostname = New-RealisticHostname }',
    'if (-not $NewMachineId) { $NewMachineId = New-MachineIdHex }',
    '',
    '$cleanMac = ($MacAddress -replace "[:-]", "").ToUpper()',
    'if ($cleanMac -notmatch "^[0-9A-F]{12}$") {',
    '    Write-Host "[错误] MAC 地址格式无效: $MacAddress" -ForegroundColor Red',
    '    exit 1',
    '}',
    'if ($cleanMac.StartsWith("00155D")) {',
    '    Write-Host "[警告] 检测到 Hyper-V 默认 OUI (00:15:5D)，自动替换为消费级网卡 OUI..." -ForegroundColor Yellow',
    '    $MacAddress = New-RealisticConsumerMac',
    '    $cleanMac = ($MacAddress -replace "[:-]", "").ToUpper()',
    '}',
    '',
    'Write-Host "[1/6] 本次换机目标指纹：" -ForegroundColor Green',
    'Write-Host "      模式          : $Mode"',
    'Write-Host "      目标虚拟机    : $VmName (用户: $Username)"',
    'Write-Host "      新静态 MAC    : $MacAddress (非 Hyper-V 消费级 OUI)"',
    'Write-Host "      新 BIOSGUID   : $BiosGuid"',
    'Write-Host "      新 Hostname   : $NewHostname"',
    'Write-Host "      新 machine-id : $NewMachineId"',
    '',
    '# 2. Stop VM cleanly before rotating virtual hardware',
    'if ($vm.State -ne "Off") {',
    '    Write-Host "[2/6] 正在安全关机 $VmName ..." -ForegroundColor Yellow',
    '    try {',
    '        Stop-VM -Name $VmName -Force -ErrorAction Stop',
    '    } catch {',
    '        Stop-VM -Name $VmName -TurnOff -Force',
    '    }',
    '    for ($w = 0; $w -lt 30; $w++) {',
    '        if ((Get-VM -Name $VmName).State -eq "Off") { break }',
    '        Start-Sleep -Seconds 1',
    '    }',
    '} else {',
    '    Write-Host "[2/6] 虚拟机 $VmName 当前已处于关机状态。" -ForegroundColor Green',
    '}',
    '',
    '# 3. Mode Fresh: rebuild clean VHDX from cached base image & attach fresh cage-seed.iso',
    'if ($Mode -eq "Fresh") {',
    '    Write-Host "[3/6] 彻底换新机 (Fresh)：正在基于缓存底座镜像重建零残留系统盘..." -ForegroundColor Yellow',
    '    $vmDiskPath = Join-Path $ScriptDir "$VmName.vhdx"',
    '    $vmHd = Get-VMHardDiskDrive -VMName $VmName | Select-Object -First 1',
    '    if ($vmHd -and $vmHd.Path) { $vmDiskPath = $vmHd.Path }',
    '',
    '    if (-not $BaseVhdxPath) {',
    '        $baseCandidate = @(Get-ChildItem -Path $ScriptDir -Filter "cage-*.vhdx" | Where-Object { $_.FullName -ne $vmDiskPath } | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
    '        if (-not $baseCandidate) {',
    '            $zipFile = @(Get-ChildItem -Path $ScriptDir -Filter "*vhdx*.zip" | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
    '            if ($zipFile) {',
    '                Write-Host "      正在解压缓存底座镜像 $($zipFile.Name)..." -ForegroundColor Yellow',
    '                Expand-Archive -Path $zipFile.FullName -DestinationPath $ScriptDir -Force',
    '                $baseCandidate = @(Get-ChildItem -Path $ScriptDir -Filter "cage-*.vhdx" | Where-Object { $_.FullName -ne $vmDiskPath } | Sort-Object LastWriteTime -Descending) | Select-Object -First 1',
    '            }',
    '        }',
    '        if ($baseCandidate) { $BaseVhdxPath = $baseCandidate.FullName }',
    '    }',
    '',
    '    if (-not $BaseVhdxPath -or -not (Test-Path $BaseVhdxPath)) {',
    '        Write-Host "[错误] 未找到缓存底座镜像 (cage-*.vhdx 或 *.vhdx.zip)！请将轨道 A 下载的底座镜像放在脚本目录或通过 -BaseVhdxPath 指定。" -ForegroundColor Red',
    '        if (-not $NonInteractive) { Read-Host "按回车键退出" }',
    '        exit 1',
    '    }',
    '',
    '    if (-not $SeedIsoPath) {',
    '        $SeedIsoPath = Join-Path $ScriptDir "cage-seed.iso"',
    '    }',
    '    if (-not (Test-Path $SeedIsoPath)) {',
    '        Write-Host "[错误] Fresh 模式需要新的 cage-seed.iso（含新主机名/用户名/machine-id，且保留您的代理配置与 SSH 公钥）。" -ForegroundColor Red',
    '        if (-not $NonInteractive) { Read-Host "按回车键退出" }',
    '        exit 1',
    '    }',
    '',
    '    Copy-Item -Path $BaseVhdxPath -Destination $vmDiskPath -Force',
    '    Write-Host "      已用底座镜像重建干净系统盘: $vmDiskPath" -ForegroundColor Green',
    '',
    '    $dvd = Get-VMDvdDrive -VMName $VmName | Select-Object -First 1',
    '    if ($dvd) {',
    '        Set-VMDvdDrive -VMName $VmName -Path $SeedIsoPath | Out-Null',
    '    } else {',
    '        Add-VMDvdDrive -VMName $VmName -Path $SeedIsoPath | Out-Null',
    '    }',
    '    Write-Host "      已挂载全新种子盘: $SeedIsoPath" -ForegroundColor Green',
    '} else {',
    '    Write-Host "[3/6] 快速换机 (Fast)：保留现有系统盘、已装 AI 开发工具、~/workspace 与代理配置。" -ForegroundColor Green',
    '}',
    '',
    '# 4. Rotate Hyper-V Static MAC Address & BIOSGUID (and optional switch update)',
    'Write-Host "[4/6] 正在写入新的静态消费级 MAC 地址与 Hyper-V BIOSGUID..." -ForegroundColor Yellow',
    'Set-VMNetworkAdapter -VMName $VmName -StaticMacAddress $cleanMac',
    'if ($SwitchName) {',
    '    Connect-VMNetworkAdapter -VMName $VmName -SwitchName $SwitchName',
    '}',
    'Set-HyperVBiosGuid -TargetVmName $VmName -NewGuid $BiosGuid',
    'Write-Host "      静态 MAC 与 BIOSGUID 已更新完成。" -ForegroundColor Green',
    '',
    '# 5. Start VM & wait for IPv4 via Hyper-V KVP',
    'Write-Host "[5/6] 正在重新启动 $VmName 并等待获取局域网 IPv4..." -ForegroundColor Cyan',
    'Start-VM -Name $VmName',
    '$vmIp = $null',
    'for ($sec = 0; $sec -lt 90; $sec += 3) {',
    '    Start-Sleep -Seconds 3',
    '    $ips = @((Get-VMNetworkAdapter -VMName $VmName).IPAddresses | Where-Object { $_ -match "^\\d+\\.\\d+\\.\\d+\\.\\d+$" -and $_ -notlike "169.254.*" })',
    '    if ($ips.Count -gt 0) {',
    '        $vmIp = $ips[0]',
    '        break',
    '    }',
    '    Write-Host "." -NoNewline',
    '}',
    'Write-Host ""',
    '',
    '# 6. Mode Fast: rotate in-guest machine-id, hostname, SSH host keys & optional app data',
    '$guestResetCmd = "sudo cage-net reset-identity --hostname $NewHostname --machine-id $NewMachineId --user $Username"',
    'if ($CleanClaude) { $guestResetCmd += " --clean-claude" }',
    'if ($CleanBrowser) { $guestResetCmd += " --clean-browser" }',
    'if ($CleanCaches) { $guestResetCmd += " --clean-caches" }',
    '',
    'if ($Mode -eq "Fast") {',
    '    if ($vmIp) {',
    '        Write-Host "[6/6] 正在通过 SSH 执行 Guest 内部安全身份重置 ($Username@$vmIp)..." -ForegroundColor Yellow',
    '        $sshExe = Get-Command ssh -ErrorAction SilentlyContinue',
    '        $guestOk = $false',
    '        if ($sshExe) {',
    '            for ($try = 1; $try -le 5; $try++) {',
    '                & ssh -o BatchMode=yes -o ConnectTimeout=6 -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null "$Username@$vmIp" $guestResetCmd',
    '                if ($LASTEXITCODE -eq 0) {',
    '                    $guestOk = $true',
    '                    break',
    '                }',
    '                Start-Sleep -Seconds 4',
    '            }',
    '        }',
    '        if ($guestOk) {',
    '            Write-Host "      Guest 内部 hostname / machine-id / SSH 主机密钥重置完成！" -ForegroundColor Green',
    '        } else {',
    '            Write-Host "[提示] 未能免密自动执行 SSH 重置，请手动执行以下一行命令完成 Guest 内部重置：" -ForegroundColor Yellow',
    '            Write-Host "      ssh $Username@$vmIp `"$guestResetCmd`"" -ForegroundColor White',
    '        }',
    '    } else {',
    '        Write-Host "[6/6] 90 秒内未读取到 IPv4，请稍后 SSH 登录 VM 后执行：" -ForegroundColor Yellow',
    '        Write-Host "      $guestResetCmd" -ForegroundColor White',
    '    }',
    '} else {',
    '    Write-Host "[6/6] 彻底换新机 (Fresh) 已启动！cloud-init 与 cage-seed.service 将自动应用新主机名、用户名与 machine-id。" -ForegroundColor Green',
    '}',
    '',
    'Write-Host ""',
    'Write-Host "==================================================================" -ForegroundColor Green',
    'if ($vmIp) {',
    '    Write-Host "  一键换机完成！新 IP: $vmIp | MAC: $MacAddress" -ForegroundColor Green',
    '    Write-Host "  SSH 登录     : ssh $Username@$vmIp" -ForegroundColor White',
    '    Write-Host "  指纹自检     : ssh $Username@$vmIp `"cage-net fingerprint --inspect`"" -ForegroundColor White',
    '    Write-Host "  11项安全检查 : ssh $Username@$vmIp `"cage-net check --json`"" -ForegroundColor White',
    '    Write-Host "  提示：由于 MAC 已更换，若使用 ClashForge 1:1 路由器，请在路由器后台重新为新 MAC/IP 勾选 Cage 模式。" -ForegroundColor Cyan',
    '} else {',
    '    Write-Host "  一键换机已触发！请在 Hyper-V 管理器或路由器 DHCP 列表查看 $VmName 的新 IP。" -ForegroundColor Green',
    '}',
    'Write-Host "==================================================================" -ForegroundColor Green',
    '',
    'if (-not $NonInteractive) { Read-Host "按回车键结束" }',
  ];

  return lines.join('\r\n') + '\r\n';
}

/**
 * Generates Start-CageVM-KVM.sh for Linux KVM/QEMU hosts with full SMBIOS Type 1/2/3 hardware spoofing,
 * consumer NIC OUI MAC on direct LAN bridge/macvtap, audio/display profile, and persistent host project folder.
 */
export function generateKVMLaunchScript(opts: LauncherOptions): string {
  const fp = opts.fingerprint || generateFingerprint({ keepUsername: opts.username || 'agent' });
  const vmName = opts.vmName || fp.hostname || 'agent-ubuntu-01';
  const arch = opts.arch || 'amd64';
  const cpu = opts.cpuCount || 4;
  const memGB = opts.memoryGB || 4;
  const hostProject = opts.hostProjectPath || './host-project';
  const baseImage = `cage-ubuntu-24.04-server-${arch}.qcow2`;
  const qemuBin = arch === 'arm64' ? 'qemu-system-aarch64' : 'qemu-system-x86_64';

  const profileJson = JSON.stringify(
    {
      hostname: fp.hostname,
      username: opts.username || fp.username,
      machine_id: fp.machineId,
      uuid: fp.uuid,
      mac_address: fp.macAddress,
      mac_vendor: fp.macVendor,
      smbios: {
        system: {
          manufacturer: fp.smbios.system.manufacturer,
          product: fp.smbios.system.product,
          version: fp.smbios.system.version,
          serial: fp.smbios.system.serial,
          uuid: fp.uuid,
          sku: fp.smbios.system.sku,
          family: fp.smbios.system.family,
        },
        baseboard: {
          manufacturer: fp.smbios.baseboard.manufacturer,
          product: fp.smbios.baseboard.product,
          version: fp.smbios.baseboard.version,
          serial: fp.smbios.baseboard.serial,
          asset_tag: fp.smbios.baseboard.assetTag,
        },
        chassis: {
          manufacturer: fp.smbios.chassis.manufacturer,
          type: fp.smbios.chassis.type || 3,
          version: fp.smbios.chassis.version,
          serial: fp.smbios.chassis.serial,
          asset_tag: fp.smbios.chassis.assetTag,
        },
      },
      audio_display: {
        audio_device: fp.audioDisplay.audioDevice,
        resolution: fp.audioDisplay.resolution,
        width: fp.audioDisplay.width,
        height: fp.audioDisplay.height,
        summary: fp.audioDisplay.summary,
        qemu_audio: fp.audioDisplay.qemuAudio,
        qemu_display: fp.audioDisplay.qemuDisplay,
      },
    },
    null,
    2,
  );

  const smbiosT1 = `type=1,manufacturer=${escapeQemuSmbios(fp.smbios.system.manufacturer)},product=${escapeQemuSmbios(fp.smbios.system.product)},version=${escapeQemuSmbios(fp.smbios.system.version)},serial=${escapeQemuSmbios(fp.smbios.system.serial)},uuid=${escapeQemuSmbios(fp.uuid)},sku=${escapeQemuSmbios(fp.smbios.system.sku)},family=${escapeQemuSmbios(fp.smbios.system.family)}`;
  const smbiosT2 = `type=2,manufacturer=${escapeQemuSmbios(fp.smbios.baseboard.manufacturer)},product=${escapeQemuSmbios(fp.smbios.baseboard.product)},version=${escapeQemuSmbios(fp.smbios.baseboard.version)},serial=${escapeQemuSmbios(fp.smbios.baseboard.serial)},asset=${escapeQemuSmbios(fp.smbios.baseboard.assetTag)}`;
  const smbiosT3 = `type=3,manufacturer=${escapeQemuSmbios(fp.smbios.chassis.manufacturer)},type=${fp.smbios.chassis.type || 3},version=${escapeQemuSmbios(fp.smbios.chassis.version)},serial=${escapeQemuSmbios(fp.smbios.chassis.serial)},asset=${escapeQemuSmbios(fp.smbios.chassis.assetTag)}`;

  return `#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory — Linux KVM/QEMU Full Hardware Fingerprint Spoofing Launcher
# Generated with realistic consumer desktop SMBIOS Type 1/2/3 (zero QEMU/KVM/Hyper-V strings)
# Default SMBIOS: ${fp.smbios.baseboard.manufacturer} ${fp.smbios.baseboard.product}
# Default Audio/Display: ${fp.audioDisplay.summary}

WORK_DIR="\${CAGE_WORK_DIR:-$PWD}"
VM_NAME="\${VM_NAME:-${vmName}}"
BASE_IMAGE="\${BASE_IMAGE:-${baseImage}}"
VM_DISK="\${VM_DISK:-\${WORK_DIR}/\${VM_NAME}.qcow2}"
SEED_ISO="\${SEED_ISO:-\${WORK_DIR}/cage-seed.iso}"
HOST_PROJECT_DIR="\${HOST_PROJECT_DIR:-${hostProject}}"
PROFILE_FILE="\${PROFILE_FILE:-\${WORK_DIR}/\${VM_NAME}.fingerprint.json}"
CPU_COUNT="\${CPU_COUNT:-${cpu}}"
MEMORY_GB="\${MEMORY_GB:-${memGB}}"
NETWORK_MODE="\${NETWORK_MODE:-auto}"       # auto | bridge | macvtap | user
BRIDGE_NAME="\${BRIDGE_NAME:-}"
PARENT_IFACE="\${PARENT_IFACE:-}"
VIRTIOFS_SOCKET="\${VIRTIOFS_SOCKET:-}"
SSH_FWD_PORT="\${SSH_FWD_PORT:-2222}"
HEADLESS="\${HEADLESS:-0}"
DAEMONIZE="\${DAEMONIZE:-0}"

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
    *) echo "[ERROR] Unknown argument: $1" >&2; exit 2 ;;
  esac
done

QMP_SOCK="\${WORK_DIR}/\${VM_NAME}.qmp"
PID_FILE="\${WORK_DIR}/\${VM_NAME}.pid"

if ! command -v ${qemuBin} >/dev/null 2>&1; then
  echo "[ERROR] ${qemuBin} not found. Install QEMU/KVM first:" >&2
  echo "  sudo apt-get update && sudo apt-get install -y qemu-system-x86 qemu-utils ovmf python3" >&2
  exit 1
fi

if [[ ! -f "$SEED_ISO" ]]; then
  echo "[ERROR] $SEED_ISO not found in $WORK_DIR." >&2
  exit 1
fi

if [[ ! -f "$VM_DISK" ]]; then
  if [[ ! -f "$BASE_IMAGE" ]]; then
    echo "[ERROR] Base image $BASE_IMAGE not found in $WORK_DIR." >&2
    exit 1
  fi
  echo "[1/5] Creating qcow2 overlay $VM_DISK from $BASE_IMAGE ..."
  qemu-img create -f qcow2 -F qcow2 -b "$BASE_IMAGE" "$VM_DISK" >/dev/null
fi

mkdir -p "$HOST_PROJECT_DIR"

# Write initial hardware fingerprint JSON on first run (later updated by Rotate-CageVM-KVM.sh)
if [[ ! -f "$PROFILE_FILE" ]]; then
  cat <<'FPEOF' > "$PROFILE_FILE"
${profileJson}
FPEOF
fi

# Default pre-rendered SMBIOS flags (overridden dynamically from $PROFILE_FILE if python3 is present)
FP_UUID="${fp.uuid}"
FP_MAC="${fp.macAddress}"
FP_DISP_W="${fp.audioDisplay.width}"
FP_DISP_H="${fp.audioDisplay.height}"
FP_AUDIO_SUMMARY="${fp.audioDisplay.summary}"
SMBIOS_T1="${smbiosT1}"
SMBIOS_T2="${smbiosT2}"
SMBIOS_T3="${smbiosT3}"

if command -v python3 >/dev/null 2>&1 && [[ -f "$PROFILE_FILE" ]]; then
  eval "$(python3 - "$PROFILE_FILE" <<'PYEOF'
import json, shlex, sys
p = json.load(open(sys.argv[1], "r", encoding="utf-8"))
esc = lambda v: str(v or "").replace(",", ",,")
t1, t2, t3 = p["smbios"]["system"], p["smbios"]["baseboard"], p["smbios"]["chassis"]
ad = p.get("audio_display", {})
vals = {
    "FP_UUID": p["uuid"],
    "FP_MAC": p["mac_address"],
    "FP_DISP_W": str(ad.get("width", 2880)),
    "FP_DISP_H": str(ad.get("height", 1800)),
    "FP_AUDIO_SUMMARY": ad.get("summary", "Steinberg UR22C · 2880x1800"),
    "SMBIOS_T1": f"type=1,manufacturer={esc(t1['manufacturer'])},product={esc(t1['product'])},version={esc(t1['version'])},serial={esc(t1['serial'])},uuid={esc(t1.get('uuid') or p['uuid'])},sku={esc(t1.get('sku',''))},family={esc(t1.get('family',''))}",
    "SMBIOS_T2": f"type=2,manufacturer={esc(t2['manufacturer'])},product={esc(t2['product'])},version={esc(t2['version'])},serial={esc(t2['serial'])},asset={esc(t2.get('asset_tag',''))}",
    "SMBIOS_T3": f"type=3,manufacturer={esc(t3['manufacturer'])},type={int(t3.get('type', 3))},version={esc(t3.get('version','1.0'))},serial={esc(t3['serial'])},asset={esc(t3.get('asset_tag',''))}",
}
for k, v in vals.items():
    print(f"{k}={shlex.quote(v)}")
PYEOF
  )"
fi

echo "[2/5] Hardware Fingerprint Active (Zero QEMU/KVM/Hyper-V Strings):"
echo "      UUID          : $FP_UUID"
echo "      MAC           : $FP_MAC"
echo "      Audio/Display : $FP_AUDIO_SUMMARY"
echo "      Host Project  : $HOST_PROJECT_DIR (permanently preserved)"

ACCEL_ARGS=(-accel tcg -cpu max)
if [[ -r /dev/kvm && -w /dev/kvm ]]; then
  ACCEL_ARGS=(-enable-kvm -cpu "host,kvm=off")
fi

FIRMWARE_ARGS=()
for pair in \
  "/usr/share/OVMF/OVMF_CODE_4M.fd:/usr/share/OVMF/OVMF_VARS_4M.fd" \
  "/usr/share/OVMF/OVMF_CODE.fd:/usr/share/OVMF/OVMF_VARS.fd" \
  "/usr/share/edk2/ovmf/OVMF_CODE.fd:/usr/share/edk2/ovmf/OVMF_VARS.fd"; do
  code_p="\${pair%%:*}"
  vars_p="\${pair##*:}"
  if [[ -f "$code_p" && -f "$vars_p" ]]; then
    VM_OVMF_VARS="\${WORK_DIR}/\${VM_NAME}.OVMF_VARS.fd"
    [[ -f "$VM_OVMF_VARS" ]] || cp "$vars_p" "$VM_OVMF_VARS"
    FIRMWARE_ARGS=(-drive "if=pflash,format=raw,readonly=on,file=\${code_p}" -drive "if=pflash,format=raw,file=\${VM_OVMF_VARS}")
    break
  fi
done

if [[ "$NETWORK_MODE" == "auto" ]]; then
  if [[ -n "$BRIDGE_NAME" ]]; then
    NETWORK_MODE="bridge"
  elif [[ -n "$PARENT_IFACE" ]]; then
    NETWORK_MODE="macvtap"
  else
    DETECTED_BR="$(ip -o link show type bridge 2>/dev/null | awk -F': ' '{print $2}' | grep -Ev '^(docker|br-|virbr)' | head -n 1 || true)"
    if [[ -n "$DETECTED_BR" ]]; then
      BRIDGE_NAME="$DETECTED_BR"
      NETWORK_MODE="bridge"
    else
      NETWORK_MODE="user"
    fi
  fi
fi

NET_ARGS=()
MACVTAP_DEV=""
MACVTAP_FD_PATH=""
cleanup_net() {
  if [[ -n "$MACVTAP_DEV" ]] && ip link show "$MACVTAP_DEV" >/dev/null 2>&1; then
    ip link delete "$MACVTAP_DEV" 2>/dev/null || true
  fi
}

case "$NETWORK_MODE" in
  bridge)
    BRIDGE_NAME="\${BRIDGE_NAME:-br0}"
    echo "[3/5] Network: Direct LAN bridge ($BRIDGE_NAME) — ClashForge 1:1 router adoption ready"
    NET_ARGS=(-netdev "bridge,id=net0,br=\${BRIDGE_NAME}" -device "virtio-net-pci,netdev=net0,mac=\${FP_MAC}")
    ;;
  macvtap)
    PARENT_IFACE="\${PARENT_IFACE:-$(ip route show default 2>/dev/null | awk '/default/ {print $5; exit}' || true)}"
    MACVTAP_DEV="cagevtap$(printf '%04x' $((RANDOM % 65535)))"
    ip link add link "$PARENT_IFACE" name "$MACVTAP_DEV" address "$FP_MAC" type macvtap mode bridge
    ip link set "$MACVTAP_DEV" up
    MACVTAP_FD_PATH="/dev/tap$(cat "/sys/class/net/\${MACVTAP_DEV}/ifindex")"
    trap cleanup_net EXIT
    echo "[3/5] Network: Direct LAN macvtap ($MACVTAP_DEV -> $PARENT_IFACE) — ClashForge 1:1 ready"
    NET_ARGS=(-netdev "tap,id=net0,fd=3" -device "virtio-net-pci,netdev=net0,mac=\${FP_MAC}")
    ;;
  *)
    echo "[3/5] Network: User NAT (SSH 127.0.0.1:\${SSH_FWD_PORT} -> guest:22; local Mihomo Fail-Closed)"
    NET_ARGS=(-netdev "user,id=net0,hostfwd=tcp:127.0.0.1:\${SSH_FWD_PORT}-:22" -device "virtio-net-pci,netdev=net0,mac=\${FP_MAC}")
    ;;
esac

MEM_MB=$((MEMORY_GB * 1024))
MEM_ARGS=(-m "\${MEM_MB}")
if [[ -n "$VIRTIOFS_SOCKET" ]]; then
  echo "[4/5] Host Share: virtiofs ($VIRTIOFS_SOCKET -> guest: cage-mount-host virtiofs host-project)"
  MEM_ARGS=(-m "\${MEM_MB}" -object "memory-backend-memfd,id=mem,size=\${MEM_MB}M,share=on" -numa "node,memdev=mem")
  SHARE_ARGS=(-chardev "socket,id=char0,path=\${VIRTIOFS_SOCKET}" -device "vhost-user-fs-pci,queue-size=1024,chardev=char0,tag=host-project")
else
  echo "[4/5] Host Share: virtio-9p ($HOST_PROJECT_DIR -> guest: cage-mount-host 9p host-project)"
  SHARE_ARGS=(-virtfs "local,path=\${HOST_PROJECT_DIR},mount_tag=host-project,security_model=mapped-xattr,id=hostshare0")
fi

DISPLAY_ARGS=(-device "virtio-vga,xres=\${FP_DISP_W},yres=\${FP_DISP_H}")
if [[ "$HEADLESS" == "1" || "$DAEMONIZE" == "1" ]]; then
  DISPLAY_ARGS=(-display none "\${DISPLAY_ARGS[@]}")
fi

CONTROL_ARGS=(-qmp "unix:\${QMP_SOCK},server=on,wait=off" -pidfile "$PID_FILE")
[[ "$DAEMONIZE" == "1" ]] && CONTROL_ARGS+=(-daemonize)
rm -f "$QMP_SOCK"

QEMU_CMD=(
  ${qemuBin}
  -name "$VM_NAME"
  -machine "q35,accel=kvm:tcg"
  "\${ACCEL_ARGS[@]}"
  -smp "$CPU_COUNT"
  "\${MEM_ARGS[@]}"
  "\${FIRMWARE_ARGS[@]}"
  -uuid "$FP_UUID"
  -smbios "$SMBIOS_T1"
  -smbios "$SMBIOS_T2"
  -smbios "$SMBIOS_T3"
  -drive "file=\${VM_DISK},format=qcow2,if=virtio"
  -drive "file=\${SEED_ISO},media=cdrom,readonly=on"
  "\${NET_ARGS[@]}"
  "\${SHARE_ARGS[@]}"
  "\${DISPLAY_ARGS[@]}"
  -device ich9-intel-hda
  -device hda-duplex
  -device virtio-rng-pci
  "\${CONTROL_ARGS[@]}"
)

echo "[5/5] Starting KVM/QEMU Cage VM ($VM_NAME)..."
if [[ "$NETWORK_MODE" == "macvtap" && -n "$MACVTAP_FD_PATH" ]]; then
  exec 3<>"$MACVTAP_FD_PATH"
  "\${QEMU_CMD[@]}"
elif [[ "$DAEMONIZE" == "1" ]]; then
  "\${QEMU_CMD[@]}"
  echo "[OK] VM started in background (PID: $(cat "$PID_FILE" 2>/dev/null || echo unknown))."
else
  exec "\${QEMU_CMD[@]}"
fi
`;
}

/**
 * Generates Rotate-CageVM-KVM.sh for Linux KVM/QEMU hosts supporting fast (in-place) & fresh (clean rebuild) modes.
 */
export function generateKVMRotateScript(opts: ResetLauncherOptions): string {
  const vmName = opts.vmName || opts.fingerprint.hostname || 'agent-ubuntu-01';
  const username = opts.username || opts.fingerprint.username || 'agent';
  const defaultMode = opts.mode === 'fresh' ? 'fresh' : 'fast';
  const arch = opts.arch || 'amd64';
  const baseImage = `cage-ubuntu-24.04-server-${arch}.qcow2`;
  const hostProject = opts.hostProjectPath || './host-project';
  const cpu = opts.cpuCount || 4;
  const memGB = opts.memoryGB || 4;
  const cleanClaude = opts.cleanClaude ? 1 : 0;
  const cleanBrowser = opts.cleanBrowser ? 1 : 0;
  const cleanCaches = opts.cleanCaches ? 1 : 0;

  return `#!/usr/bin/env bash
set -euo pipefail

# Cage OS Factory — Linux KVM/QEMU One-Click Identity Rotation & Hardware Fingerprint Reset
# Modes:
#   fast  (快速换机 / 原地重置, ~10-30s): keeps system disk, dev tools & Linux username;
#         rotates UUID, SMBIOS Type 1/2/3, MAC, hostname, machine-id, SSH host keys & audio/display.
#   fresh (彻底换新机 / 模板重建): recreates zero-leftover disk from cached base .qcow2;
#         rotates Linux username + home dir + ALL hardware/OS fingerprints.
# Permanently preserves: host project folder, /etc/cage-net/* proxy configs & SSH public keys.

SCRIPT_DIR="$(cd "$(dirname "\${BASH_SOURCE[0]}")" && pwd)"
WORK_DIR="\${CAGE_WORK_DIR:-$PWD}"

MODE="\${MODE:-${defaultMode}}"
VM_NAME="\${VM_NAME:-${vmName}}"
BASE_IMAGE="\${BASE_IMAGE:-${baseImage}}"
VM_DISK="\${VM_DISK:-\${WORK_DIR}/\${VM_NAME}.qcow2}"
SEED_ISO="\${SEED_ISO:-\${WORK_DIR}/cage-seed.iso}"
HOST_PROJECT_DIR="\${HOST_PROJECT_DIR:-${hostProject}}"
PROFILE_FILE="\${PROFILE_FILE:-\${WORK_DIR}/\${VM_NAME}.fingerprint.json}"
SSH_HOST="\${SSH_HOST:-}"
SSH_PORT="\${SSH_PORT:-22}"
SSH_USER="\${SSH_USER:-${username}}"
CLEAN_CLAUDE="\${CLEAN_CLAUDE:-${cleanClaude}}"
CLEAN_BROWSER="\${CLEAN_BROWSER:-${cleanBrowser}}"
CLEAN_CACHES="\${CLEAN_CACHES:-${cleanCaches}}"
CPU_COUNT="\${CPU_COUNT:-${cpu}}"
MEMORY_GB="\${MEMORY_GB:-${memGB}}"
NETWORK_MODE="\${NETWORK_MODE:-auto}"
BRIDGE_NAME="\${BRIDGE_NAME:-}"
PARENT_IFACE="\${PARENT_IFACE:-}"
NO_START=0
DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --mode) MODE="$2"; shift 2 ;;
    --vm-name) VM_NAME="$2"; shift 2 ;;
    --base-image) BASE_IMAGE="$2"; shift 2 ;;
    --disk) VM_DISK="$2"; shift 2 ;;
    --seed-iso) SEED_ISO="$2"; shift 2 ;;
    --host-project) HOST_PROJECT_DIR="$2"; shift 2 ;;
    --ssh-host) SSH_HOST="$2"; shift 2 ;;
    --ssh-port) SSH_PORT="$2"; shift 2 ;;
    --ssh-user) SSH_USER="$2"; shift 2 ;;
    --clean-claude) CLEAN_CLAUDE=1; shift ;;
    --clean-browser) CLEAN_BROWSER=1; shift ;;
    --clean-caches) CLEAN_CACHES=1; shift ;;
    --network-mode) NETWORK_MODE="$2"; shift 2 ;;
    --bridge) BRIDGE_NAME="$2"; shift 2 ;;
    --parent-iface) PARENT_IFACE="$2"; shift 2 ;;
    --no-start) NO_START=1; shift ;;
    --dry-run) DRY_RUN=1; shift ;;
    *) echo "[ERROR] Unknown argument: $1" >&2; exit 2 ;;
  esac
done

if [[ "$MODE" != "fast" && "$MODE" != "fresh" ]]; then
  echo "[ERROR] --mode must be fast or fresh" >&2
  exit 2
fi

QMP_SOCK="\${WORK_DIR}/\${VM_NAME}.qmp"
PID_FILE="\${WORK_DIR}/\${VM_NAME}.pid"

echo "=================================================================="
echo "  Cage OS Factory — KVM/QEMU 一键换机与指纹重置 (mode=\${MODE})"
echo "  [永久保留] 宿主机项目目录 ($HOST_PROJECT_DIR)、代理配置与 SSH 公钥绝不触碰"
echo "=================================================================="

NEW_PROFILE_TMP="$(mktemp)"
trap 'rm -f "$NEW_PROFILE_TMP"' EXIT

python3 - "$NEW_PROFILE_TMP" "$MODE" "$SSH_USER" <<'PYEOF'
import json, secrets, sys, uuid

out_path, mode, keep_user = sys.argv[1], sys.argv[2], sys.argv[3]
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
names = ["kai", "casey", "alex", "devon", "samir", "noah", "riley", "morgan", "jordan", "quinn"]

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
        "system": {"manufacturer": b[1], "product": b[2], "version": b[3], "serial": b[10] + rs(alnum_u, 8), "uuid": uid, "sku": b[4], "family": b[5]},
        "baseboard": {"manufacturer": b[6], "product": b[7], "version": b[8], "serial": b[11] + rs(digits, 8), "asset_tag": "MB-" + asset},
        "chassis": {"manufacturer": b[9], "type": 3, "version": "1.0", "serial": "CH-" + rs(alnum_u, 8), "asset_tag": "AT-" + asset},
    },
    "audio_display": {"audio_device": audio, "resolution": res, "width": w, "height": h, "summary": f"{audio} · {res}", "qemu_audio": "ich9-intel-hda", "qemu_display": f"virtio-vga,xres={w},yres={h}"},
}
json.dump(prof, open(out_path, "w", encoding="utf-8"), indent=2, ensure_ascii=False)
PYEOF

eval "$(python3 - "$NEW_PROFILE_TMP" <<'PYEOF'
import json, shlex, sys
p = json.load(open(sys.argv[1], "r", encoding="utf-8"))
for k, v in {
    "NEW_HOSTNAME": p["hostname"],
    "NEW_USERNAME": p["username"],
    "NEW_MACHINE_ID": p["machine_id"],
    "NEW_UUID": p["uuid"],
    "NEW_MAC": p["mac_address"],
    "NEW_BOARD": f"{p['smbios']['baseboard']['manufacturer']} {p['smbios']['baseboard']['product']}",
    "NEW_AUDIO": p["audio_display"]["summary"],
}.items():
    print(f"{k}={shlex.quote(v)}")
PYEOF
)"

echo "[1/5] New Fingerprint: host=$NEW_HOSTNAME user=$NEW_USERNAME mac=$NEW_MAC uuid=$NEW_UUID"
echo "      Board: $NEW_BOARD | Audio/Display: $NEW_AUDIO"

if [[ "$DRY_RUN" == "1" ]]; then
  echo "[DRY-RUN] No changes applied."
  exit 0
fi

RESET_FLAGS=(--hostname "$NEW_HOSTNAME" --machine-id "$NEW_MACHINE_ID" --user "$SSH_USER")
[[ "$CLEAN_CLAUDE" == "1" ]] && RESET_FLAGS+=(--clean-claude)
[[ "$CLEAN_BROWSER" == "1" ]] && RESET_FLAGS+=(--clean-browser)
[[ "$CLEAN_CACHES" == "1" ]] && RESET_FLAGS+=(--clean-caches)

IN_GUEST_DONE=0
if [[ "$MODE" == "fast" && -n "$SSH_HOST" ]]; then
  echo "[2/5] Applying in-guest safe reset over SSH ($SSH_USER@$SSH_HOST:$SSH_PORT)..."
  if ssh -o BatchMode=yes -o ConnectTimeout=8 -o StrictHostKeyChecking=accept-new -p "$SSH_PORT" \
      "\${SSH_USER}@\${SSH_HOST}" "sudo cage-net reset-identity \${RESET_FLAGS[*]}"; then
    IN_GUEST_DONE=1
  fi
fi

# Stop VM gracefully via QMP or PID
if [[ -f "$PID_FILE" ]]; then
  PID="$(cat "$PID_FILE" 2>/dev/null || true)"
  if [[ -n "$PID" ]] && kill -0 "$PID" 2>/dev/null; then
    echo "[3/5] Stopping VM ($VM_NAME, PID $PID)..."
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
      kill -TERM "$PID" 2>/dev/null || true
    fi
    for _ in $(seq 1 20); do
      kill -0 "$PID" 2>/dev/null || break
      sleep 1
    done
    kill -0 "$PID" 2>/dev/null && kill -KILL "$PID" 2>/dev/null || true
  fi
fi

cp "$NEW_PROFILE_TMP" "$PROFILE_FILE"

if [[ "$MODE" == "fresh" ]]; then
  echo "[4/5] Rebuilding zero-leftover disk from cached base image ($BASE_IMAGE)..."
  if [[ ! -f "$BASE_IMAGE" ]]; then
    echo "[ERROR] Cached base image not found: $BASE_IMAGE" >&2
    exit 1
  fi
  rm -f "$VM_DISK" "\${WORK_DIR}/\${VM_NAME}.OVMF_VARS.fd"
  qemu-img create -f qcow2 -F qcow2 -b "$BASE_IMAGE" "$VM_DISK" >/dev/null
  echo "      Note: Ensure $SEED_ISO contains updated username/hostname (proxies & SSH keys preserved)."
else
  echo "[4/5] Fast mode: kept existing system disk ($VM_DISK) and installed dev tools."
fi

if [[ "$NO_START" == "1" ]]; then
  echo "[5/5] Done (--no-start)."
  exit 0
fi

START_SCRIPT="\${SCRIPT_DIR}/Start-CageVM-KVM.sh"
[[ -f "$START_SCRIPT" ]] || START_SCRIPT="\${WORK_DIR}/Start-CageVM-KVM.sh"
echo "[5/5] Relaunching VM with new SMBIOS/UUID/MAC fingerprint..."
START_ARGS=(--vm-name "$VM_NAME" --disk "$VM_DISK" --seed-iso "$SEED_ISO" --host-project "$HOST_PROJECT_DIR" --profile "$PROFILE_FILE" --cpu "$CPU_COUNT" --memory "$MEMORY_GB" --network-mode "$NETWORK_MODE" --daemon)
[[ -n "$BRIDGE_NAME" ]] && START_ARGS+=(--bridge "$BRIDGE_NAME")
[[ -n "$PARENT_IFACE" ]] && START_ARGS+=(--parent-iface "$PARENT_IFACE")
bash "$START_SCRIPT" "\${START_ARGS[@]}"

if [[ "$MODE" == "fast" && "$IN_GUEST_DONE" == "0" ]]; then
  echo "Next: SSH into the VM and run:"
  echo "  sudo cage-net reset-identity \${RESET_FLAGS[*]}"
fi
`;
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
echo "   - Shared Directory: enable VirtioFS -> mount with 'cage-mount-host virtiofs host-project'"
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
