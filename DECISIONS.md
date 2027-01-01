# 架构与工程决策记录（DECISIONS.md）

本文档记录 `cage-os-factory` 在架构设计、系统安全、镜像构建与纯前端实现过程中自主做出的关键决策及其原因。

---

## 1. 双轨解耦零隐私外传架构（方案 ①）

- **决策**：将「底座镜像编译（轨道 A · GitHub Actions）」与「个人敏感配置注入（轨道 B · 纯前端生成 `cage-seed.iso`）」彻底解耦。
- **原因**：
  - 用户的代理节点凭证（`anytls`/`vless`/`trojan` 密码/UUID）、SSH 公钥、内网习惯属于高敏信息，绝不能通过 `workflow_dispatch` 传给 GitHub Actions 或写入公共 Release。
  - 轨道 A 仅接收公开非敏感参数（OS / 架构 / 虚拟化格式 / AI 套件清单），相同组合通过 `release-manifest.json` 内的 `tools_hash` 自动命中缓存秒下。
  - 轨道 B 在浏览器内存用纯 TypeScript 合成标准 ISO-9660 种子盘（卷标 `CIDATA`），0.1 秒完成且零网络上传；首次开机后由 `cage-seed.service` 落盘 `/etc/cage-net/fallback.yaml` 并强制 `chown root:root && chmod 0600`，普通 Agent 用户无法读取原始代理凭证。

---

## 2. Ubuntu 24.04 镜像无嵌套虚拟化构建方案（`losetup -fP` + `chroot`）

- **决策**：在 GitHub Actions `ubuntu-latest` Runner 上采用 `qemu-img convert -O raw` → `losetup -fP` 动态按卷标（`cloudimg-rootfs` / `BOOT` / `UEFI`）挂载 → `chroot` 定制（`arm64` 借助 `qemu-user-static`），而非 `qemu-nbd` 或 `libguestfs/virt-customize`。
- **原因**：
  - GitHub 托管的 Azure Linux Runner 不支持嵌套虚拟化（无 `/dev/kvm`），`libguestfs` 在无 KVM 下极慢且易因内核权限失败；部分 Azure 内核镜像也未预编 `nbd` 内核模块导致 `modprobe nbd` 报错。
  - `losetup -fP` 在所有标准 Linux Runner 上 100% 原生可用、速度极快，且通过 `blkid -t LABEL=...` 动态识别分区，完全规避 Ubuntu 24.04 cloudimg 新增独立 `/boot`（分区 16）带来的硬编码分区号问题。
  - 输出前统一 `qemu-img resize` 到 `16G`（严格 1 MiB 对齐），确保转换出的动态 VHDX 在 **Windows Hyper-V Generation 2** 下原生兼容；配合 `zip -1` 打包为 `.vhdx.zip` 将下载体积压缩约 60%，并在 `Start-CageVM-HyperV.ps1` 中自动解压。

---

## 3. Fail-Closed 物理防泄漏与零双层 Mihomo 套娃（方案 A 行为探测）

- **决策**：
  1. **开机零泄漏窗口**：新增 `cage-boot-lock.service`（`Before=network-pre.target`，`WantedBy=sysinit.target`），在网卡 UP 之前即加载静态 Fail-Closed `nftables` 表（`table inet cage_egress`，`policy drop`），仅放行 `lo`、DHCP 和已建立的宿主机入站 SSH。
  2. **上游 ClashForge 1:1 协同采用纯行为探测（不访问路由器 7777 API）**：在 `auto` 模式下，`cage-netd` 验证默认网关可达、53 端口解析正常、主动探测 `192.168.10.1:7777` 被拦截、公网 UDP/443 QUIC 与 IPv6 被拦截、且出口 IP 非直连/非受限地区。全过时**彻底停止本地 Mihomo 和本地 DoH**，由 ClashForge 1:1 接管；每 90 秒租约复检，任何失败或离家换网立即关闸并自动拉起本地兜底 Mihomo + 隧道 DoH。
  3. **本地兜底进程 UID 隔离**：镜像内创建专用无登录系统用户 `cage-proxy`，本地 Mihomo 以 `cage-proxy` 身份运行，`nftables` 仅允许 `meta skuid "cage-proxy"` 直连外部代理服务器，其他所有公网 TCP 经 `nat_output` 透明重定向至 Mihomo `redir-port`（7892），并由内置 RFC 8484 DoH 转发器（监听 `127.0.0.1:53`）严格经本地代理请求 `1.1.1.1` / `8.8.8.8` DoH，彻底杜绝直连和 DNS 泄漏；生成的 Mihomo 配置中严格**零 `DIRECT` 规则**（`MATCH,CAGE-PROXY`）。

