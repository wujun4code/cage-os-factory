import yaml from 'js-yaml';

export interface ParsedProxy {
  name: string;
  type: string;
  server: string;
  port: number;
  [key: string]: unknown;
}

export interface ProxyParseResult {
  proxies: ParsedProxy[];
  errors: string[];
  warnings: string[];
}

export function isForbiddenProxyHost(host: string): boolean {
  const h = host.trim().toLowerCase().replace(/^\[|\]$/g, '');
  if (!h) return true;
  if (h === 'localhost' || h.endsWith('.localhost') || h === '::1' || h === '::' || h === '0.0.0.0') {
    return true;
  }
  if (/^127\.\d{1,3}\.\d{1,3}\.\d{1,3}$/.test(h)) {
    return true;
  }
  return false;
}

function safeBase64Decode(input: string): string {
  const normalized = input.trim().replace(/-/g, '+').replace(/_/g, '/');
  const pad = normalized.length % 4 === 0 ? '' : '='.repeat(4 - (normalized.length % 4));
  const bin = atob(normalized + pad);
  const bytes = Uint8Array.from(bin, (c) => c.charCodeAt(0));
  return new TextDecoder().decode(bytes);
}

function parseShareUri(line: string, idx: number): { proxy?: ParsedProxy; error?: string } {
  const trimmed = line.trim();
  const lower = trimmed.toLowerCase();

  try {
    if (lower.startsWith('vmess://')) {
      const payload = safeBase64Decode(trimmed.slice('vmess://'.length));
      const obj = JSON.parse(payload) as Record<string, unknown>;
      const server = String(obj.add || '').trim();
      const port = Number(obj.port);
      const uuid = String(obj.id || '').trim();
      const name = String(obj.ps || `vmess-${idx}`).trim();
      if (!server || !port || !uuid) {
        return { error: `第 ${idx} 条 vmess:// 链接缺少服务器、端口或 UUID` };
      }
      const proxy: ParsedProxy = {
        name,
        type: 'vmess',
        server,
        port,
        uuid,
        alterId: Number(obj.aid || 0),
        cipher: String(obj.scy || 'auto'),
        tls: obj.tls === 'tls' || obj.tls === true,
        network: String(obj.net || 'tcp'),
      };
      if (obj.sni || obj.host) {
        proxy.servername = String(obj.sni || obj.host);
      }
      if (proxy.network === 'ws') {
        proxy['ws-opts'] = {
          path: String(obj.path || '/'),
          headers: obj.host ? { Host: String(obj.host) } : undefined,
        };
      }
      return { proxy };
    }

    if (lower.startsWith('ss://')) {
      const raw = trimmed.slice('ss://'.length);
      const hashIdx = raw.indexOf('#');
      const name = hashIdx >= 0 ? decodeURIComponent(raw.slice(hashIdx + 1)) : `ss-${idx}`;
      const main = hashIdx >= 0 ? raw.slice(0, hashIdx) : raw;
      const atIdx = main.lastIndexOf('@');
      let method = '';
      let password = '';
      let server = '';
      let port = 0;

      if (atIdx >= 0) {
        const userPart = main.slice(0, atIdx);
        const hostPart = main.slice(atIdx + 1).split('?')[0];
        const decodedUser = userPart.includes(':') ? decodeURIComponent(userPart) : safeBase64Decode(userPart);
        const colon = decodedUser.indexOf(':');
        if (colon < 0) return { error: `第 ${idx} 条 ss:// 认证段无效` };
        method = decodedUser.slice(0, colon);
        password = decodedUser.slice(colon + 1);
        const u = new URL(`http://${hostPart}`);
        server = u.hostname;
        port = Number(u.port);
      } else {
        const decoded = safeBase64Decode(main);
        const m = decoded.match(/^([^:]+):(.+)@([^:]+):(\d+)$/);
        if (!m) return { error: `第 ${idx} 条 ss:// Base64 格式无法识别` };
        method = m[1];
        password = m[2];
        server = m[3];
        port = Number(m[4]);
      }

      return {
        proxy: {
          name: name || `ss-${idx}`,
          type: 'ss',
          server,
          port,
          cipher: method,
          password,
          udp: false,
        },
      };
    }

    // Standard URL-like schemes: anytls://, vless://, trojan://, socks5://, http://, https://
    const schemeMatch = trimmed.match(/^([a-z0-9+.-]+):\/\//i);
    if (!schemeMatch) {
      return { error: `无法识别的链接协议: ${trimmed.slice(0, 24)}` };
    }
    const scheme = schemeMatch[1].toLowerCase();
    const u = new URL(trimmed.replace(/^[a-z0-9+.-]+:\/\//i, 'https://'));
    const name = u.hash ? decodeURIComponent(u.hash.slice(1)) : `${scheme}-${idx}`;
    const server = u.hostname;
    const port = Number(u.port || (scheme === 'http' ? 80 : 443));
    const q = u.searchParams;

    if (scheme === 'anytls') {
      const proxy: ParsedProxy = {
        name,
        type: 'anytls',
        server,
        port,
        password: decodeURIComponent(u.username || u.password),
        'skip-cert-verify': q.get('insecure') === '1' || q.get('allowInsecure') === '1',
      };
      if (q.get('sni')) proxy.sni = q.get('sni');
      if (q.get('fp')) proxy['client-fingerprint'] = q.get('fp');
      return { proxy };
    }

    if (scheme === 'vless') {
      const proxy: ParsedProxy = {
        name,
        type: 'vless',
        server,
        port,
        uuid: decodeURIComponent(u.username),
        tls: q.get('security') !== 'none',
        network: q.get('type') || 'tcp',
        udp: false,
      };
      if (q.get('flow')) proxy.flow = q.get('flow');
      if (q.get('sni')) proxy.servername = q.get('sni');
      if (q.get('fp')) proxy['client-fingerprint'] = q.get('fp');
      if (q.get('security') === 'reality') {
        proxy['reality-opts'] = {
          'public-key': q.get('pbk') || '',
          'short-id': q.get('sid') || '',
        };
      }
      if (proxy.network === 'ws') {
        proxy['ws-opts'] = {
          path: q.get('path') || '/',
          headers: q.get('host') ? { Host: q.get('host') } : undefined,
        };
      }
      return { proxy };
    }

    if (scheme === 'trojan') {
      const proxy: ParsedProxy = {
        name,
        type: 'trojan',
        server,
        port,
        password: decodeURIComponent(u.username || u.password),
        'skip-cert-verify': q.get('allowInsecure') === '1',
        udp: false,
      };
      if (q.get('sni')) proxy.sni = q.get('sni');
      return { proxy };
    }

    if (scheme === 'socks5' || scheme === 'socks') {
      const proxy: ParsedProxy = {
        name,
        type: 'socks5',
        server,
        port,
        udp: false,
      };
      if (u.username) proxy.username = decodeURIComponent(u.username);
      if (u.password) proxy.password = decodeURIComponent(u.password);
      return { proxy };
    }

    if (scheme === 'http' || scheme === 'https') {
      const proxy: ParsedProxy = {
        name,
        type: 'http',
        server,
        port,
        tls: scheme === 'https',
      };
      if (u.username) proxy.username = decodeURIComponent(u.username);
      if (u.password) proxy.password = decodeURIComponent(u.password);
      return { proxy };
    }

    return { error: `暂不支持的协议: ${scheme}://` };
  } catch (e) {
    return { error: `第 ${idx} 条链接解析失败: ${(e as Error).message}` };
  }
}

const URI_SCHEME_RE = /^(anytls|vless|vmess|trojan|ss|socks5|socks|http|https):\/\//i;

/**
 * Parses user-supplied Clash/Mihomo YAML or share URI lines and enforces Cage Fail-Closed validation:
 * - At least 1 valid proxy node is required.
 * - Loopback/unspecified addresses (127.0.0.1, localhost, ::1, 0.0.0.0) are strictly rejected.
 * - DIRECT / REJECT pseudo-nodes are strictly rejected.
 */
export function parseAndValidateProxies(rawInput: string): ProxyParseResult {
  const input = rawInput.trim();
  if (!input) {
    return {
      proxies: [],
      errors: ['兜底代理配置为必填项：请粘贴 Clash/Mihomo YAML 节点片段，或单节点分享链接（支持 anytls/vless/vmess/trojan/ss/socks5/http）。'],
      warnings: [],
    };
  }

  const rawCandidates: Record<string, unknown>[] = [];
  const errors: string[] = [];
  const warnings: string[] = [];

  const lines = input
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l && !l.startsWith('#'));

  const uriLines = lines.filter((l) => URI_SCHEME_RE.test(l));

  if (uriLines.length > 0 && uriLines.length === lines.length) {
    uriLines.forEach((line, i) => {
      const res = parseShareUri(line, i + 1);
      if (res.error) errors.push(res.error);
      if (res.proxy) rawCandidates.push(res.proxy);
    });
  } else {
    try {
      const parsed = yaml.load(input);
      if (parsed && typeof parsed === 'object') {
        if (Array.isArray(parsed)) {
          for (const item of parsed) {
            if (item && typeof item === 'object') {
              rawCandidates.push(item as Record<string, unknown>);
            }
          }
        } else {
          const obj = parsed as Record<string, unknown>;
          if (Array.isArray(obj.proxies)) {
            for (const item of obj.proxies) {
              if (item && typeof item === 'object') {
                rawCandidates.push(item as Record<string, unknown>);
              }
            }
          } else if (obj.server && obj.type) {
            rawCandidates.push(obj);
          }
        }
      }
    } catch (e) {
      errors.push(`YAML 解析失败: ${(e as Error).message}`);
    }
  }

  const validProxies: ParsedProxy[] = [];
  const seenNames = new Set<string>();

  rawCandidates.forEach((cand, i) => {
    let name = String(cand.name || `fallback-${i + 1}`).trim();
    if (seenNames.has(name)) {
      name = `${name}-${i + 1}`;
    }
    seenNames.add(name);

    const type = String(cand.type || '').trim().toLowerCase();
    const server = String(cand.server || '').trim();
    const port = Number(cand.port);

    if (!type) {
      errors.push(`节点 "${name}" 缺少 type 字段`);
      return;
    }
    if (type === 'direct' || type === 'reject') {
      errors.push(`节点 "${name}" 使用了禁止的直连/空类型 "${type}"（Cage 严禁任何 DIRECT 回退）`);
      return;
    }
    if (!server) {
      errors.push(`节点 "${name}" 缺少 server 服务器地址`);
      return;
    }
    if (isForbiddenProxyHost(server)) {
      errors.push(
        `节点 "${name}" 的服务器地址 "${server}" 为本机回环/无效地址！隔离虚拟机内无法访问宿主机的 127.0.0.1/localhost，请填写真实的公网代理节点地址。`,
      );
      return;
    }
    if (!Number.isInteger(port) || port < 1 || port > 65535) {
      errors.push(`节点 "${name}" 的端口 "${String(cand.port)}" 无效（须在 1~65535 之间）`);
      return;
    }

    if (/^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(server)) {
      warnings.push(`节点 "${name}" 使用局域网地址 ${server}：离家切换外部网络后将不可达，建议同时配置一个公网兜底节点。`);
    }

    validProxies.push({
      ...cand,
      name,
      type,
      server,
      port,
    });
  });

  if (validProxies.length === 0 && errors.length === 0) {
    errors.push('未能解析出任何有效代理节点，请检查 YAML 格式（需包含 proxies: 列表）或分享链接。');
  }

  return {
    proxies: validProxies,
    errors,
    warnings,
  };
}

export const SAMPLE_PROXY_YAML = `proxies:
  - name: jp-anytls-fallback
    type: anytls
    server: jp.your-proxy.example.com
    port: 443
    password: CHANGE_ME_STRONG_PASSWORD
    sni: jp.your-proxy.example.com
    client-fingerprint: chrome
`;
