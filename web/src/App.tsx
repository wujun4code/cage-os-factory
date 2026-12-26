import React, { useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  Copy,
  Cpu,
  Download,
  ExternalLink,
  FileCode2,
  Globe,
  HardDrive,
  Lock,
  Play,
  RefreshCw,
  Server,
  Shield,
  ShieldCheck,
  Terminal,
} from 'lucide-react';
import {
  parseAndValidateProxies,
  SAMPLE_PROXY_YAML,
} from './lib/proxyParser';
import {
  buildSeedBundle,
  type IdentityPolicy,
  type NetworkMode,
} from './lib/seedBuilder';
import {
  generateHyperVBat,
  generateHyperVPowerShell,
  generateMacScript,
  generateVMwareVmx,
  generateWindowsUnattendXml,
} from './lib/launchScripts';
import {
  buildReleaseTag,
  extractSha256FromReleaseBody,
  fetchLatestBuildRuns,
  fetchReleases,
  formatBytes,
  REPO_SLUG,
  triggerDynamicImageBuild,
  type GitHubRelease,
  type WorkflowRun,
} from './lib/githubApi';

type TargetFormat = 'vhdx' | 'vmdk' | 'qcow2';
type TargetArch = 'amd64' | 'arm64';

const AVAILABLE_TOOLS = [
  { id: 'claude-code', label: 'Claude Code', desc: '@anthropic-ai/claude-code' },
  { id: 'codex', label: 'Codex CLI', desc: '@openai/codex' },
  { id: 'antigravity', label: 'Antigravity CLI', desc: '安装引导器' },
  { id: 'git', label: 'Git', desc: '版本控制' },
  { id: 'gh', label: 'GitHub CLI (gh)', desc: 'PR / Issue / Actions' },
  { id: 'node', label: 'Node.js 22 LTS', desc: '现代前端/Agent 运行时' },
  { id: 'python-uv', label: 'Python + uv', desc: '极速 Python 包管理' },
  { id: 'tmux', label: 'tmux + ripgrep', desc: '终端多路复用 & 搜索' },
  { id: 'docker', label: 'Docker Engine', desc: '可选容器环境' },
];

function downloadBlob(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = filename;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 3000);
}

function downloadText(content: string, filename: string, withUtf8Bom = false): void {
  const parts: BlobPart[] = withUtf8Bom ? ['\uFEFF', content] : [content];
  downloadBlob(new Blob(parts, { type: 'text/plain;charset=utf-8' }), filename);
}

