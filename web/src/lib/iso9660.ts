/**
 * Pure TypeScript ISO-9660 + Rock Ridge (RRIP/SUSP) + Joliet (UCS-2BE Level 3) generator.
 * Produces standard NoCloud cloud-init seed ISOs (Volume ID: CIDATA) entirely inside the browser
 * with zero external dependencies and exact lowercase filename preservation on Linux, Windows, and macOS.
 */

const SECTOR_SIZE = 2048;

export interface IsoInputFile {
  name: string;
  content: string | Uint8Array;
}

const textEncoder = new TextEncoder();

function toBytes(content: string | Uint8Array): Uint8Array {
  return typeof content === 'string' ? textEncoder.encode(content) : content;
}

function writeUint16LE(buf: Uint8Array, off: number, val: number): void {
  buf[off] = val & 0xff;
  buf[off + 1] = (val >>> 8) & 0xff;
}

function writeUint16BE(buf: Uint8Array, off: number, val: number): void {
  buf[off] = (val >>> 8) & 0xff;
  buf[off + 1] = val & 0xff;
}

function writeUint16Both(buf: Uint8Array, off: number, val: number): void {
  writeUint16LE(buf, off, val);
  writeUint16BE(buf, off + 2, val);
}

function writeUint32LE(buf: Uint8Array, off: number, val: number): void {
  buf[off] = val & 0xff;
  buf[off + 1] = (val >>> 8) & 0xff;
  buf[off + 2] = (val >>> 16) & 0xff;
  buf[off + 3] = (val >>> 24) & 0xff;
}

function writeUint32BE(buf: Uint8Array, off: number, val: number): void {
  buf[off] = (val >>> 24) & 0xff;
  buf[off + 1] = (val >>> 16) & 0xff;
  buf[off + 2] = (val >>> 8) & 0xff;
  buf[off + 3] = val & 0xff;
}

function writeUint32Both(buf: Uint8Array, off: number, val: number): void {
  writeUint32LE(buf, off, val);
  writeUint32BE(buf, off + 4, val);
}

function writeAsciiPadded(buf: Uint8Array, off: number, len: number, text: string): void {
  buf.fill(0x20, off, off + len);
  for (let i = 0; i < Math.min(text.length, len); i++) {
    buf[off + i] = text.charCodeAt(i) & 0x7f;
  }
}

function writeUcs2BEPadded(buf: Uint8Array, off: number, byteLen: number, text: string): void {
  for (let i = 0; i < byteLen; i += 2) {
    buf[off + i] = 0x00;
    buf[off + i + 1] = 0x20;
  }
  const maxChars = Math.floor(byteLen / 2);
  for (let i = 0; i < Math.min(text.length, maxChars); i++) {
    const code = text.charCodeAt(i);
    buf[off + i * 2] = (code >>> 8) & 0xff;
    buf[off + i * 2 + 1] = code & 0xff;
  }
}

function encodeUcs2BE(text: string): Uint8Array {
  const out = new Uint8Array(text.length * 2);
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    out[i * 2] = (code >>> 8) & 0xff;
    out[i * 2 + 1] = code & 0xff;
  }
  return out;
}

function writeDecDateTime(buf: Uint8Array, off: number, d: Date): void {
  const pad = (n: number, w = 2) => String(n).padStart(w, '0');
  const s =
    pad(d.getUTCFullYear(), 4) +
    pad(d.getUTCMonth() + 1) +
    pad(d.getUTCDate()) +
    pad(d.getUTCHours()) +
    pad(d.getUTCMinutes()) +
    pad(d.getUTCSeconds()) +
    '00';
  for (let i = 0; i < 16; i++) {
    buf[off + i] = s.charCodeAt(i);
  }
  buf[off + 16] = 0; // UTC offset 0
}

function writeDirDateTime(buf: Uint8Array, off: number, d: Date): void {
  buf[off] = Math.max(0, d.getUTCFullYear() - 1900);
  buf[off + 1] = d.getUTCMonth() + 1;
  buf[off + 2] = d.getUTCDate();
  buf[off + 3] = d.getUTCHours();
  buf[off + 4] = d.getUTCMinutes();
  buf[off + 5] = d.getUTCSeconds();
  buf[off + 6] = 0;
}

