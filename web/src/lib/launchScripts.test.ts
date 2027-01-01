import { describe, expect, it } from 'vitest';
import {
  generateHyperVBat,
  generateHyperVPowerShell,
  generateHyperVResetPowerShell,
  generateKVMLaunchScript,
  generateKVMRotateScript,
  generateMacScript,
  generateVMwareVmx,
  generateWindowsUnattendXml,
} from './launchScripts';
import { generateFingerprint } from './fingerprint';
import { buildSeedBundle } from './seedBuilder';

describe('launchScripts — Hyper-V Start-CageVM-HyperV.ps1 & Reset-CageVM-HyperV.ps1', () => {
  it('prioritizes ClashForge-LAN switch, preserves External switches, supports -SwitchName/-MacAddress/-BiosGuid, and wraps IPv4 with @(...)', () => {
    const ps1 = generateHyperVPowerShell({
      vmName: 'agent-lab-01',
      username: 'agent',
      arch: 'amd64',
      cpuCount: 4,
      memoryGB: 4,
      macAddress: '04:d4:c4:12:34:56',
      biosGuid: '12345678-1234-4abc-9def-1234567890ab',
    });

    // Parameter pass-through
    expect(ps1).toContain('[string]$SwitchName = ""');
    expect(ps1).toContain('[string]$VmName = "agent-lab-01"');
    expect(ps1).toContain('[string]$MacAddress = "04:d4:c4:12:34:56"');
    expect(ps1).toContain('[string]$BiosGuid = "12345678-1234-4abc-9def-1234567890ab"');

    // Array wrapping for IPv4 collection in PowerShell 5.1
    expect(ps1).toContain('$ips = @((Get-VMNetworkAdapter -VMName $VmName).IPAddresses');
    expect(ps1).toContain('if ($ips.Count -gt 0)');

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

  it('generates Windows PowerShell 5.1 compatible Reset-CageVM-HyperV.ps1 with Fast & Fresh modes and honest SMBIOS disclosure', () => {
    const fp = generateFingerprint({ boardId: 'asus-b850i', audioDisplayId: 'steinberg-2880' });
    const resetPs1 = generateHyperVResetPowerShell({
      vmName: 'agent-lab-01',
      username: 'agent',
      mode: 'fast',
      fingerprint: fp,
      cleanClaude: true,
      cleanBrowser: false,
      cleanCaches: true,
    });

    // Must use CRLF line endings exclusively and zero PS7+ operators
    expect(resetPs1.endsWith('\r\n')).toBe(true);
    expect(resetPs1.replace(/\r\n/g, '')).not.toContain('\n');
    expect(resetPs1).not.toMatch(/\?\?/);
    expect(resetPs1).not.toMatch(/\?\./);
    expect(resetPs1).not.toMatch(/\s&&\s/);
    expect(resetPs1).not.toMatch(/\s\|\|\s/);

    // Must include @(...) array wrapping for IPv4, static MAC rotation, WMI BIOSGUID rotation, Fast/Fresh modes
    expect(resetPs1).toContain('[ValidateSet("Fast", "Fresh")]');
    expect(resetPs1).toContain('Set-VMNetworkAdapter -VMName $VmName -StaticMacAddress $cleanMac');
    expect(resetPs1).toContain('Msvm_VirtualSystemSettingData');
    expect(resetPs1).toContain('$vssd.BIOSGUID');
    expect(resetPs1).toContain('sudo cage-net reset-identity');
    expect(resetPs1).toContain('$ips = @((Get-VMNetworkAdapter -VMName $VmName).IPAddresses');
    expect(resetPs1).toContain('Microsoft Corporation');
    expect(resetPs1).toContain('Linux KVM/QEMU');
    expect(resetPs1).toContain('/etc/cage-net/fallback.yaml');
  });

  it('maintains strict Windows PowerShell 5.1 compatibility on Start-CageVM-HyperV.ps1 (CRLF, no PS7-only operators)', () => {
    const ps1 = generateHyperVPowerShell({
      vmName: 'agent-ubuntu-01',
      username: 'agent',
      arch: 'amd64',
    });

    expect(ps1.endsWith('\r\n')).toBe(true);
    expect(ps1.replace(/\r\n/g, '')).not.toContain('\n');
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

  it('generates full-strength Linux KVM/QEMU Start-CageVM-KVM.sh and Rotate-CageVM-KVM.sh', () => {
    const fp = generateFingerprint({ boardId: 'asus-b850i', audioDisplayId: 'steinberg-2880' });
    const startKvm = generateKVMLaunchScript({
      vmName: fp.hostname,
      username: fp.username,
      arch: 'amd64',
      cpuCount: 4,
      memoryGB: 8,
      fingerprint: fp,
    });
    expect(startKvm).toContain('#!/usr/bin/env bash');
    expect(startKvm).toContain('-uuid "$FP_UUID"');
    expect(startKvm).toContain('-smbios "$SMBIOS_T1"');
    expect(startKvm).toContain('-smbios "$SMBIOS_T2"');
    expect(startKvm).toContain('-smbios "$SMBIOS_T3"');
    expect(startKvm).toContain('ROG STRIX B850-I GAMING WIFI');
    expect(startKvm).toContain('Steinberg UR22C · 2880x1800');
    expect(startKvm).toContain('bridge');
    expect(startKvm).toContain('macvtap');
    expect(startKvm).toContain('virtiofs');
    expect(startKvm).toContain('virtfs');

    const rotateKvm = generateKVMRotateScript({
      vmName: fp.hostname,
      username: fp.username,
      mode: 'fresh',
      fingerprint: fp,
      cleanClaude: true,
    });
    expect(rotateKvm).toContain('#!/usr/bin/env bash');
    expect(rotateKvm).toContain('MODE="${MODE:-fresh}"');
    expect(rotateKvm).toContain('sudo cage-net reset-identity');
    expect(rotateKvm).toContain('qemu-img create -f qcow2 -F qcow2 -b "$BASE_IMAGE" "$VM_DISK"');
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

describe('seedBuilder — dynamic gateway & initial fingerprint config', () => {
  it('writes mgmt_probe_target: auto, hostname, and machine_id without hardcoding 192.168.10.1', () => {
    const bundle = buildSeedBundle({
      hostname: 'b850ilt-7k3m9a',
      username: 'kai32',
      machineId: 'abcdef0123456789abcdef0123456789',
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

    expect(bundle.cageConfig).toContain('hostname: b850ilt-7k3m9a');
    expect(bundle.cageConfig).toContain('username: kai32');
    expect(bundle.cageConfig).toContain('machine_id: abcdef0123456789abcdef0123456789');
    expect(bundle.cageConfig).toContain('mgmt_probe_target: auto');
    expect(bundle.cageConfig).toContain('7777');
    expect(bundle.cageConfig).toContain('22');
    expect(bundle.cageConfig).toContain('80');
    expect(bundle.cageConfig).not.toContain('192.168.10.1');
  });
});
