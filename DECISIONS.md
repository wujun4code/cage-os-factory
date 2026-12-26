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