/** Build a valid ISO-9660 Level 1 (8.3) identifier with ;1 version suffix. */
function makeIso83Name(name: string, index: number): string {
  const clean = name.toUpperCase().replace(/[^A-Z0-9._]/g, '_');
  const dot = clean.lastIndexOf('.');
  let base = dot >= 0 ? clean.slice(0, dot) : clean;
  let ext = dot >= 0 ? clean.slice(dot + 1) : '';
  base = base.replace(/\./g, '_').slice(0, 8) || `FILE${index}`;
  ext = ext.replace(/\./g, '_').slice(0, 3);
  return ext ? `${base}.${ext};1` : `${base}.;1`;
}

/** Build Rock Ridge PX (POSIX file attributes) System Use entry (44 bytes). */
function buildRockRidgePX(isDir: boolean, inode: number): Uint8Array {
  const px = new Uint8Array(44);
  px[0] = 0x50; // 'P'
  px[1] = 0x58; // 'X'
  px[2] = 44;   // length
  px[3] = 1;    // version
  const mode = isDir ? 0o040555 : 0o100444;
  writeUint32Both(px, 4, mode);
  writeUint32Both(px, 12, isDir ? 2 : 1); // links
  writeUint32Both(px, 20, 0);             // uid
  writeUint32Both(px, 28, 0);             // gid
  writeUint32Both(px, 36, inode);         // serial
  return px;
}

/** Build Rock Ridge NM (Alternate Name) System Use entry for exact lowercase filename. */
function buildRockRidgeNM(name: string): Uint8Array {
  const nameBytes = textEncoder.encode(name);
  const nm = new Uint8Array(5 + nameBytes.length);
  nm[0] = 0x4e; // 'N'
  nm[1] = 0x4d; // 'M'
  nm[2] = nm.length;
  nm[3] = 1;    // version
  nm[4] = 0;    // flags
  nm.set(nameBytes, 5);
  return nm;
}

/** Build SUSP SP (Sharing Protocol Indicator) + RRIP ER entry for root "." record. */
function buildRootSuspEntries(): Uint8Array {
  // SP: 7 bytes
  const sp = new Uint8Array([0x53, 0x50, 7, 1, 0xbe, 0xef, 0]);
  const id = textEncoder.encode('RRIP_1991A');
  const desc = textEncoder.encode('THE ROCK RIDGE INTERCHANGE PROTOCOL PROVIDES SUPPORT FOR POSIX FILE SYSTEM SEMANTICS');
  const src = textEncoder.encode('PLEASE CONTACT DISC PUBLISHER FOR SPECIFICATION SOURCE.');
  const erLen = 8 + id.length + desc.length + src.length;
  const er = new Uint8Array(erLen);
  er[0] = 0x45; // 'E'
  er[1] = 0x52; // 'R'
  er[2] = erLen;
  er[3] = 1;
  er[4] = id.length;
  er[5] = desc.length;
  er[6] = src.length;
  er[7] = 1; // extension version
  let pos = 8;
  er.set(id, pos);
  pos += id.length;
  er.set(desc, pos);
  pos += desc.length;
  er.set(src, pos);

  const px = buildRockRidgePX(true, 1);
  const combined = new Uint8Array(sp.length + px.length + er.length);
  combined.set(sp, 0);
  combined.set(px, sp.length);
  combined.set(er, sp.length + px.length);
  return combined;
}

function buildDirectoryRecord(opts: {
  extentLBA: number;
  dataLength: number;
  date: Date;
  isDir: boolean;
  fileIdentifier: Uint8Array;
  systemUse?: Uint8Array;
}): Uint8Array {
  const idLen = opts.fileIdentifier.length;
  const padAfterId = idLen % 2 === 0 ? 1 : 0;
  const suLen = opts.systemUse ? opts.systemUse.length : 0;
  let totalLen = 33 + idLen + padAfterId + suLen;
  if (totalLen % 2 === 1) {
    totalLen += 1;
  }
  if (totalLen > 255) {
    throw new Error(`Directory record exceeds 255 bytes (${totalLen})`);
  }

  const rec = new Uint8Array(totalLen);
  rec[0] = totalLen;
  rec[1] = 0; // extended attribute length
  writeUint32Both(rec, 2, opts.extentLBA);
  writeUint32Both(rec, 10, opts.dataLength);
  writeDirDateTime(rec, 18, opts.date);
  rec[25] = opts.isDir ? 0x02 : 0x00;
  rec[26] = 0;
  rec[27] = 0;
  writeUint16Both(rec, 28, 1); // volume sequence number
  rec[32] = idLen;
  rec.set(opts.fileIdentifier, 33);
  if (opts.systemUse && suLen > 0) {
    rec.set(opts.systemUse, 33 + idLen + padAfterId);
  }
  return rec;
}

