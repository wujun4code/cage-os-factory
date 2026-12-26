import { describe, expect, it } from 'vitest';
import { parseAndValidateProxies, SAMPLE_PROXY_YAML } from './proxyParser';

describe('proxyParser', () => {
  it('parses valid Clash YAML', () => {
    const res = parseAndValidateProxies(SAMPLE_PROXY_YAML);
    expect(res.errors).toHaveLength(0);
    expect(res.proxies).toHaveLength(1);
    expect(res.proxies[0].type).toBe('anytls');
    expect(res.proxies[0].server).toBe('jp.your-proxy.example.com');
    expect(res.proxies[0].port).toBe(443);
  });

  it('parses share URIs across anytls, vless, vmess, trojan, ss, socks5, and http', () => {
    const vmessJson = btoa(
      JSON.stringify({ v: '2', ps: 'sg-vmess', add: 'sg.example.net', port: '443', id: '11111111-1111-1111-1111-111111111111', aid: '0', net: 'ws', tls: 'tls' }),
    );
    const ssAuth = btoa('aes-256-gcm:mysecret');

    const links = [
      'anytls://pass123@jp.example.net:443/?sni=jp.example.net#jp-anytls',
      'vless://11111111-1111-1111-1111-111111111111@us.example.net:443?security=tls&sni=us.example.net#us-vless',
      `vmess://${vmessJson}`,
      'trojan://trpass@de.example.net:443?sni=de.example.net#de-trojan',
      `ss://${ssAuth}@uk.example.net:8388#uk-ss`,
      'socks5://user:pass@198.51.100.10:1080#my-socks',
      'http://user:pass@198.51.100.11:8080#my-http',
    ].join('\n');

    const res = parseAndValidateProxies(links);
    expect(res.errors).toHaveLength(0);
    expect(res.proxies).toHaveLength(7);
    expect(res.proxies.map((p) => p.type)).toEqual([
      'anytls',
      'vless',
      'vmess',
      'trojan',
      'ss',
      'socks5',
      'http',
    ]);
  });

  it('strictly rejects 127.0.0.1, localhost, ::1, and DIRECT', () => {
    for (const bad of [
      'socks5://127.0.0.1:7890#local',
      'http://localhost:7890#local',
      'proxies:\n  - name: loop\n    type: socks5\n    server: "::1"\n    port: 7890',
      'proxies:\n  - name: bypass\n    type: direct\n    server: 1.2.3.4\n    port: 443',
    ]) {
      const res = parseAndValidateProxies(bad);
      expect(res.proxies).toHaveLength(0);
      expect(res.errors.length).toBeGreaterThan(0);
    }
  });

  it('rejects empty input', () => {
    const res = parseAndValidateProxies('   ');
    expect(res.proxies).toHaveLength(0);
    expect(res.errors.length).toBeGreaterThan(0);
  });
});