---

## 4. 出口身份与地区用户习惯自动对齐（Exit Identity Sync）

- **决策**：将 `internal/identity` 纳入 `EgressGate` 开闸前必检项与 11 项安全自检报告（`cage-net check --json`）。
- **原因**：
  - AI Agent 访问海外开发服务/网页时，系统时区与地区格式（日期、货币、度量衡、纸张、数字格式）若与出口 IP 明显冲突，易触发风控或导致日志/工具行为异常。
  - 通过多源 GeoIP（`ipinfo.io` → `ipapi.co` → `ip-api.com` 容错切换）获取实际出口国家与 IANA 时区，同时在镜像构建期预生成常用 UTF-8 Locale，支持两种策略：
    - `en_US_exit_locale`（默认推荐）：时区与 `LC_TIME`/`LC_MONETARY`/`LC_MEASUREMENT`/`LC_PAPER`/`LC_NUMERIC` 跟随出口国家，而 `LANG`/`LC_MESSAGES` 保持 `en_US.UTF-8` 便于开发者阅读终端报错；
    - `follow_exit_full`：系统语言与全部地区习惯 100% 跟随出口国家。

---

## 5. 纯前端同时内置 Rock Ridge + Joliet 的 ISO-9660 生成器

- **决策**：在 `web/src/lib/iso9660.ts` 中手写零外部依赖的 ISO-9660 生成器，同时写入 Primary Volume Descriptor（含 Rock Ridge `SP`/`ER`/`PX`/`NM` 扩展）与 Supplementary Volume Descriptor（Joliet UCS-2BE Level 3 `%/E`），卷标严格为 `CIDATA`。
- **原因**：
  - 仅支持 8.3 大写文件名的简易 ISO 生成器会导致 Linux `cloud-init` 无法识别小写的 `meta-data`、`user-data` 和长文件名 `cage-config.yaml`。
  - 同时生成 Rock Ridge（Linux 内核 `iso9660` 优先识别）和 Joliet（Windows/macOS 优先识别），可确保 `cage-seed.iso` 在 Hyper-V / VMware / UTM 的 Ubuntu 24.04 内以及 Windows 资源管理器中都能 100% 精确还原 `meta-data`、`user-data`、`cage-config.yaml`，并通过 Vitest 二进制解析单元测试严格验证。

---

## 6. Hyper-V 一键体验与 AI 套件处理细节

- **Hyper-V Generation 2 + KVP IP 自动检测**：
  - Ubuntu 24.04 官方 Cloud Image 为标准 UEFI/GPT 镜像，在 Hyper-V Generation 2 中关闭 Secure Boot（`Set-VMFirmware -EnableSecureBoot Off`）可保证零摩擦秒启。
  - 镜像内预装 Hyper-V 云工具（`linux-cloud-tools-common` / `hyperv-daemons`），使宿主机 PowerShell 通过 `Get-VMNetworkAdapter` 自动读取 VM 局域网 IP 并直接打印可复制的 `ssh` 命令；PowerShell 脚本下载时自动附带 UTF-8 BOM + CRLF，兼容 Windows PowerShell 5.1 中文输出。
  - 启动脚本优先自动选中 **External（外部）虚拟交换机**，确保 VM 直接获取局域网独立 IP 并由 ClashForge 1:1 接管；若尚无外部交换机则支持一键引导创建或回退至 Default Switch（自动切入本地兜底代理）。