export default function App() {
  const [step, setStep] = useState<number>(1);

  // Step 1: Target OS & AI Vibe Coding toolkit
  const [osChoice] = useState<'ubuntu-24.04-server'>('ubuntu-24.04-server');
  const [arch, setArch] = useState<TargetArch>('amd64');
  const [format, setFormat] = useState<TargetFormat>('vhdx');
  const [selectedTools, setSelectedTools] = useState<string[]>([
    'claude-code',
    'codex',
    'antigravity',
    'git',
    'gh',
    'node',
    'python-uv',
    'tmux',
  ]);
  const [showWinPreview, setShowWinPreview] = useState(false);

  // Step 2: Mandatory Fallback Proxy (100% browser memory)
  const [proxyInput, setProxyInput] = useState('');

  // Step 3: Network Mode, Exit Identity Sync, SSH & Workspace
  const [networkMode, setNetworkMode] = useState<NetworkMode>('auto');
  const [identityPolicy, setIdentityPolicy] = useState<IdentityPolicy>('en_US_exit_locale');
  const [username, setUsername] = useState('agent');
  const [hostname, setHostname] = useState('agent-ubuntu-01');
  const [sshPublicKey, setSshPublicKey] = useState('');
  const [fallbackPassword, setFallbackPassword] = useState('');
  const [cpuCount, setCpuCount] = useState(4);
  const [memoryGB, setMemoryGB] = useState(4);
  const [enableWorkspace, setEnableWorkspace] = useState(true);
  const [enableHostShare, setEnableHostShare] = useState(true);

  // Step 4: Track A Releases & Dynamic Build
  const [releases, setReleases] = useState<GitHubRelease[]>([]);
  const [releasesLoading, setReleasesLoading] = useState(false);
  const [releasesError, setReleasesError] = useState('');
  const [showDynamicPanel, setShowDynamicPanel] = useState(false);
  const [githubPat, setGithubPat] = useState(''); // Memory only! Never persisted to localStorage.
  const [buildTriggering, setBuildTriggering] = useState(false);
  const [buildMessage, setBuildMessage] = useState('');
  const [latestRuns, setLatestRuns] = useState<WorkflowRun[]>([]);
  const [previewTab, setPreviewTab] = useState<'none' | 'user-data' | 'cage-config' | 'launcher'>('none');
  const [copiedCmd, setCopiedCmd] = useState(false);
  const [seedGenTimeMs, setSeedGenTimeMs] = useState<number | null>(null);

  const proxyResult = useMemo(() => parseAndValidateProxies(proxyInput), [proxyInput]);
  const proxyValid = proxyResult.proxies.length > 0 && proxyResult.errors.length === 0;
  const authValid = sshPublicKey.trim().length > 16 || fallbackPassword.trim().length >= 6;
  const canGenerateSeed = proxyValid && authValid;

  const targetTag = buildReleaseTag(osChoice, arch, format);
  const matchedRelease = useMemo(
    () => releases.find((r) => r.tag_name === targetTag) || null,
    [releases, targetTag],
  );
  const matchedAsset = useMemo(() => {
    if (!matchedRelease) return null;
    return (
      matchedRelease.assets.find(
        (a) => a.name.endsWith('.vhdx.zip') || a.name.endsWith('.vhdx') || a.name.endsWith('.vmdk') || a.name.endsWith('.qcow2'),
      ) || null
    );
  }, [matchedRelease]);

  const loadReleases = async () => {
    setReleasesLoading(true);
    setReleasesError('');
    try {
      const list = await fetchReleases();
      setReleases(list);
    } catch (e) {
      setReleasesError((e as Error).message);
    } finally {
      setReleasesLoading(false);
    }
  };

  useEffect(() => {
    void loadReleases();
  }, []);

  // Poll workflow status when user triggered a custom dynamic build
  useEffect(() => {
    if (!showDynamicPanel || latestRuns.length === 0) return;
    const top = latestRuns[0];
    if (top.status === 'completed') return;

    const timer = setInterval(async () => {
      try {
        const runs = await fetchLatestBuildRuns(githubPat);
        setLatestRuns(runs);
        if (runs[0]?.status === 'completed') {
          void loadReleases();
        }
      } catch {
        // ignore transient poll error
      }
    }, 8000);
    return () => clearInterval(timer);
  }, [showDynamicPanel, latestRuns, githubPat]);

  const toggleTool = (id: string) => {
    setSelectedTools((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const handleGenerateSeedIso = () => {
    if (!canGenerateSeed) return;
    const t0 = performance.now();
    const bundle = buildSeedBundle({
      hostname,
      username,
      sshPublicKey,
      fallbackPassword,
      networkMode,
      identityPolicy,
      enableWorkspace,
      enableHostShare,
      proxies: proxyResult.proxies,
    });
    const elapsed = Math.max(1, Math.round(performance.now() - t0));
    setSeedGenTimeMs(elapsed);
    downloadBlob(new Blob([bundle.isoBytes as unknown as BlobPart], { type: 'application/octet-stream' }), 'cage-seed.iso');
  };

  const handleDownloadHyperVScripts = () => {
    const ps1 = generateHyperVPowerShell({
      vmName: hostname,
      username,
      arch,
      cpuCount,
      memoryGB,
    });
    // UTF-8 with BOM is essential for Windows PowerShell 5.1 to render Chinese text cleanly
    downloadText(ps1, 'Start-CageVM-HyperV.ps1', true);
  };

  const handleDownloadHyperVBat = () => {
    downloadText(generateHyperVBat(), '一键启动Hyper-V虚拟机.bat', false);
  };

  const handleDownloadVMware = () => {
    const vmx = generateVMwareVmx({ vmName: hostname, username, arch, cpuCount, memoryGB });
    downloadText(vmx, `${hostname || 'agent-ubuntu-01'}.vmx`, false);
  };

  const handleDownloadMac = () => {
    const sh = generateMacScript({ vmName: hostname, username, arch, cpuCount, memoryGB });
    downloadText(sh, 'start-cage-vm-mac.sh', false);
  };

  const handleTriggerDynamicBuild = async () => {
    if (!githubPat.trim()) {
      setBuildMessage('请先填写具备 actions:write 权限的临时 GitHub PAT（仅存内存）。');
      return;
    }
    setBuildTriggering(true);
    setBuildMessage('');
    try {
      const toolList = selectedTools.includes('tmux')
        ? [...selectedTools, 'ripgrep']
        : selectedTools;
      await triggerDynamicImageBuild({
        pat: githubPat,
        os: osChoice,
        arch,
        format,
        tools: toolList,
        forceRebuild: false,
      });
      setBuildMessage('已成功触发 GitHub Actions 动态编译！正在轮询实时构建状态...');
      setTimeout(async () => {
        try {
          const runs = await fetchLatestBuildRuns(githubPat);
          setLatestRuns(runs);
        } catch {
          // ignore
        }
      }, 2500);
    } catch (e) {
      setBuildMessage((e as Error).message);
    } finally {
      setBuildTriggering(false);
    }
  };

  const previewContent = useMemo(() => {
    if (previewTab === 'none') return '';
    if (previewTab === 'launcher') {
      if (format === 'vhdx') {
        return generateHyperVPowerShell({ vmName: hostname, username, arch, cpuCount, memoryGB });
      }
      if (format === 'vmdk') {
        return generateVMwareVmx({ vmName: hostname, username, arch, cpuCount, memoryGB });
      }
      return generateMacScript({ vmName: hostname, username, arch, cpuCount, memoryGB });
    }
    const bundle = buildSeedBundle({
      hostname,
      username,
      sshPublicKey,
      fallbackPassword,
      networkMode,
      identityPolicy,
      enableWorkspace,
      enableHostShare,
      proxies: proxyResult.proxies,
    });
    return previewTab === 'user-data' ? bundle.userData : bundle.cageConfig;
  }, [
    previewTab,
    format,
    hostname,
    username,
    arch,
    cpuCount,
    memoryGB,
    sshPublicKey,
    fallbackPassword,
    networkMode,
    identityPolicy,
    enableWorkspace,
    enableHostShare,
    proxyResult.proxies,
  ]);

  const winKeyCmd = 'type $env:USERPROFILE\\.ssh\\id_ed25519.pub';

  return (
    <div className="app-shell">
      <header className="hero">
        <div className="brand-row">
          <div className="brand-icon">
            <Shield size={24} />
          </div>
          <div>
            <h1>Cage OS Factory</h1>
            <p className="hero-sub">
              AI Agent 物理隔离系统镜像工厂 · 双轨解耦零隐私外传 · ClashForge 1:1 协同
            </p>
          </div>
        </div>
        <div className="privacy-pill">
          <Lock size={15} />
          <span>零外传架构：代理凭证 100% 留在本机浏览器内存</span>
        </div>
      </header>

      <nav className="stepper" aria-label="配置步骤">
        {[
          { n: 1, label: '目标环境 & AI 套件', done: true },
          { n: 2, label: '兜底代理（必填）', done: proxyValid },
          { n: 3, label: '网络隔离 & 出口习惯', done: authValid },
          { n: 4, label: '双轨下载 & 一键启动', done: canGenerateSeed },
        ].map((item) => (
          <button
            key={item.n}
            type="button"
            className={`step-btn ${step === item.n ? 'active' : ''} ${item.done && step !== item.n ? 'done' : ''}`}
            onClick={() => setStep(item.n)}
          >
            <span className="step-num">{item.done && step !== item.n ? '✓' : item.n}</span>
            <span className="step-label">{item.label}</span>
          </button>
        ))}
      </nav>

      {/* STEP 1 */}
      {step === 1 && (
        <section className="card">
          <h2 className="card-title">
            <Cpu size={20} color="#38bdf8" />
            Step 1：选择目标操作系统、虚拟化平台与 AI Vibe Coding 套件
          </h2>
          <p className="card-desc">
            轨道 A 由 GitHub Actions 动态编译「无密干净底座镜像」，不包含任何个人凭证与代理节点；所有隐私配置都在 Step 2~4 于本机浏览器直接合成。
          </p>

          <div className="section-heading">1. 操作系统镜像</div>
          <div className="grid-2">
            <div className="option-card selected">
              <div className="option-title">
                <span>Ubuntu Server 24.04 LTS</span>
                <span className="badge badge-emerald">当前可下载 / 动态编译</span>
              </div>
              <div className="option-sub">
                预装 cage-netd Fail-Closed 守卫、内置 Mihomo 兜底、隧道 DoH、Hyper-V KVP 与 AI Vibe Coding 套件。
              </div>
            </div>

            <div className="option-card disabled">
              <div className="option-title">
                <span>Ubuntu Desktop / elementary OS</span>
                <span className="badge badge-muted">路线图</span>
              </div>
              <div className="option-sub">适合需要图形化浏览器与桌面 IDE 的 AI Agent 沙箱（规划中）。</div>
            </div>

            <div className="option-card" onClick={() => setShowWinPreview((v) => !v)}>
              <div className="option-title">
                <span>Windows 11（autounattend.iso 配方）</span>
                <span className="badge badge-amber">预览配方可用</span>
              </div>
              <div className="option-sub">
                点击展开查看/导出标准 Windows 11 无人值守 <code>autounattend.xml</code> 隔离模板。
              </div>
            </div>

            <div className="option-card disabled">
              <div className="option-title">
                <span>macOS（Apple Silicon Tart）</span>
                <span className="badge badge-muted">路线图</span>
              </div>
              <div className="option-sub">面向 Xcode / iOS 构建 Agent 的 macOS 隔离沙箱（规划中）。</div>
            </div>
          </div>

          {showWinPreview && (
            <div style={{ marginTop: 14 }}>
              <div className="btn-row" style={{ justifyContent: 'space-between', marginBottom: 8 }}>
                <span className="badge badge-amber">Windows 11 autounattend.xml 配方预览</span>
                <button
                  type="button"
                  className="btn btn-secondary"
                  onClick={() =>
                    downloadText(
                      generateWindowsUnattendXml({ hostname: 'agent-win11-01', username }),
                      'autounattend.xml',
                    )
                  }
                >
                  <Download size={15} /> 下载 autounattend.xml
                </button>
              </div>
              <pre className="code-box">
                {generateWindowsUnattendXml({ hostname: 'agent-win11-01', username })}
              </pre>
            </div>
          )}

          <div className="section-heading">2. 虚拟化平台与 CPU 架构</div>
          <div className="grid-3">
            {[
              {
                id: 'vhdx' as TargetFormat,
                title: 'Windows Hyper-V (.vhdx)',
                badge: '推荐 · Gen 2 秒启',
                desc: '原生动态 VHDX + 一键启动 .ps1 / .bat，支持外部交换机接入 ClashForge。',
              },
              {
                id: 'vmdk' as TargetFormat,
                title: 'VMware (.vmdk)',
                badge: 'Workstation / Fusion',
                desc: 'streamOptimized VMDK + 自动生成 .vmx 与共享文件夹配置。',
              },
              {
                id: 'qcow2' as TargetFormat,
                title: 'Mac UTM / Tart (.qcow2)',
                badge: 'Apple Silicon / QEMU',
                desc: '压缩 qcow2 镜像 + VirtioFS 共享目录与一键启动脚本。',
              },
            ].map((p) => (
              <button
                key={p.id}
                type="button"
                className={`option-card ${format === p.id ? 'selected' : ''}`}
                onClick={() => {
                  setFormat(p.id);
                  if (p.id === 'vhdx' || p.id === 'vmdk') setArch('amd64');
                }}
              >
                <div className="option-title">
                  <span>{p.title}</span>
                  <span className={`badge ${p.id === 'vhdx' ? 'badge-sky' : 'badge-muted'}`}>{p.badge}</span>
                </div>
                <div className="option-sub">{p.desc}</div>
              </button>
            ))}
          </div>

          <div className="btn-row" style={{ marginTop: 12 }}>
            <span style={{ fontSize: '0.85rem', color: 'var(--text-muted)' }}>目标架构：</span>
            {(['amd64', 'arm64'] as TargetArch[]).map((a) => (
              <button
                key={a}
                type="button"
                className={`chip ${arch === a ? 'selected' : ''}`}
                onClick={() => setArch(a)}
              >
                {a === 'amd64' ? 'amd64 (x86_64 · Windows/Intel)' : 'arm64 (Apple Silicon / ARM)'}
              </button>
            ))}
          </div>

          <div className="section-heading">3. 预装 AI Vibe Coding 套件</div>
          <div className="chip-grid">
            {AVAILABLE_TOOLS.map((t) => (
              <button
                key={t.id}
                type="button"
                className={`chip ${selectedTools.includes(t.id) ? 'selected' : ''}`}
                onClick={() => toggleTool(t.id)}
              >
                <span>{selectedTools.includes(t.id) ? '✓' : '+'}</span>
                <strong>{t.label}</strong>
                <span style={{ fontSize: '0.76rem', opacity: 0.78 }}>{t.desc}</span>
              </button>
            ))}
          </div>

          <div className="footer-nav">
            <span className="field-hint">
              已选目标组合：<code>{targetTag}</code>
            </span>
            <button type="button" className="btn btn-primary" onClick={() => setStep(2)}>
              下一步：配置兜底代理 →
            </button>
          </div>
        </section>
      )}

      {/* STEP 2 */}
      {step === 2 && (
        <section className="card">
          <h2 className="card-title">
            <ShieldCheck size={20} color="#34d399" />
            Step 2：配置兜底代理节点（硬性必填 · 纯浏览器本地处理）
          </h2>

          <div className="alert alert-emerald">
            <Lock size={18} style={{ flexShrink: 0, marginTop: 2 }} />
            <div>
              <strong>零隐私外传承诺：</strong>
              敏感代理凭证 <strong>100% 留在你的浏览器本地</strong>，绝不上传 GitHub 或任何服务器。
              生成的 <code>cage-seed.iso</code> 首次开机后会被自动写入 VM 内的{' '}
              <code>/etc/cage-net/fallback.yaml</code>（权限 <code>root:root 0600</code>），Agent 普通用户无权读取原始凭证。
            </div>
          </div>

          <div className="field">
            <div className="btn-row" style={{ justifyContent: 'space-between', marginBottom: 6 }}>
              <label htmlFor="proxy-input" style={{ marginBottom: 0 }}>
                粘贴 Clash / Mihomo YAML 节点片段，或每行一条分享链接
              </label>
              <button
                type="button"
                className="btn btn-secondary"
                style={{ padding: '5px 11px', fontSize: '0.8rem' }}
                onClick={() => setProxyInput(SAMPLE_PROXY_YAML)}
              >
                一键载入示例结构
              </button>
            </div>
            <textarea
              id="proxy-input"
              className="mono"
              rows={8}
              value={proxyInput}
              onChange={(e) => setProxyInput(e.target.value)}
              placeholder={`支持以下格式：\n1) Clash/Mihomo YAML（包含 proxies: 列表）\n2) 单节点分享链接：anytls://  vless://  vmess://  trojan://  ss://  socks5://  http://\n\n严禁填写 127.0.0.1 / localhost（虚拟机内无法访问宿主机回环）`}
            />
            <div className="field-hint">
              在家接入 ClashForge 路由器时（auto 模式）OS 会自动彻底关闭本地代理交由路由器 1:1 接管；离家或路由器异常时立即自动切换此兜底节点，确保永不断网且永不直连泄漏。
            </div>
          </div>

          {proxyResult.errors.length > 0 && (
            <div className="alert alert-red">
              <AlertTriangle size={18} style={{ flexShrink: 0, marginTop: 2 }} />
              <div>
                <strong>校验未通过（已锁定种子盘生成）：</strong>
                <ul style={{ margin: '6px 0 0 18px', padding: 0 }}>
                  {proxyResult.errors.map((err, i) => (
                    <li key={i}>{err}</li>
                  ))}
                </ul>
              </div>
            </div>
          )}

          {proxyResult.warnings.length > 0 && (
            <div className="alert alert-amber">
              <AlertTriangle size={18} style={{ flexShrink: 0, marginTop: 2 }} />
              <div>
                {proxyResult.warnings.map((w, i) => (
                  <div key={i}>{w}</div>
                ))}
              </div>
            </div>
          )}

          {proxyValid && (
            <div className="alert alert-emerald">
              <CheckCircle2 size={18} style={{ flexShrink: 0, marginTop: 2 }} />
              <div style={{ width: '100%' }}>
                <strong>
                  校验通过！已解析 {proxyResult.proxies.length} 个有效兜底节点（无回环 / 无 DIRECT）：
                </strong>
                <div className="node-list">
                  {proxyResult.proxies.map((p) => (
                    <span key={p.name} className="node-pill">
                      <strong>{p.name}</strong> · {p.type} · {p.server}:{p.port}
                    </span>
                  ))}
                </div>
              </div>
            </div>
          )}

          <div className="footer-nav">
            <button type="button" className="btn btn-secondary" onClick={() => setStep(1)}>
              ← 上一步
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={!proxyValid}
              onClick={() => setStep(3)}
            >
              下一步：网络隔离与出口习惯 →
            </button>
          </div>
        </section>
      )}

      {/* STEP 3 */}
      {step === 3 && (
        <section className="card">
          <h2 className="card-title">
            <Globe size={20} color="#38bdf8" />
            Step 3：网络隔离模式、出口系统习惯同步 & SSH / 工作区
          </h2>

          <div className="section-heading">1. 网络隔离与代理接管模式（默认 Fail-Closed）</div>
          <div className="grid-3">
            {[
              {
                id: 'auto' as NetworkMode,
                title: 'auto（强烈推荐）',
                badge: '智能双模',
                desc: '开机默认锁死外网；在家通过 ClashForge 行为自检后彻底关闭本地 Mihomo/DoH 交由路由器 1:1 接管；离家自动无缝切回本地兜底。',
              },
              {
                id: 'local' as NetworkMode,
                title: 'local（强制本地兜底）',
                badge: '离线自守',
                desc: '始终由 VM 内置 EgressGate + 本地 Mihomo + 隧道 DoH 接管出站（适合无 ClashForge 路由器或 Hyper-V NAT 环境）。',
              },
              {
                id: 'upstream' as NetworkMode,
                title: 'upstream（仅上游接管）',
                badge: '纯路由器托管',
                desc: '仅允许经 ClashForge 行为自检通过的局域网出站，异常时严格保持 Gate=CLOSED 断网不回退。',
              },
            ].map((m) => (
              <button
                key={m.id}
                type="button"
                className={`option-card ${networkMode === m.id ? 'selected' : ''}`}
                onClick={() => setNetworkMode(m.id)}
              >
                <div className="option-title">
                  <span>{m.title}</span>
                  <span className={`badge ${m.id === 'auto' ? 'badge-emerald' : 'badge-muted'}`}>{m.badge}</span>
                </div>
                <div className="option-sub">{m.desc}</div>
              </button>
            ))}
          </div>

          <div className="section-heading">2. 出口身份与地区用户习惯自动同步（Exit Identity Sync）</div>
          <div className="grid-2">
            <button
              type="button"
              className={`option-card ${identityPolicy === 'en_US_exit_locale' ? 'selected' : ''}`}
              onClick={() => setIdentityPolicy('en_US_exit_locale')}
            >
              <div className="option-title">
                <span>时区与地区习惯跟随出口 + 界面保持英文</span>
                <span className="badge badge-sky">推荐</span>
              </div>
              <div className="option-sub">
                自动同步 <code>TZ</code>、<code>LC_TIME</code>、<code>LC_MONETARY</code>、<code>LC_MEASUREMENT</code>、<code>LC_PAPER</code>、<code>LC_NUMERIC</code> 与出口国家一致，同时保留 <code>LANG=en_US.UTF-8</code> 方便开发者阅读日志。
              </div>
            </button>

            <button
              type="button"
              className={`option-card ${identityPolicy === 'follow_exit_full' ? 'selected' : ''}`}
              onClick={() => setIdentityPolicy('follow_exit_full')}
            >
              <div className="option-title">
                <span>完全跟随出口国家语言与习惯</span>
                <span className="badge badge-muted">全地区一致</span>
              </div>
              <div className="option-sub">
                系统时区、<code>LANG</code> 与所有 <code>LC_*</code> 变量 100% 与当前生效代理出口 IP 所在国家对齐。
              </div>
            </button>
          </div>

          <div className="section-heading">3. 账户、SSH 公钥与虚拟机规格</div>
          <div className="grid-2">
            <div className="field">
              <label htmlFor="vm-user">登录用户名</label>
              <input
                id="vm-user"
                type="text"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="vm-host">虚拟机主机名（Hostname）</label>
              <input
                id="vm-host"
                type="text"
                value={hostname}
                onChange={(e) => setHostname(e.target.value)}
              />
            </div>
            <div className="field">
              <label htmlFor="vm-cpu">Hyper-V / VM 分配 CPU 核心数</label>
              <input
                id="vm-cpu"
                type="number"
                min={2}
                max={32}
                value={cpuCount}
                onChange={(e) => setCpuCount(Number(e.target.value) || 4)}
              />
            </div>
            <div className="field">
              <label htmlFor="vm-mem">内存大小（GB）</label>
              <input
                id="vm-mem"
                type="number"
                min={2}
                max={64}
                value={memoryGB}
                onChange={(e) => setMemoryGB(Number(e.target.value) || 4)}
              />
            </div>
          </div>

          <div className="field">
            <label htmlFor="ssh-key">SSH 公钥（强烈推荐）</label>
            <div className="btn-row" style={{ marginBottom: 8 }}>
              <span className="field-hint" style={{ marginTop: 0 }}>Windows 一行查看公钥：</span>
              <span className="inline-cmd">
                <code>{winKeyCmd}</code>
                <button
                  type="button"
                  style={{ background: 'none', border: 0, color: '#38bdf8', cursor: 'pointer', padding: 0 }}
                  onClick={() => {
                    void navigator.clipboard?.writeText(winKeyCmd);
                    setCopiedCmd(true);
                    setTimeout(() => setCopiedCmd(false), 1800);
                  }}
                >
                  <Copy size={14} />
                </button>
              </span>
              {copiedCmd && <span className="badge badge-emerald">已复制</span>}
            </div>
            <textarea
              id="ssh-key"
              className="mono"
              style={{ minHeight: 74 }}
              value={sshPublicKey}
              onChange={(e) => setSshPublicKey(e.target.value)}
              placeholder="ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI... user@pc"
            />
          </div>

          <div className="field">
            <label htmlFor="fallback-pw">备用登录密码（可选：若未填 SSH 公钥则必填，至少 6 位）</label>
            <input
              id="fallback-pw"
              type="password"
              value={fallbackPassword}
              onChange={(e) => setFallbackPassword(e.target.value)}
              placeholder="留空则默认仅允许 SSH 公钥免密登录（最安全）"
            />
          </div>

          <div className="section-heading">4. Agent 代码工作区模式</div>
          <div className="grid-2">
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={enableWorkspace}
                onChange={(e) => setEnableWorkspace(e.target.checked)}
              />
              <div>
                <strong>VM 内独立 Git 工作区 (~/workspace)</strong>
                <div className="field-hint" style={{ marginTop: 2 }}>
                  完全隔离宿主机文件，AI Agent 通过 Git push/pull 协作。
                </div>
              </div>
            </label>
            <label className="checkbox-row">
              <input
                type="checkbox"
                checked={enableHostShare}
                onChange={(e) => setEnableHostShare(e.target.checked)}
              />
              <div>
                <strong>宿主机文件夹共享挂载 (/mnt/host-project)</strong>
                <div className="field-hint" style={{ marginTop: 2 }}>
                  预装 <code>cage-mount-host</code>（支持 Hyper-V SMB、VMware HGFS、UTM VirtioFS）。
                </div>
              </div>
            </label>
          </div>

          {!authValid && (
            <div className="alert alert-amber">
              <AlertTriangle size={18} style={{ flexShrink: 0, marginTop: 2 }} />
              <span>请至少填写 1 条 SSH 公钥，或设置一个 ≥ 6 位的备用登录密码，确保开机后可以登录虚拟机。</span>
            </div>
          )}

          <div className="footer-nav">
            <button type="button" className="btn btn-secondary" onClick={() => setStep(2)}>
              ← 上一步
            </button>
            <button
              type="button"
              className="btn btn-primary"
              disabled={!authValid}
              onClick={() => setStep(4)}
            >
              下一步：双轨交付 & 一键启动 →
            </button>
          </div>
        </section>
      )}

      {/* STEP 4 */}
      {step === 4 && (
        <>
          <div className="track-grid">
            {/* TRACK A */}
            <section className="card">
              <h2 className="card-title">
                <Server size={20} color="#38bdf8" />
                轨道 A：无密底座镜像（GitHub Releases）
              </h2>
              <p className="card-desc">
                公开预编译底座镜像，目标标签：<code>{targetTag}</code>
              </p>

              <div className="btn-row" style={{ marginBottom: 12 }}>
                <button type="button" className="btn btn-secondary" onClick={loadReleases} disabled={releasesLoading}>
                  <RefreshCw size={15} /> {releasesLoading ? '查询中...' : '刷新 Release 列表'}
                </button>
                <a
                  className="btn btn-secondary"
                  href={`https://github.com/${REPO_SLUG}/releases`}
                  target="_blank"
                  rel="noreferrer"
                >
                  <ExternalLink size={15} /> 查看全部 Releases
                </a>
              </div>

              {releasesError && (
                <div className="alert alert-amber">
                  <AlertTriangle size={16} />
                  <span>{releasesError}</span>
                </div>
              )}

              {matchedRelease && matchedAsset ? (
                <div className="alert alert-emerald" style={{ flexDirection: 'column', gap: 8 }}>
                  <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                    <CheckCircle2 size={18} />
                    <strong>已命中预编译成品镜像（秒下缓存）！</strong>
                  </div>
                  <div style={{ fontSize: '0.84rem' }}>
                    文件：<code>{matchedAsset.name}</code> ({formatBytes(matchedAsset.size)})<br />
                    发布时间：{new Date(matchedRelease.published_at).toLocaleString('zh-CN')}
                    {extractSha256FromReleaseBody(matchedRelease.body) && (
                      <>
                        <br />
                        SHA256：<code>{extractSha256FromReleaseBody(matchedRelease.body)?.slice(0, 24)}...</code>
                      </>
                    )}
                  </div>
                  <div className="btn-row" style={{ marginTop: 4 }}>
                    <a className="btn btn-emerald" href={matchedAsset.browser_download_url}>
                      <Download size={16} /> 直接下载底座镜像
                    </a>
                    <a
                      className="btn btn-secondary"
                      href={matchedRelease.html_url}
                      target="_blank"
                      rel="noreferrer"
                    >
                      校验 SHA256
                    </a>
                  </div>
                </div>
              ) : (
                <div className="alert alert-amber">
                  <AlertTriangle size={18} style={{ flexShrink: 0, marginTop: 2 }} />
                  <div>
                    尚未检测到 <code>{targetTag}</code> 的已发布镜像（或正在编译中）。你可以展开下方「动态编译自定义软件组合」一键触发 GitHub Actions 编译。
                  </div>
                </div>
              )}

              <hr className="divider" />
              <button
                type="button"
                className="btn btn-secondary"
                style={{ width: '100%' }}
                onClick={() => setShowDynamicPanel((v) => !v)}
              >
                <Play size={15} /> {showDynamicPanel ? '收起' : '展开'}：动态编译自定义软件组合 (GitHub Actions)
              </button>

              {showDynamicPanel && (
                <div style={{ marginTop: 14 }}>
                  <div className="field">
                    <label htmlFor="gh-pat">临时 GitHub PAT（仅存内存，绝不写入本地存储）</label>
                    <input
                      id="gh-pat"
                      type="password"
                      value={githubPat}
                      onChange={(e) => setGithubPat(e.target.value)}
                      placeholder="ghp_... 或 github_pat_... (需 actions:write)"
                    />
                    <div className="field-hint">
                      将仅向 <code>{REPO_SLUG}</code> 发送非敏感参数：<code>{osChoice}</code> / <code>{arch}</code> / <code>{format}</code> / 套件清单（绝不含代理配置）。
                    </div>
                  </div>
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={buildTriggering}
                    onClick={handleTriggerDynamicBuild}
                  >
                    <Play size={15} /> {buildTriggering ? '触发中...' : '立即触发云端动态编译'}
                  </button>
                  {buildMessage && (
                    <div className="field-hint" style={{ marginTop: 8, color: '#bae6fd' }}>
                      {buildMessage}
                    </div>
                  )}
                  {latestRuns.length > 0 && (
                    <div style={{ marginTop: 10 }}>
                      {latestRuns.slice(0, 3).map((r) => (
                        <div
                          key={r.id}
                          style={{
                            display: 'flex',
                            justifyContent: 'space-between',
                            alignItems: 'center',
                            padding: '6px 0',
                            borderBottom: '1px solid var(--border)',
                            fontSize: '0.82rem',
                          }}
                        >
                          <span>
                            Run #{r.id} ·{' '}
                            <strong>{r.conclusion || r.status}</strong>
                          </span>
                          <a
                            href={r.html_url}
                            target="_blank"
                            rel="noreferrer"
                            style={{ color: '#38bdf8' }}
                          >
                            查看日志 ↗
                          </a>
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              )}
            </section>

            {/* TRACK B */}
            <section className="card">
              <h2 className="card-title">
                <HardDrive size={20} color="#34d399" />
                轨道 B：0.1 秒纯本地生成种子盘 & 一键启动包
              </h2>
              <p className="card-desc">
                在当前浏览器内存直接合成标准 ISO-9660（卷标 <code>CIDATA</code>，含 Rock Ridge + Joliet），零网络请求。
              </p>

              {!canGenerateSeed && (
                <div className="alert alert-red">
                  <AlertTriangle size={18} style={{ flexShrink: 0, marginTop: 2 }} />
                  <div>
                    <strong>生成按钮已锁定：</strong>
                    {!proxyValid && <div>• 请先在 Step 2 填写至少 1 个有效兜底代理节点（严禁 127.0.0.1）。</div>}
                    {!authValid && <div>• 请先在 Step 3 填写 SSH 公钥或 ≥ 6 位备用密码。</div>}
                  </div>
                </div>
              )}

              <div className="btn-row" style={{ flexDirection: 'column', alignItems: 'stretch' }}>
                <button
                  type="button"
                  className="btn btn-emerald"
                  disabled={!canGenerateSeed}
                  onClick={handleGenerateSeedIso}
                >
                  <Download size={17} /> 1. 本地生成并下载 cage-seed.iso (CIDATA)
                </button>
                {seedGenTimeMs !== null && (
                  <span className="field-hint" style={{ color: '#34d399', textAlign: 'center' }}>
                    ✓ 已于本机浏览器 0.{String(seedGenTimeMs).padStart(3, '0')} 秒内合成标准 ISO-9660 种子盘（零上传）
                  </span>
                )}

                {format === 'vhdx' && (
                  <>
                    <button
                      type="button"
                      className="btn btn-primary"
                      disabled={!canGenerateSeed}
                      onClick={handleDownloadHyperVScripts}
                    >
                      <Terminal size={17} /> 2. 下载 Hyper-V 启动脚本 (Start-CageVM-HyperV.ps1)
                    </button>
                    <button
                      type="button"
                      className="btn btn-secondary"
                      disabled={!canGenerateSeed}
                      onClick={handleDownloadHyperVBat}
                    >
                      <Play size={16} /> 3. 下载双击入口 (一键启动Hyper-V虚拟机.bat)
                    </button>
                    <div className="alert alert-sky" style={{ marginTop: 4, marginBottom: 0 }}>
                      <ShieldCheck size={18} style={{ flexShrink: 0, marginTop: 2 }} />
                      <div>
                        <strong>本地 ClashForge 虚拟路由器实验室指引：</strong>
                        若使用本地{' '}
                        <a
                          href="https://wujun4code.github.io/clashforge/hyperv/"
                          target="_blank"
                          rel="noreferrer"
                          style={{ color: '#38bdf8', textDecoration: 'underline' }}
                        >
                          ClashForge Hyper-V 虚拟路由器
                        </a>{' '}
                        做全链路实验，请先启动虚拟路由器建好 <code>ClashForge-LAN</code> 交换机，再双击本脚本即可自动优先选中接入，并在{' '}
                        <code>http://192.168.77.1:7777</code> 勾选开启 Cage 模式。
                      </div>
                    </div>
                  </>
                )}

                {format === 'vmdk' && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={!canGenerateSeed}
                    onClick={handleDownloadVMware}
                  >
                    <Download size={17} /> 2. 下载 VMware 虚拟机配置 ({hostname}.vmx)
                  </button>
                )}

                {format === 'qcow2' && (
                  <button
                    type="button"
                    className="btn btn-primary"
                    disabled={!canGenerateSeed}
                    onClick={handleDownloadMac}
                  >
                    <Terminal size={17} /> 2. 下载 Mac UTM / QEMU 启动脚本 (start-cage-vm-mac.sh)
                  </button>
                )}
              </div>

              <hr className="divider" />
              <div className="btn-row">
                <span style={{ fontSize: '0.82rem', color: 'var(--text-muted)' }}>
                  <FileCode2 size={14} style={{ verticalAlign: -2 }} /> 预览本地合成文件：
                </span>
                {(['user-data', 'cage-config', 'launcher'] as const).map((t) => (
                  <button
                    key={t}
                    type="button"
                    className={`chip ${previewTab === t ? 'selected' : ''}`}
                    style={{ padding: '4px 10px', fontSize: '0.78rem' }}
                    onClick={() => setPreviewTab((cur) => (cur === t ? 'none' : t))}
                  >
                    {t === 'user-data' ? 'user-data' : t === 'cage-config' ? 'cage-config.yaml' : '启动脚本'}
                  </button>
                ))}
              </div>
              {previewTab !== 'none' && <pre className="code-box" style={{ marginTop: 10 }}>{previewContent}</pre>}
            </section>
          </div>

          <section className="card">
            <h2 className="card-title">
              <CheckCircle2 size={20} color="#34d399" />
              60 秒完成启动体验（Windows Hyper-V 推荐流程）
            </h2>
            <ol style={{ margin: '8px 0 0 18px', color: 'var(--text-muted)', fontSize: '0.9rem' }}>
              <li>
                新建任意文件夹（例如 <code>D:\CageVM\</code>），将<strong>轨道 A 下载的 <code>.vhdx.zip</code></strong>、
                <strong>轨道 B 生成的 <code>cage-seed.iso</code></strong>、<strong><code>Start-CageVM-HyperV.ps1</code></strong> 和{' '}
                <strong><code>一键启动Hyper-V虚拟机.bat</code></strong> 放进同一个目录。
              </li>
              <li>
                双击 <code>一键启动Hyper-V虚拟机.bat</code>（自动提权管理员），脚本会自动解压 VHDX、优先挂载{' '}
                <code>ClashForge-LAN</code> 本地虚拟路由器交换机（或外部虚拟交换机连接真实家庭路由器）、创建 Generation 2 虚拟机并启动。
              </li>
              <li>
                等待约 20~40 秒自动打印虚拟机 IP 后，直接执行 <code>ssh {username}@&lt;VM_IP&gt;</code>，运行{' '}
                <code>cage-net status</code> 与 <code>cage-net check --json</code> 即可看到 EgressGate 11 项安全自检与出口地区习惯同步结果！
              </li>
            </ol>
            <div className="footer-nav">
              <button type="button" className="btn btn-secondary" onClick={() => setStep(3)}>
                ← 返回修改配置
              </button>
              <a
                className="btn btn-secondary"
                href={`https://github.com/${REPO_SLUG}`}
                target="_blank"
                rel="noreferrer"
              >
                <ExternalLink size={15} /> GitHub 源码仓库
              </a>
            </div>
          </section>
        </>
      )}
    </div>
  );
}
