import { describe, expect, it } from 'vitest';
import { buildIso9660 } from './iso9660';
import { buildSeedBundle } from './seedBuilder';

const SECTOR = 2048;

function readAscii(buf: Uint8Array, off: number, len: number): string {
  return new TextDecoder('ascii').decode(buf.subarray(off, off + len)).trim();
}

function readUcs2BE(buf: Uint8Array, off: number, len: number): string {
  let out = '';
  for (let i = 0; i < len; i += 2) {
    const code = (buf[off + i] << 8) | buf[off + i + 1];
    out += String.fromCharCode(code);
  }
  return out.trim();
}

function readUint32LE(buf: Uint8Array, off: number): number {
  return (buf[off] | (buf[off + 1] << 8) | (buf[off + 2] << 16) | (buf[off + 3] << 24)) >>> 0;
}

describe('ISO-9660 + Rock Ridge + Joliet generator', () => {
  it('builds a spec-compliant CIDATA seed ISO and extracts exact files via Rock Ridge & Joliet', () => {
    const bundle = buildSeedBundle({
      hostname: 'agent-ubuntu-01',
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

    const iso = bundle.isoBytes;
    expect(iso.length % SECTOR).toBe(0);
    expect(iso.length).toBeGreaterThan(25 * SECTOR);

    // 1. Verify Primary Volume Descriptor (Sector 16)
    const pvd = iso.subarray(16 * SECTOR, 17 * SECTOR);
    expect(pvd[0]).toBe(1);
    expect(readAscii(pvd, 1, 5)).toBe('CD001');
    expect(readAscii(pvd, 40, 32)).toBe('CIDATA');
    expect(readUint32LE(pvd, 80)).toBe(iso.length / SECTOR);

    // 2. Verify Joliet Supplementary Volume Descriptor (Sector 17)
    const svd = iso.subarray(17 * SECTOR, 18 * SECTOR);
    expect(svd[0]).toBe(2);
    expect(readAscii(svd, 1, 5)).toBe('CD001');
    expect(readUcs2BE(svd, 40, 32)).toBe('CIDATA');
    expect(svd[88]).toBe(0x25);
    expect(svd[89]).toBe(0x2f);
    expect(svd[90]).toBe(0x45);

    // 3. Verify Volume Descriptor Set Terminator (Sector 18)
    const term = iso.subarray(18 * SECTOR, 19 * SECTOR);
    expect(term[0]).toBe(255);
    expect(readAscii(term, 1, 5)).toBe('CD001');

    // 4. Parse PVD Root Directory + Rock Ridge NM entries and verify byte-exact file contents
    const pvdRootLBA = readUint32LE(pvd, 156 + 2);
    const pvdRootLen = readUint32LE(pvd, 156 + 10);
    const pvdRoot = iso.subarray(pvdRootLBA * SECTOR, pvdRootLBA * SECTOR + pvdRootLen);

    const extractedRockRidge = new Map<string, string>();
    let offset = 0;
    while (offset < pvdRoot.length) {
      const recLen = pvdRoot[offset];
      if (recLen === 0) break;
      const flags = pvdRoot[offset + 25];
      const fileLBA = readUint32LE(pvdRoot, offset + 2);
      const fileSize = readUint32LE(pvdRoot, offset + 10);
      const idLen = pvdRoot[offset + 32];
      const padAfterId = idLen % 2 === 0 ? 1 : 0;

      if ((flags & 0x02) === 0) {
        // Parse Rock Ridge System Use area for NM entry
        let suOff = offset + 33 + idLen + padAfterId;
        const recEnd = offset + recLen;
        let rrName = '';
        while (suOff + 4 <= recEnd) {
          const sig = String.fromCharCode(pvdRoot[suOff], pvdRoot[suOff + 1]);
          const suLen = pvdRoot[suOff + 2];
          if (suLen === 0) break;
          if (sig === 'NM') {
            rrName = new TextDecoder().decode(pvdRoot.subarray(suOff + 5, suOff + suLen));
          }
          suOff += suLen;
        }
        const payload = new TextDecoder().decode(iso.subarray(fileLBA * SECTOR, fileLBA * SECTOR + fileSize));
        extractedRockRidge.set(rrName, payload);
      }
      offset += recLen;
    }

    expect(extractedRockRidge.get('meta-data')).toBe(bundle.metaData);
    expect(extractedRockRidge.get('user-data')).toBe(bundle.userData);
    expect(extractedRockRidge.get('cage-config.yaml')).toBe(bundle.cageConfig);

    // 5. Parse Joliet Root Directory (UCS-2BE) and verify filenames match
    const jolRootLBA = readUint32LE(svd, 156 + 2);
    const jolRootLen = readUint32LE(svd, 156 + 10);
    const jolRoot = iso.subarray(jolRootLBA * SECTOR, jolRootLBA * SECTOR + jolRootLen);

    const jolietNames: string[] = [];
    let jOff = 0;
    while (jOff < jolRoot.length) {
      const recLen = jolRoot[jOff];
      if (recLen === 0) break;
      const flags = jolRoot[jOff + 25];
      const idLen = jolRoot[jOff + 32];
      if ((flags & 0x02) === 0) {
        jolietNames.push(readUcs2BE(jolRoot, jOff + 33, idLen));
      }
      jOff += recLen;
    }
    expect(jolietNames).toEqual(['cage-config.yaml;1', 'meta-data;1', 'user-data;1']);
  });

  it('handles multi-sector files cleanly', () => {
    const bigText = 'A'.repeat(5000);
    const iso = buildIso9660('CIDATA', [{ name: 'big.txt', content: bigText }]);
    expect(iso.length % SECTOR).toBe(0);
    expect(new TextDecoder().decode(iso)).toContain(bigText);
  });
});