- **Antigravity CLI 优雅处理**：
  - 因公开无鉴权 Linux Runner 环境中无法直接拉取需要 Google 账号鉴权的私有安装包，镜像内预置 `/usr/local/bin/antigravity-install` 引导命令，同时直接预装最新可用的 `@anthropic-ai/claude-code`、`@openai/codex`、`gh`、`node` (22 LTS)、`python3` + `uv`、`tmux`、`ripgrep`，确保 GitHub Actions 构建 100% 稳定可重复。
- **Windows 11 路线图配方**：
  - 在网页 Step 1 提供可直接展开预览并下载的 `autounattend.xml` 模板，让用户提前体验多 OS 扩展能力，同时将当前完整闭环聚焦在 Ubuntu Server 24.04 LTS。

---

## 7. 动态默认网关行为探测与本地 `ClashForge-LAN` 双机实验室适配

- **决策**：
  1. **彻底移除硬编码网关 `192.168.10.1`，改为全动态默认 IPv4 网关探测**：
     - 将 `config.yaml` / `cage-config.yaml` 的 `mgmt_probe_target` 默认值改为 `"auto"`，并新增 `mgmt_probe_ports`（默认 `[7777, 22, 80]`）。
     - `cage-netd` 运行时通过 `/proc/net/route` 动态解析最低 Metric 的有效默认 IPv4 网关（如本地 Hyper-V 虚拟路由器实验室的 `192.168.77.1`，或真实家庭路由器的 `192.168.10.1`），在 `nftables` 出站规则与行为自检（含 11 项自检第 9 项 `mgmt_plane_isolated`）中统一对 `<默认网关>:{7777, 22, 80}` 施加并验证阻断隔离；只要任一管理端口可直连即判定上游不健康或 Fail-Closed。
     - 当上游 `192.168.77.1` ClashForge 虚拟路由器开启 Cage 模式时，`auto` 模式可 100% 通过全部 11 项安全自检并自动关闭本地 Mihomo/DoH 切换为 `upstream` 模式。
  2. **`Start-CageVM-HyperV.ps1` 优先发现 `ClashForge-LAN` 实验室交换机**：
     - 扫描本机 Hyper-V 虚拟交换机时，优先检测是否存在 `ClashForge-LAN`，若存在则排在第一位并默认/高亮推荐为 `[推荐：本地 ClashForge 虚拟路由器实验室]`；同时完整保留所有 External 外部交换机选项（用于直连真实家庭路由器）以及 `-SwitchName` 命令行参数直传，并对已存在 VM 自动同步切换挂载交换机。
     - 严格保持 Windows PowerShell 5.1 兼容性（UTF-8 BOM + CRLF、无 PS7+ 运算符），并通过 PowerShell 5.1 AST 解析器与 Vitest 单元测试双验证。
  3. **前端 Step 4 增补双机实验室闭环指引**：
     - 在 Hyper-V 交付卡片中提供直达本地 ClashForge Hyper-V 虚拟路由器页面的指引（先建 `ClashForge-LAN` 交换机 → 双击脚本自动接入 → 在 `http://192.168.77.1:7777` 勾选开启 Cage 模式），实现零改动家庭主路由即可完成全链路实测。

---

## 8. 上游探测“不自欺”与本地兜底可用性（Issue #1 Round 1 修复）

