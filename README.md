# Cage OS Factory

> **AI Agent 物理隔离系统镜像工厂**：GitHub Actions 动态编译无密底座镜像（轨道 A） + 纯浏览器零外传 `cage-seed.iso` 种子盘与 Hyper-V 一键启动包生成器（轨道 B） + **ClashForge 1:1 协同 Fail-Closed `cage-netd` 网络守卫**。

- **在线配置工作台（GitHub Pages）**：https://wujun4code.github.io/cage-os-factory/
- **预编译无密底座镜像（GitHub Releases）**：https://github.com/wujun4code/cage-os-factory/releases
- **架构决策记录**：[DECISIONS.md](./DECISIONS.md)

---

## 3 步快速体验（60 秒启动 Windows Hyper-V 隔离 AI Agent VM）

1. **打开网页完成配置**：访问 [Cage OS Factory 网页端](https://wujun4code.github.io/cage-os-factory/)：
   - **Step 1**：选择 `Ubuntu Server 24.04 LTS` + `Windows Hyper-V (.vhdx)` 与需要的 AI Vibe Coding 套件（Claude Code / Codex / Git + gh / Node.js 22 / Python + uv）；
   - **Step 2**：粘贴至少 1 个有效的兜底代理节点（支持 Clash/Mihomo YAML 或 `anytls://` / `vless://` / `vmess://` / `trojan://` / `ss://` / `socks5://` / `http://`，严禁 `127.0.0.1`；**100% 留在浏览器内存，绝不上传**）；
   - **Step 3**：选择网络模式（推荐 `auto`）、出口习惯同步策略，填写 SSH 公钥（Windows 一行查看：`type $env:USERPROFILE\.ssh\id_ed25519.pub`）。
2. **双轨下载到本地同一目录**（例如 `D:\CageVM\`）：
   - **轨道 A**：一键下载预编译好的 `cage-ubuntu-24.04-server-amd64.vhdx.zip`；
   - **轨道 B**：0.1 秒纯本地生成下载 `cage-seed.iso`、`Start-CageVM-HyperV.ps1`、`一键启动Hyper-V虚拟机.bat`。
3. **双击启动并验收**：
   - 双击 `一键启动Hyper-V虚拟机.bat`（自动提权管理员），脚本会自动解压 VHDX、优先接入外部虚拟交换机（与 ClashForge 1:1 协同）、创建 Generation 2 虚拟机并等待自动打印局域网 IP；
   - SSH 登录后执行：
     ```bash
     cage-net status
     cage-net check --json
     ```
     即可看到 11 项 Fail-Closed 安全自检全绿与出口时区/地区习惯自动同步结果！

---

## 核心组件一览

| 组件 | 路径 | 说明 |
| --- | --- | --- |
| `cage-netd` / `cage-net` | `cmd/`、`internal/` | Go 单二进制 Fail-Closed `EgressGate` 守卫、90s 租约巡检、纯行为探测 ClashForge 1:1 接管、本地 Mihomo + 隧道 DoH 兜底、出口身份/习惯同步（`internal/identity`） |
| `cage-export` 跨平台导出器 | `cmd/cage-export/`、`internal/exporter/`、`scripts/export/` | 将原版 Claude Cage（Lima / `.tar.gz.age`）或任意 VM 磁盘离线清理、注入 Cage OS / 普通 DHCP 并一键导出为 `vhdx`/`vdi`/`ova`/`vmdk`/`qcow2`/`raw` + 启动脚本，详见 [docs/CAGE_EXPORT.md](./docs/CAGE_EXPORT.md) |
| Ubuntu 24.04 镜像工厂 | `image/`、`.github/workflows/build-image.yml` | 无嵌套虚拟化 `losetup + chroot` 定制脚本、开机锁死 `cage-boot-lock.service`、零上传种子注入 `apply-seed.sh`、自动输出 Hyper-V `.vhdx.zip` / VMware `.vmdk` / Mac `.qcow2` |
| 纯前端配置工作台 | `web/`、`.github/workflows/deploy-pages.yml` | React + Vite + TypeScript，内置零依赖 ISO-9660（Rock Ridge + Joliet）生成器、多协议代理校验器、Releases 读取与按需触发 Actions 动态编译 |

---

## 本地开发与测试

```bash
# 1. 运行 Go 单元测试（EgressGate、nftables、DoH、GeoIP 习惯同步、行为探测、配置校验）
go test -v ./...

# 2. 运行前端单元测试（含 cage-seed.iso 二进制结构 & Rock Ridge/Joliet 校验）并构建
cd web
npm install
npm test
npm run build
```

## `cage-net` 常用命令（在 VM 内）

```bash
cage-net status                     # 查看 EgressGate 状态、当前模式、出口 IP 与时区/地区习惯
cage-net check --json               # 输出 11 项安全自检 JSON 报告
sudo cage-net mode auto             # 智能双模（在家 ClashForge 1:1，离家自动切本地兜底）
sudo cage-net mode local            # 强制本地内置 Mihomo + 隧道 DoH
sudo cage-net mode upstream         # 仅允许 ClashForge 上游接管
sudo cage-net sync-identity         # 立即重新同步出口时区与地区习惯
sudo cage-net gate close            # 手动立即物理断网（Fail-Closed）
cage-mount-host cifs //HOST/Share   # 挂载 Windows 宿主机共享目录到 /mnt/host-project
```
