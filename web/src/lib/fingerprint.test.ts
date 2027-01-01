import { describe, expect, it } from 'vitest';
import {
  AUDIO_DISPLAY_PRESETS,
  detectHypervisorLeaks,
  formatQemuSmbiosArgs,
  generateFingerprint,
  MOTHERBOARD_PRESETS,
  validateMacAddress,
  validateMachineId,
  validateUuid,
} from './fingerprint';

describe('fingerprint — realistic consumer hardware generator', () => {
  it('generates 50 distinct consumer profiles with zero hypervisor strings and valid identifiers', () => {
    const seenUuids = new Set<string>();
    const seenMacs = new Set<string>();

    for (let i = 0; i < 50; i++) {
      const fp = generateFingerprint();
      expect(detectHypervisorLeaks(fp)).toEqual([]);
      expect(validateUuid(fp.uuid)).toBe(true);
      expect(validateMachineId(fp.machineId)).toBe(true);
      expect(validateMacAddress(fp.macAddress).valid).toBe(true);
      expect(fp.hostname).toMatch(/^[a-z0-9]+-[a-z0-9]{6}$/);
      expect(fp.username).toMatch(/^[a-z]+[0-9]{2}$/);
      expect(fp.audioDisplay.summary).toContain('·');
      seenUuids.add(fp.uuid);
      seenMacs.add(fp.macAddress);

      const args = formatQemuSmbiosArgs(fp).join(' ');
      expect(args).toContain(`-uuid ${fp.uuid}`);
      expect(args).toContain('-smbios type=1,');
      expect(args).toContain('-smbios type=2,');
      expect(args).toContain('-smbios type=3,');
      expect(args.toLowerCase()).not.toMatch(/qemu|kvm|hyper-v|microsoft|vmware|virtualbox|virtual/);
    }

    expect(seenUuids.size).toBeGreaterThanOrEqual(48);
    expect(seenMacs.size).toBeGreaterThanOrEqual(48);
  });

  it('rejects Hyper-V, QEMU, VMware, VirtualBox, and multicast MAC addresses', () => {
    expect(validateMacAddress('00:15:5d:12:34:56').valid).toBe(false);
    expect(validateMacAddress('52:54:00:ab:cd:ef').valid).toBe(false);
    expect(validateMacAddress('00:0c:29:11:22:33').valid).toBe(false);
    expect(validateMacAddress('08:00:27:44:55:66').valid).toBe(false);
    expect(validateMacAddress('01:1b:21:11:22:33').valid).toBe(false);
    expect(validateMacAddress('00:1b:21:4a:9c:12').valid).toBe(true);
  });

  it('supports deterministic motherboard and audio/display presets and escapes QEMU SMBIOS commas', () => {
    const msi = MOTHERBOARD_PRESETS.find((b) => b.id === 'msi-b650-tomahawk')!;
    const steinberg = AUDIO_DISPLAY_PRESETS.find((a) => a.id === 'steinberg-2880')!;
    const fp = generateFingerprint({
      boardId: msi.id,
      audioDisplayId: steinberg.id,
      keepUsername: 'kai32',
    });

    expect(fp.username).toBe('kai32');
    expect(fp.audioDisplay.summary).toBe('Steinberg UR22C · 2880x1800');
    const args = formatQemuSmbiosArgs(fp).join(' ');
    expect(args).toContain('Micro-Star International Co.,, Ltd.');
  });
});