- **决策**：
  1. **先验证、后放行**：探测上游期间不再预先套用 `upstream` 规则。普通流量保持在已验证的状态（本地兜底运行中，或同一网关租约仍有效的上游），否则保持关闸；只有 `cage-netd` 自身带 `SO_MARK 0x1c0` 且 UID 为 0 的探针可以触达 `<默认网关>:{管理端口, 53}` 与公网 80/443。
  2. **判定 Cage 路由器的三项新依据**：管理端口由路由器自身拦截（本机防火墙丢包不算数，`EPERM` 等本机错误视为“无法证明”）；经网关解析的地址不得落入 fake-ip 段（`198.18/15`、`28.18/16`、`29.18/16`）或私有地址；国内站点（`domestic_probe_urls`，默认 `myip.ipip.net`，备用 `www.cip.cc`）看到的出口须与国外站点 IP 相同，或同属一个允许的国家。前两项不通过时，不会向任何公网查询站点发出请求。
  3. **本地 Mihomo 运行态文件**：`/run/cage-net/mihomo.yaml`（`0600`）与 `/run/cage-net/mihomo-home`（`0700`）归属 `cage-proxy`；找不到该用户时拒绝启动，绝不退回以 `root` 运行。Mihomo 提前退出时错误信息附带其输出，节点地址与凭证已打码（`state.json` 对 `agent` 可读）。
  4. **代理域名引导解析**：Mihomo 启用仅供内部使用的 DNS（不监听端口），用 `doh_endpoints` 直接解析代理服务器域名。系统 DNS 此时指向依赖该代理的本地 DoH，会形成死锁。
- **原因**：旧流程先在本机封锁 `:7777` 再探测，必然“通过”，普通分流路由器因此被误判为 Cage 上游，并且探测期间普通 TCP 可经未验证的路由器直连。

---

## 9. 路由器中途关闭 Cage 模式时的零泄漏交接（Issue #1 Round 2 / IT-08）

- **决策**：
  1. **路由器侧负责“零泄漏”**：ClashForge 让刚移出 Cage 模式的设备（按 IP 与 MAC）断网 120 秒，长于本机 90 秒租约。期间虚拟机必然完成一次复检，并切到本地兜底或关闸。
  2. **本机侧负责“尽快发现”**：`upstream` 开闸期间每 2 秒做一次轻量探测（默认网关是否变化、管理端口是否仍被路由器拦截），一旦不符立即关闸并重新判定，不再等待 45 秒复检。这同时覆盖旧版路由器与切换网络的场景，但单靠它仍有约 2 秒窗口，因此不能代替第 1 条。
  3. **切到本地后不沿用旧连接**：NAT 只处理新连接，`upstream` 期间建立的连接会绕过 Mihomo 直达路由器。`local` 状态只放行带 `ct mark 0x1c2`（由 `cage-proxy` 建立）的已建立连接。
  4. **状态先于流量**：放行规则生效前先写入 `state.json`（`checking` + 对应后端），并以原子替换方式写文件；`mihomo_running` / `doh_running` 一并写入，供无权访问控制套接字的 `agent` 读取。

---

## 10. 一键换机与硬件指纹重置（Linux KVM/QEMU 满血伪装 vs Windows Hyper-V）