function packDirectorySectors(records: Uint8Array[]): Uint8Array {
  // Place records sequentially, never crossing a 2048-byte sector boundary
  const sectors: Uint8Array[] = [new Uint8Array(SECTOR_SIZE)];
  let offset = 0;
  for (const rec of records) {
    if (offset + rec.length > SECTOR_SIZE) {
      sectors.push(new Uint8Array(SECTOR_SIZE));
      offset = 0;
    }
    sectors[sectors.length - 1].set(rec, offset);
    offset += rec.length;
  }
  const out = new Uint8Array(sectors.length * SECTOR_SIZE);
  sectors.forEach((sec, idx) => out.set(sec, idx * SECTOR_SIZE));
  return out;
}

function buildPathTable(rootLBA: number, bigEndian: boolean): Uint8Array {
  // Root-only path table entry: len=1, extAttr=0, extentLBA=4 bytes, parentDir=1 (2 bytes), name=0x00, pad=0x00 => 10 bytes
  const pt = new Uint8Array(10);
  pt[0] = 1;
  pt[1] = 0;
  if (bigEndian) {
    writeUint32BE(pt, 2, rootLBA);
    writeUint16BE(pt, 6, 1);
  } else {
    writeUint32LE(pt, 2, rootLBA);
    writeUint16LE(pt, 6, 1);
  }
  pt[8] = 0x00;
  pt[9] = 0x00;
  return pt;
}

/**
 * Generates an ISO-9660 + Rock Ridge + Joliet image containing the provided root-level files.
 * Default volumeId is "CIDATA" for NoCloud cloud-init discovery.
 */
