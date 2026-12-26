import yaml from 'js-yaml';
import { buildIso9660 } from './iso9660';
import type { ParsedProxy } from './proxyParser';

export type NetworkMode = 'auto' | 'local' | 'upstream';
export type IdentityPolicy = 'en_US_exit_locale' | 'follow_exit_full';

export interface SeedConfig {
  hostname: string;
  username: string;
  sshPublicKey: string;
  fallbackPassword: string;
  networkMode: NetworkMode;
  identityPolicy: IdentityPolicy;
  enableWorkspace: boolean;
  enableHostShare: boolean;
  proxies: ParsedProxy[];
}

export interface GeneratedSeedFiles {
  metaData: string;
  userData: string;
  cageConfig: string;
  isoBytes: Uint8Array;
}

export function buildSeedBundle(cfg: SeedConfig, now = new Date()): GeneratedSeedFiles {
  const hostname = (cfg.hostname || 'agent-ubuntu-01').trim().replace(/[^a-zA-Z0-9-]/g, '-');
  const username = (cfg.username || 'agent').trim().replace(/[^a-z_][a-z0-9_-]*/g, '') || 'agent';
  const instanceId = `cage-${hostname}-${Math.floor(now.getTime() / 1000)}`;

  const metaData = `instance-id: ${instanceId}\nlocal-hostname: ${hostname}\n`;

  const userObj: Record<string, unknown> = {
    name: username,
    groups: ['sudo', 'adm', 'docker'],
    shell: '/bin/bash',
    sudo: 'ALL=(ALL) NOPASSWD:ALL',
    lock_passwd: !cfg.fallbackPassword.trim(),
  };

  const sshKeys = cfg.sshPublicKey
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l.startsWith('ssh-') || l.startsWith('ecdsa-') || l.startsWith('sk-'));

  if (sshKeys.length > 0) {
    userObj.ssh_authorized_keys = sshKeys;
  }

  const cloudConfig: Record<string, unknown> = {
    hostname,
    manage_etc_hosts: true,
    users: [userObj],
    ssh_pwauth: Boolean(cfg.fallbackPassword.trim()),
    disable_root: true,
    package_update: false,
    package_upgrade: false,
    runcmd: [
      ['/usr/local/lib/cage/apply-seed.sh'],
      ['systemctl', 'restart', 'cage-netd.service'],
    ],
  };

  if (cfg.fallbackPassword.trim()) {
    cloudConfig.chpasswd = {
      expire: false,
      users: [{ name: username, password: cfg.fallbackPassword.trim(), type: 'text' }],
    };
  }

  const userData = `#cloud-config\n${yaml.dump(cloudConfig, { lineWidth: 120, noRefs: true })}`;

  const cageConfigObj = {
    version: 1,
    username,
    hostname,
    mode: cfg.networkMode,
    identity_policy: cfg.identityPolicy,
    workspace_git: cfg.enableWorkspace,
    host_share_mount: cfg.enableHostShare,
    mgmt_probe_target: 'auto',
    mgmt_probe_ports: [7777, 22, 80],
    disallowed_exit_countries: ['CN'],
    fallback_proxies: cfg.proxies,
  };

  const cageConfig = `# Generated 100% locally in browser by Cage OS Factory — NEVER uploaded\n${yaml.dump(cageConfigObj, {
    lineWidth: 120,
    noRefs: true,
  })}`;

  const isoBytes = buildIso9660(
    'CIDATA',
    [
      { name: 'meta-data', content: metaData },
      { name: 'user-data', content: userData },
      { name: 'cage-config.yaml', content: cageConfig },
    ],
    now,
  );

  return {
    metaData,
    userData,
    cageConfig,
    isoBytes,
  };
}