- **决策**：
  1. **Go 侧统一硬件指纹库（`internal/fingerprint`）与安全换机命令（`cage-net fingerprint` / `cage-net reset-identity`）**：
     - 内置 8 款真实消费级桌面主板 SMBIOS Type 1 / Type 2 / Type 3 模板（ASUS / MSI / Gigabyte / ASRock）、14 组消费级主板/独立网卡 OUI（Intel / ASUSTek / MSI / Gigabyte / ASRock / Realtek，单播且严格排除 Hyper-V `00:15:5d`、QEMU `52:54:00`、VMware、VirtualBox 等虚拟化 OUI）、真实风格主机名（如 `b850ilt-xxxxxx`）、重装随机用户名（如 `kai32`、`casey28`）以及音频/显示设备预设（如 `Steinberg UR22C · 2880x1800`）。
     - 通过 `ValidateProfile` 与 `DetectHypervisorLeaks` 在生成与巡检期硬性保证零 `QEMU` / `KVM` / `Hyper-V` / `Microsoft` / `VMware` / `VirtualBox` / `Virtual` 字符串残留；对 QEMU `-smbios` 参数中的逗号执行双逗号转义（`,,`）以防参数截断。
     - `cage-net reset-identity` 在系统内安全轮换 `/etc/machine-id`、`/var/lib/dbus/machine-id`、`/etc/hostname`、`/etc/hosts`、SSH 主机密钥及按需清理可选应用登录态（`--clean-claude` / `--clean-browser` / `--clean-caches`），并通过 `ProtectedPaths` / `IsProtectedPath` 硬性保护 `/etc/cage-net/fallback.yaml`、`/etc/cage-net/config.yaml`、`~/workspace`、`/mnt/host-project` 与 `~/.ssh/authorized_keys`，绝不误删。
  2. **双模式换机工作流（`fast` 快速原地重置 vs `fresh` 彻底模板重建）**：
     - **快速换机（`fast`，约 10–30 秒）**：保留系统盘、已装 AI/开发工具与原 Linux 用户名，仅轮换宿主机侧硬件指纹 + Guest 内 `machine-id`/主机名/SSH 主机密钥与可选应用缓存。
     - **彻底换新机（`fresh`）**：基于本地缓存的干净底座镜像（`.qcow2` / `.vhdx`）重建零残留系统盘，同时轮换 Linux 用户名、家目录与全部硬件/系统指纹，并复用保留了代理节点与 SSH 公钥的 `cage-seed.iso`（通过扩展 `apply-seed.sh` 直接落盘种子盘中的 `hostname` 与 `machine_id`）。
  3. **Linux KVM/QEMU 与 Windows Hyper-V 能力透明对比**：
     - Hyper-V 平台固件不支持覆写 SMBIOS 厂商与产品名（始终暴露 `Microsoft Corporation` / `Virtual Machine`），因此在 Web UI 与 `Reset-CageVM-HyperV.ps1` 中诚实披露此平台边界，并推荐需要 100% 主板 SMBIOS 伪装的场景使用 Linux KVM/QEMU（`Start-CageVM-KVM.sh` / `Rotate-CageVM-KVM.sh` + `.qcow2`）。

| 硬件 / 系统指纹维度 | Linux KVM / QEMU (`.qcow2`) | Windows Hyper-V (`.vhdx`) |
| --- | --- | --- |
| **SMBIOS Type 1/2/3（厂商/主板型号/序列号）** | ✅ 100% 完整伪装（ASUS/MSI/Gigabyte/ASRock，零虚拟化字样） | ❌ 受限于 Hyper-V 固件，固定为 `Microsoft Corporation` / `Virtual Machine` |
| **系统 UUID / BIOSGUID** | ✅ `-uuid` + SMBIOS Type 1 UUID 同步轮换 | ✅ 通过 WMI `Msvm_VirtualSystemSettingData.BIOSGUID` 轮换 |
| **网卡 MAC 地址（消费级 OUI）** | ✅ `virtio-net-pci` + 桥接 / `macvtap` 直连局域网（适配 ClashForge 1:1） | ✅ `Set-VMNetworkAdapter -StaticMacAddress` 替换默认 `00:15:5D`（适配 ClashForge 1:1） |
| **KVM / CPUID 隐蔽性** | ✅ `-cpu host,kvm=off` 隐藏 KVM 半虚拟化签名 | ⚠️ Hyper-V 宿主机管理层固定暴露 Hypervisor 位 |
| **音频 / 显示设备配置** | ✅ `ich9-intel-hda` + `virtio-vga,xres=...,yres=...` | ⚠️ 仅基础合成显示（无自定义消费级音频/分辨率透传） |
| **Guest `machine-id` / 主机名 / SSH 主机密钥** | ✅ `cage-net reset-identity` + `cage-seed.iso` 首启同步 | ✅ `cage-net reset-identity` + `cage-seed.iso` 首启同步 |
| **宿主机项目目录 / 代理配置 / SSH 公钥保护** | ✅ `virtiofs` / `9p` 持久挂载 + 路径白名单硬保护 | ✅ SMB 共享 + 路径白名单硬保护 |
| **脚本兼容性** | 标准 Bash（`bash -n` 零错误） | Windows PowerShell 5.1（UTF-8 BOM + CRLF + `@(...)` 数组包装，AST 0 错误） |