export function buildIso9660(volumeId: string, files: IsoInputFile[], now = new Date()): Uint8Array {
  const cleanVolId = (volumeId || 'CIDATA').toUpperCase().slice(0, 32);

  // Sort files lexicographically by name (ISO-9660 requirement)
  const prepared = files
    .map((f, idx) => ({
      name: f.name,
      isoName: makeIso83Name(f.name, idx + 1),
      data: toBytes(f.content),
    }))
    .sort((a, b) => a.isoName.localeCompare(b.isoName));

  // Layout (sector numbers):
  // 0..15 : System Area (zeros)
  // 16    : Primary Volume Descriptor (PVD)
  // 17    : Supplementary Volume Descriptor (Joliet SVD)
  // 18    : Volume Descriptor Set Terminator
  // 19    : PVD L-Path Table
  // 20    : PVD M-Path Table
  // 21    : Joliet L-Path Table
  // 22    : Joliet M-Path Table
  // 23..  : PVD Root Directory (with Rock Ridge SUSP/PX/NM)
  // next  : Joliet Root Directory (UCS-2BE)
  // next  : File extents

  const pvdLPathLBA = 19;
  const pvdMPathLBA = 20;
  const jolLPathLBA = 21;
  const jolMPathLBA = 22;
  const pvdRootLBA = 23;

  // First pass: calculate root directory sizes using placeholder LBAs
  const buildPvdRoot = (rootSize: number, fileLBAs: number[]): Uint8Array => {
    const recs: Uint8Array[] = [];
    recs.push(
      buildDirectoryRecord({
        extentLBA: pvdRootLBA,
        dataLength: rootSize,
        date: now,
        isDir: true,
        fileIdentifier: new Uint8Array([0x00]),
        systemUse: buildRootSuspEntries(),
      }),
    );
    recs.push(
      buildDirectoryRecord({
        extentLBA: pvdRootLBA,
        dataLength: rootSize,
        date: now,
        isDir: true,
        fileIdentifier: new Uint8Array([0x01]),
        systemUse: buildRockRidgePX(true, 1),
      }),
    );
    prepared.forEach((f, idx) => {
      const px = buildRockRidgePX(false, idx + 2);
      const nm = buildRockRidgeNM(f.name);
      const su = new Uint8Array(px.length + nm.length);
      su.set(px, 0);
      su.set(nm, px.length);
      recs.push(
        buildDirectoryRecord({
          extentLBA: fileLBAs[idx],
          dataLength: f.data.length,
          date: now,
          isDir: false,
          fileIdentifier: textEncoder.encode(f.isoName),
          systemUse: su,
        }),
      );
    });
    return packDirectorySectors(recs);
  };

  const buildJolietRoot = (jolRootLBA: number, rootSize: number, fileLBAs: number[]): Uint8Array => {
    const recs: Uint8Array[] = [];
    recs.push(
      buildDirectoryRecord({
        extentLBA: jolRootLBA,
        dataLength: rootSize,
        date: now,
        isDir: true,
        fileIdentifier: new Uint8Array([0x00]),
      }),
    );
    recs.push(
      buildDirectoryRecord({
        extentLBA: jolRootLBA,
        dataLength: rootSize,
        date: now,
        isDir: true,
        fileIdentifier: new Uint8Array([0x01]),
      }),
    );
    const jolSorted = prepared
      .map((f, idx) => ({ f, lba: fileLBAs[idx] }))
      .sort((a, b) => a.f.name.localeCompare(b.f.name));
    for (const item of jolSorted) {
      recs.push(
        buildDirectoryRecord({
          extentLBA: item.lba,
          dataLength: item.f.data.length,
          date: now,
          isDir: false,
          fileIdentifier: encodeUcs2BE(`${item.f.name};1`),
        }),
      );
    }
    return packDirectorySectors(recs);
  };

  const dummyLBAs = prepared.map(() => 0);
  const pvdRootMeasure = buildPvdRoot(SECTOR_SIZE, dummyLBAs);
  const pvdRootSectors = pvdRootMeasure.length / SECTOR_SIZE;
  const jolRootLBA = pvdRootLBA + pvdRootSectors;

  const jolRootMeasure = buildJolietRoot(jolRootLBA, SECTOR_SIZE, dummyLBAs);
  const jolRootSectors = jolRootMeasure.length / SECTOR_SIZE;

  // Assign file extent LBAs
  let nextLBA = jolRootLBA + jolRootSectors;
  const fileLBAs: number[] = [];
  for (const f of prepared) {
    fileLBAs.push(nextLBA);
    const sectorsNeeded = Math.max(1, Math.ceil(f.data.length / SECTOR_SIZE));
    nextLBA += sectorsNeeded;
  }

  const totalSectors = nextLBA;

  // Final directory buffers with exact sizes and LBAs
  const pvdRootBuf = buildPvdRoot(pvdRootSectors * SECTOR_SIZE, fileLBAs);
  const jolRootBuf = buildJolietRoot(jolRootLBA, jolRootSectors * SECTOR_SIZE, fileLBAs);

  const pvdLPath = buildPathTable(pvdRootLBA, false);
  const pvdMPath = buildPathTable(pvdRootLBA, true);
  const jolLPath = buildPathTable(jolRootLBA, false);
  const jolMPath = buildPathTable(jolRootLBA, true);

  // Allocate full ISO image
  const iso = new Uint8Array(totalSectors * SECTOR_SIZE);

  // Sector 16: Primary Volume Descriptor (PVD)
  const pvd = iso.subarray(16 * SECTOR_SIZE, 17 * SECTOR_SIZE);
  pvd[0] = 1; // Primary Volume Descriptor
  writeAsciiPadded(pvd, 1, 5, 'CD001');
  pvd[6] = 1; // version
  writeAsciiPadded(pvd, 8, 32, 'LINUX');
  writeAsciiPadded(pvd, 40, 32, cleanVolId);
  writeUint32Both(pvd, 80, totalSectors);
  writeUint16Both(pvd, 120, 1); // volume set size
  writeUint16Both(pvd, 124, 1); // volume sequence number
  writeUint16Both(pvd, 128, SECTOR_SIZE);
  writeUint32Both(pvd, 132, pvdLPath.length);
  writeUint32LE(pvd, 140, pvdLPathLBA);
  writeUint32BE(pvd, 148, pvdMPathLBA);
  const pvdRootEntry = buildDirectoryRecord({
    extentLBA: pvdRootLBA,
    dataLength: pvdRootBuf.length,
    date: now,
    isDir: true,
    fileIdentifier: new Uint8Array([0x00]),
  });
  pvd.set(pvdRootEntry, 156);
  writeAsciiPadded(pvd, 190, 128, cleanVolId);
  writeAsciiPadded(pvd, 318, 128, 'CAGE-OS-FACTORY');
  writeAsciiPadded(pvd, 446, 128, 'BROWSER ZERO-KNOWLEDGE GENERATOR');
  writeAsciiPadded(pvd, 574, 128, 'CAGE-OS-FACTORY WEB');
  writeAsciiPadded(pvd, 702, 37, '');
  writeAsciiPadded(pvd, 739, 37, '');
  writeAsciiPadded(pvd, 776, 37, '');
  writeDecDateTime(pvd, 813, now);
  writeDecDateTime(pvd, 830, now);
  pvd.fill(0x30, 847, 863);
  pvd[863] = 0;
  pvd.fill(0x30, 864, 880);
  pvd[880] = 0;
  pvd[881] = 1; // file structure version

  // Sector 17: Supplementary Volume Descriptor (Joliet UCS-2 Level 3)
  const svd = iso.subarray(17 * SECTOR_SIZE, 18 * SECTOR_SIZE);
  svd[0] = 2; // Supplementary Volume Descriptor
  writeAsciiPadded(svd, 1, 5, 'CD001');
  svd[6] = 1;
  writeUcs2BEPadded(svd, 8, 32, 'LINUX');
  writeUcs2BEPadded(svd, 40, 32, cleanVolId);
  writeUint32Both(svd, 80, totalSectors);
  // Joliet Level 3 escape sequence: %/E
  svd[88] = 0x25;
  svd[89] = 0x2f;
  svd[90] = 0x45;
  writeUint16Both(svd, 120, 1);
  writeUint16Both(svd, 124, 1);
  writeUint16Both(svd, 128, SECTOR_SIZE);
  writeUint32Both(svd, 132, jolLPath.length);
  writeUint32LE(svd, 140, jolLPathLBA);
  writeUint32BE(svd, 148, jolMPathLBA);
  const jolRootEntry = buildDirectoryRecord({
    extentLBA: jolRootLBA,
    dataLength: jolRootBuf.length,
    date: now,
    isDir: true,
    fileIdentifier: new Uint8Array([0x00]),
  });
  svd.set(jolRootEntry, 156);
  writeUcs2BEPadded(svd, 190, 128, cleanVolId);
  writeUcs2BEPadded(svd, 318, 128, 'CAGE-OS-FACTORY');
  writeUcs2BEPadded(svd, 446, 128, 'BROWSER ZERO-KNOWLEDGE GENERATOR');
  writeUcs2BEPadded(svd, 574, 128, 'CAGE-OS-FACTORY WEB');
  writeDecDateTime(svd, 813, now);
  writeDecDateTime(svd, 830, now);
  svd.fill(0x30, 847, 863);
  svd[863] = 0;
  svd.fill(0x30, 864, 880);
  svd[880] = 0;
  svd[881] = 1;

  // Sector 18: Volume Descriptor Set Terminator
  const term = iso.subarray(18 * SECTOR_SIZE, 19 * SECTOR_SIZE);
  term[0] = 255;
  writeAsciiPadded(term, 1, 5, 'CD001');
  term[6] = 1;

  // Path tables
  iso.set(pvdLPath, pvdLPathLBA * SECTOR_SIZE);
  iso.set(pvdMPath, pvdMPathLBA * SECTOR_SIZE);
  iso.set(jolLPath, jolLPathLBA * SECTOR_SIZE);
  iso.set(jolMPath, jolMPathLBA * SECTOR_SIZE);

  // Root directories
  iso.set(pvdRootBuf, pvdRootLBA * SECTOR_SIZE);
  iso.set(jolRootBuf, jolRootLBA * SECTOR_SIZE);

  // File payloads
  prepared.forEach((f, idx) => {
    iso.set(f.data, fileLBAs[idx] * SECTOR_SIZE);
  });

  return iso;
}
