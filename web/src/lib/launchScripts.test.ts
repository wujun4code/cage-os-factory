import { describe, expect, it } from 'vitest';
import {
  generateHyperVBat,
  generateHyperVPowerShell,
  generateMacScript,
  generateVMwareVmx,
  generateWindowsUnattendXml,
} from './launchScripts';
import { buildSeedBundle } from './seedBuilder';

describe('launchScripts — Hyper-V Start-CageVM-HyperV.ps1', () => {
  it('prioritizes ClashForge-LAN switch, preserves External switches, and supports -SwitchName override', () => {
    const ps1 = generateHyperVPowerShell({
      vmName: 'agent-lab-01',
      username: 'agent',
      arch: 'amd64',
      cpuCount: 4,
      memoryGB: 4,
    });

    // Parameter pass-through
    expect(ps1).toContain('[string]$SwitchName = ""');
    expect(ps1).toContain('[string]$VmName = "agent-lab-01"');

    // ClashForge-LAN detection & prioritized recommendation label
    expect(ps1).toContain('$_.Name -eq "ClashForge-LAN"');
    expect(ps1).toContain('[推荐：本地 ClashForge 虚拟路由器实验室]');
    expect(ps1).toContain('http://192.168.77.1:7777');

    // ClashForge-LAN added to $candidates BEFORE External switches
    const labIdx = ps1.indexOf('if ($clashForgeSw)');
    const extIdx = ps1.indexOf('foreach ($sw in $extSwitches)');
    expect(labIdx).toBeGreaterThan(-1);
    expect(extIdx).toBeGreaterThan(labIdx);

    // External switches preserved for real home router usage
    expect(ps1).toContain('$_.SwitchType -eq "External"');
    expect(ps1).toContain('[外部交换机 - 连接真实家庭路由器]');
  });

  it('maintains strict Windows PowerShell 5.1 compatibility (CRLF, no PS7-only operators)', () => {
    const ps1 = generateHyperVPowerShell({
      vmName: 'agent-ubuntu-01',
      username: 'agent',
      arch: 'amd64',
    });

    // Must use CRLF line endings exclusively
    expect(ps1.endsWith('\r\n')).toBe(true);
    const stripped = ps1.replace(/\r\n/g, '');
    expect(stripped).not.toContain('\n');

    // Must not use PowerShell 7+ operators (null-coalescing ??, pipeline chain && / ||, null-conditional ?.)
    expect(ps1).not.toMatch(/\?\?/);
    expect(ps1).not.toMatch(/\?\./);
    expect(ps1).not.toMatch(/\s&&\s/);
    expect(ps1).not.toMatch(/\s\|\|\s/);
  });

  it('prints the full VM address when Hyper-V reports a single IPv4', () => {
    const ps1 = generateHyperVPowerShell({ vmName: 'agent-ubuntu-01', username: 'agent', arch: 'amd64' });

    // PowerShell 5.1 unwraps a one-item pipeline to a string, whose [0] is just the first character
    const assignment = ps1.split('\r\n').find((l) => l.trimStart().startsWith('$ips ='));
    expect(assignment).toMatch(/\$ips = @\(\(Get-VMNetworkAdapter .*\)$/);
    expect(ps1).toContain('if ($ips.Count -gt 0) {');
    expect(ps1).not.toContain('if ($ips) {');
  });

  it('generates valid .bat, .vmx, mac script, and autounattend.xml', () => {
    const bat = generateHyperVBat();
    expect(bat).toContain('Start-CageVM-HyperV.ps1');
    expect(bat.endsWith('\r\n')).toBe(true);

    const vmx = generateVMwareVmx({ vmName: 'agent-vm', username: 'agent', arch: 'amd64' });
    expect(vmx).toContain('displayName = "agent-vm"');

    const mac = generateMacScript({ vmName: 'agent-mac', username: 'agent', arch: 'arm64' });
    expect(mac).toContain('qemu-system-aarch64');

    const xml = generateWindowsUnattendXml({ hostname: 'agent-win11', username: 'agent' });
    expect(xml).toContain('<ComputerName>agent-win11</ComputerName>');
  });
});

describe('seedBuilder — dynamic gateway config', () => {
  it('writes mgmt_probe_target: auto and mgmt_probe_ports [7777, 22, 80] without hardcoding 192.168.10.1', () => {
    const bundle = buildSeedBundle({
      hostname: 'agent-lab-01',
      username: 'agent',
      sshPublicKey: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey1234567890 agent@host',
      fallbackPassword: '',
      networkMode: 'auto',
      identityPolicy: 'en_US_exit_locale',
      enableWorkspace: true,
      enableHostShare: true,
      proxies: [
        {
          name: 'jp-edge',
          type: 'anytls',
          server: '203.0.113.10',
          port: 443,
          password: 'secret',
        },
      ],
    });

    expect(bundle.cageConfig).toContain('mgmt_probe_target: auto');
    expect(bundle.cageConfig).toContain('7777');
    expect(bundle.cageConfig).toContain('22');
    expect(bundle.cageConfig).toContain('80');
    expect(bundle.cageConfig).not.toContain('192.168.10.1');
  });
});