---

## 11. 跨平台干净镜像导出与多格式转换器（`cage-export`）

- **决策**：新增独立模块化 CLI `cmd/cage-export` + `internal/exporter/` + `scripts/export/cage-export-clean.sh` + `scripts/export/Dockerfile.exporter`，实现从原版 Claude Cage（Lima v2 + Debian 13、`disk` 或旧版 `diffdisk`+`basedisk`、`age` 加密 `.tar.gz.age` 备份）或任意现有虚拟磁盘一键导出为 6 种跨虚拟化平台镜像（`vhdx` / `vdi` / `ova` / `vmdk` / `qcow2` / `raw`）。
- **原因与关键工程取舍**：
  1. **纯 Go 零外部依赖 `age` 解密与 DMTF OVA 打包**：
     - 通过 `filippo.io/age` 在 Go 层直接流式解密 `.tar.gz.age` 备份（口令仅来自 `--password-file` 或隐藏终端输入，严禁出现在命令行参数与日志中），并强制校验 tar 路径防 Zip-Slip 穿越。
     - 在 `internal/exporter/ova.go` 实现严格符合 DMTF DSP0243 规范的纯 Go OVF 1.0 + SHA256 `.mf` + POSIX USTAR `.ova` 打包器（严格保证 `.ovf` 位于首位、其次 `.mf`、最后流式写入 `streamOptimized` `.vmdk`），无需依赖 `ovftool` 或本机安装 VirtualBox 即可生成一键可导入的 `.ova`。
  2. **跨发行版（Debian 13 / Ubuntu 24.04）离线 Sysprep 与跨平台可启动加固**：
     - `scripts/export/cage-export-clean.sh` 使用 `trap cleanup EXIT INT TERM` 确保任何中断下 `mount`/`losetup` 零泄漏；自动按卷标和文件系统探测定位 rootfs / `/boot` / ESP 分区。
     - 支持 `--mode clean`（保留开发工具链，彻底擦除 `machine-id`、SSH host keys、日志、历史记录、个人 AI/云/SSH/浏览器凭证与旧代理密钥）与 `--mode migrate`（保留个人工作区与凭证，仅剥离 Lima/旧 Cage 宿主机耦合），并支持 `--network cage-os`（注入 `cage-netd` / `boot-lock.nft` / `CIDATA` 与通配 `e*`/`mv-*` DHCP，同时写入 Netplan 与 `systemd-networkd` 兼容 Debian 13）或 `--network plain`（恢复标准 DHCP + DNS）。
     - 自动将 `/etc/fstab` 中硬编码 `/dev/vd*`/`/dev/sd*` 改写为 `UUID=`、清理 `9p`/`virtiofs`/Lima 宿主机挂载项与持久网卡 MAC udev 规则、补齐 ESP 回退引导 `EFI/BOOT/BOOTX64.EFI`（/ `BOOTAA64.EFI`）、执行 `fstrim` 压缩并对 VHDX 严格执行 1 MiB 对齐，彻底解决跨 Hyper-V Gen 2 / VirtualBox / VMware / KVM 无法引导问题。
  3. **Linux 原生 + Windows 自动桥接双后端（WSL2 / Docker）**：
     - Linux 宿主机直接原生运行 `qemu-img` + `losetup -fP` + `mount`/`chroot`；Windows 宿主机（`cage-export.exe`）按 `WSL2`（自动转换 `D:\...` → `/mnt/d/...`）→ `Docker`（`--privileged` + `Dockerfile.exporter`）自动桥接，同时在 `--skip-clean` 且本机有 `qemu-img` 时允许免桥接直转，并提供 `cage-export doctor` 环境自检与 `--dry-run` 全链路计划预览。
