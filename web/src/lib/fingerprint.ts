export interface SMBIOSType1 {
  manufacturer: string;
  product: string;
  version: string;
  serial: string;
  uuid: string;
  sku: string;
  family: string;
}

export interface SMBIOSType2 {
  manufacturer: string;
  product: string;
  version: string;
  serial: string;
  assetTag: string;
}

export interface SMBIOSType3 {
  manufacturer: string;
  type: number;
  version: string;
  serial: string;
  assetTag: string;
}

export interface AudioDisplayPreset {
  id: string;
  audioDevice: string;
  resolution: string;
  width: number;
  height: number;
  summary: string;
  qemuAudio: string;
  qemuDisplay: string;
}

export interface MotherboardPreset {
  id: string;
  label: string;
  hostPrefix: string;
  systemVendor: string;
  systemProduct: string;
  systemVersion: string;
  sku: string;
  family: string;
  boardVendor: string;
  boardProduct: string;
  boardVersion: string;
  chassisVendor: string;
  chassisVersion: string;
  serialPrefix: string;
  boardSerialPrefix: string;
}

export interface HardwareFingerprint {
  hostname: string;
  username: string;
  machineId: string;
  uuid: string;
  macAddress: string;
  macVendor: string;
  boardId: string;
  smbios: {
    system: SMBIOSType1;
    baseboard: SMBIOSType2;
    chassis: SMBIOSType3;
  };
  audioDisplayId: string;
  audioDisplay: AudioDisplayPreset;
}

export const MOTHERBOARD_PRESETS: MotherboardPreset[] = [
  {
    id: 'asus-b850i',
    label: 'ASUS ROG STRIX B850-I GAMING WIFI',
    hostPrefix: 'b850ilt',
    systemVendor: 'ASUSTeK COMPUTER INC.',
    systemProduct: 'ROG STRIX B850-I GAMING WIFI',
    systemVersion: 'Rev 1.xx',
    sku: '90MB1JS0-M0EAY0',
    family: 'ROG STRIX',
    boardVendor: 'ASUSTeK COMPUTER INC.',
    boardProduct: 'ROG STRIX B850-I GAMING WIFI',
    boardVersion: 'Rev 1.xx',
    chassisVendor: 'ASUS',
    chassisVersion: 'Rev 1.0',
    serialPrefix: 'S9M0CX',
    boardSerialPrefix: '240938',
  },
  {
    id: 'asus-b760m',
    label: 'ASUS TUF GAMING B760M-PLUS WIFI',
    hostPrefix: 'b760tuf',
    systemVendor: 'ASUSTeK COMPUTER INC.',
    systemProduct: 'TUF GAMING B760M-PLUS WIFI',
    systemVersion: 'Rev 1.xx',
    sku: '90MB1ER0-M0EAY0',
    family: 'TUF GAMING',
    boardVendor: 'ASUSTeK COMPUTER INC.',
    boardProduct: 'TUF GAMING B760M-PLUS WIFI',
    boardVersion: 'Rev 1.xx',
    chassisVendor: 'ASUS',
    chassisVersion: 'Rev 1.0',
    serialPrefix: 'S7M0CY',
    boardSerialPrefix: '231145',
  },
  {
    id: 'msi-b650-tomahawk',
    label: 'MSI MAG B650 TOMAHAWK WIFI',
    hostPrefix: 'b650tom',
    systemVendor: 'Micro-Star International Co., Ltd.',
    systemProduct: 'MS-7D75',
    systemVersion: '1.0',
    sku: '7D75-001R',
    family: 'MAG Series',
    boardVendor: 'Micro-Star International Co., Ltd.',
    boardProduct: 'MAG B650 TOMAHAWK WIFI (MS-7D75)',
    boardVersion: '1.0',
    chassisVendor: 'Micro-Star International Co., Ltd.',
    chassisVersion: '1.0',
    serialPrefix: '07D7511_',
    boardSerialPrefix: '07D7511_N',
  },
  {
    id: 'msi-z790-pro',
    label: 'MSI PRO Z790-A MAX WIFI',
    hostPrefix: 'z790pro',
    systemVendor: 'Micro-Star International Co., Ltd.',
    systemProduct: 'MS-7E07',
    systemVersion: '2.0',
    sku: '7E07-003R',
    family: 'PRO Series',
    boardVendor: 'Micro-Star International Co., Ltd.',
    boardProduct: 'PRO Z790-A MAX WIFI (MS-7E07)',
    boardVersion: '2.0',
    chassisVendor: 'Micro-Star International Co., Ltd.',
    chassisVersion: '2.0',
    serialPrefix: '07E0721_',
    boardSerialPrefix: '07E0721_M',
  },
  {
    id: 'gigabyte-b650-aorus',
    label: 'Gigabyte B650 AORUS ELITE AX',
    hostPrefix: 'b650ael',
    systemVendor: 'Gigabyte Technology Co., Ltd.',
    systemProduct: 'B650 AORUS ELITE AX',
    systemVersion: '1.2',
    sku: 'B650-AORUS-ELITE-AX',
    family: 'AORUS',
    boardVendor: 'Gigabyte Technology Co., Ltd.',
    boardProduct: 'B650 AORUS ELITE AX',
    boardVersion: 'x.x',
    chassisVendor: 'Gigabyte Technology Co., Ltd.',
    chassisVersion: '1.0',
    serialPrefix: 'SN2418',
    boardSerialPrefix: 'MB2418',
  },
  {
    id: 'gigabyte-z790-ud',
    label: 'Gigabyte Z790 UD AC',
    hostPrefix: 'z790ud',
    systemVendor: 'Gigabyte Technology Co., Ltd.',
    systemProduct: 'Z790 UD AC',
    systemVersion: '1.0',
    sku: 'Z790-UD-AC',
    family: 'Ultra Durable',
    boardVendor: 'Gigabyte Technology Co., Ltd.',
    boardProduct: 'Z790 UD AC',
    boardVersion: 'x.x',
    chassisVendor: 'Gigabyte Technology Co., Ltd.',
    chassisVersion: '1.0',
    serialPrefix: 'SN2406',
    boardSerialPrefix: 'MB2406',
  },
  {
    id: 'asrock-b650m-pro',
    label: 'ASRock B650M Pro RS',
    hostPrefix: 'b650prs',
    systemVendor: 'ASRock',
    systemProduct: 'B650M Pro RS',
    systemVersion: '1.0',
    sku: '90-MXBLP0-A0UAYZ',
    family: 'Pro Series',
    boardVendor: 'ASRock',
    boardProduct: 'B650M Pro RS',
    boardVersion: '1.0',
    chassisVendor: 'ASRock',
    chassisVersion: '1.0',
    serialPrefix: 'E80-',
    boardSerialPrefix: 'M80-',
  },
  {
    id: 'asrock-x670e-steel',
    label: 'ASRock X670E Steel Legend',
    hostPrefix: 'x670stl',
    systemVendor: 'ASRock',
    systemProduct: 'X670E Steel Legend',
    systemVersion: '1.0',
    sku: '90-MXBJ40-A0UAYZ',
    family: 'Steel Legend',
    boardVendor: 'ASRock',
    boardProduct: 'X670E Steel Legend',
    boardVersion: '1.0',
    chassisVendor: 'ASRock',
    chassisVersion: '1.0',
    serialPrefix: 'E90-',
    boardSerialPrefix: 'M90-',
  },
];

export const CONSUMER_NIC_OUIS: Array<{ prefix: string; vendor: string }> = [
  { prefix: '00:1b:21', vendor: 'Intel Corporate' },
  { prefix: '68:05:ca', vendor: 'Intel Corporate' },
  { prefix: 'a4:bf:01', vendor: 'Intel Corporate' },
  { prefix: '3c:fd:fe', vendor: 'Intel Corporate' },
  { prefix: '04:d4:c4', vendor: 'ASUSTek Computer' },
  { prefix: 'f4:6d:04', vendor: 'ASUSTek Computer' },
  { prefix: 'd8:cb:8a', vendor: 'Micro-Star Intl' },
  { prefix: '30:9c:23', vendor: 'Micro-Star Intl' },
  { prefix: '2c:f0:5d', vendor: 'Micro-Star Intl' },
  { prefix: 'b4:2e:99', vendor: 'Giga-Byte Technology' },
  { prefix: '18:c0:4d', vendor: 'Giga-Byte Technology' },
  { prefix: '70:85:c2', vendor: 'ASRock Incorporation' },
  { prefix: 'a8:a1:59', vendor: 'ASRock Incorporation' },
  { prefix: '00:e0:4c', vendor: 'Realtek Semiconductor' },
];

export const AUDIO_DISPLAY_PRESETS: AudioDisplayPreset[] = [
  {
    id: 'steinberg-2880',
    audioDevice: 'Steinberg UR22C',
    resolution: '2880x1800',
    width: 2880,
    height: 1800,
    summary: 'Steinberg UR22C · 2880x1800',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=2880,yres=1800',
  },
  {
    id: 'focusrite-2560',
    audioDevice: 'Focusrite Scarlett 2i2',
    resolution: '2560x1440',
    width: 2560,
    height: 1440,
    summary: 'Focusrite Scarlett 2i2 · 2560x1440',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=2560,yres=1440',
  },
  {
    id: 'realtek-4k',
    audioDevice: 'Realtek ALC1220-VB',
    resolution: '3840x2160',
    width: 3840,
    height: 2160,
    summary: 'Realtek ALC1220-VB · 3840x2160',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=3840,yres=2160',
  },
  {
    id: 'realtek-2560x1600',
    audioDevice: 'Realtek ALC4080',
    resolution: '2560x1600',
    width: 2560,
    height: 1600,
    summary: 'Realtek ALC4080 · 2560x1600',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=2560,yres=1600',
  },
  {
    id: 'audient-uw',
    audioDevice: 'Audient iD14 MKII',
    resolution: '3440x1440',
    width: 3440,
    height: 1440,
    summary: 'Audient iD14 MKII · 3440x1440',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=3440,yres=1440',
  },
  {
    id: 'motu-1080',
    audioDevice: 'MOTU M2',
    resolution: '1920x1080',
    width: 1920,
    height: 1080,
    summary: 'MOTU M2 · 1920x1080',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=1920,yres=1080',
  },
  {
    id: 'ua-volt-2880',
    audioDevice: 'Universal Audio Volt 2',
    resolution: '2880x1800',
    width: 2880,
    height: 1800,
    summary: 'Universal Audio Volt 2 · 2880x1800',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=2880,yres=1800',
  },
  {
    id: 'schiit-4k',
    audioDevice: 'Schiit Modi+',
    resolution: '3840x2160',
    width: 3840,
    height: 2160,
    summary: 'Schiit Modi+ · 3840x2160',
    qemuAudio: 'ich9-intel-hda',
    qemuDisplay: 'virtio-vga,xres=3840,yres=2160',
  },
];

const REALISTIC_USER_PREFIXES = [
  'kai', 'casey', 'alex', 'devon', 'samir', 'noah',
  'riley', 'morgan', 'jordan', 'quinn', 'taylor', 'parker',
  'ethan', 'lucas', 'mia', 'chloe', 'owen', 'leo',
];

const FORBIDDEN_HYPERVISOR_OUIS: Record<string, string> = {
  '00:15:5d': 'Microsoft Hyper-V',
  '52:54:00': 'QEMU/KVM',
  '00:0c:29': 'VMware',
  '00:50:56': 'VMware',
  '00:05:69': 'VMware',
  '08:00:27': 'VirtualBox',
  '00:16:3e': 'Xen',
  '00:1c:42': 'Parallels',
};

const FORBIDDEN_HYPERVISOR_TERMS = [
  'qemu', 'kvm', 'hyper-v', 'hyperv', 'microsoft', 'vmware',
  'virtualbox', 'vbox', 'bochs', 'xen', 'parallels', 'innotek',
  'red hat', 'redhat', 'seabios', 'ovmf', 'standard pc', 'virtual',
];

function randomBytes(length: number): Uint8Array {
  const arr = new Uint8Array(length);
  if (typeof globalThis.crypto !== 'undefined' && globalThis.crypto.getRandomValues) {
    globalThis.crypto.getRandomValues(arr);
  } else {
    for (let i = 0; i < length; i++) {
      arr[i] = Math.floor(Math.random() * 256);
    }
  }
  return arr;
}

function pickRandom<T>(items: T[]): T {
  const b = randomBytes(2);
  const idx = ((b[0] << 8) | b[1]) % items.length;
  return items[idx];
}

function randomFromAlphabet(alphabet: string, length: number): string {
  const bytes = randomBytes(length);
  let out = '';
  for (let i = 0; i < length; i++) {
    out += alphabet[bytes[i] % alphabet.length];
  }
  return out;
}

export function generateUuidV4(): string {
  const b = randomBytes(16);
  b[6] = (b[6] & 0x0f) | 0x40;
  b[8] = (b[8] & 0x3f) | 0x80;
  const hex = Array.from(b, (v) => v.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}

export function generateMachineId(): string {
  const b = randomBytes(16);
  if (b.every((v) => v === 0)) {
    b[0] = 0x4a;
    b[15] = 0x9c;
  }
  return Array.from(b, (v) => v.toString(16).padStart(2, '0')).join('');
}

export function generateConsumerMac(): { macAddress: string; macVendor: string } {
  const nic = pickRandom(CONSUMER_NIC_OUIS);
  const tail = randomBytes(3);
  if (tail[0] === 0 && tail[1] === 0 && tail[2] === 0) tail[2] = 1;
  if (tail[0] === 0xff && tail[1] === 0xff && tail[2] === 0xff) tail[2] = 0xfe;
  const suffix = Array.from(tail, (v) => v.toString(16).padStart(2, '0')).join(':');
  return {
    macAddress: `${nic.prefix}:${suffix}`,
    macVendor: nic.vendor,
  };
}

export function generateRealisticUsername(): string {
  const prefix = pickRandom(REALISTIC_USER_PREFIXES);
  const b = randomBytes(1);
  const num = (b[0] % 89) + 11;
  return `${prefix}${String(num).padStart(2, '0')}`;
}

export function generateFingerprint(opts?: {
  boardId?: string;
  audioDisplayId?: string;
  keepUsername?: string;
}): HardwareFingerprint {
  const board =
    (opts?.boardId && MOTHERBOARD_PRESETS.find((b) => b.id === opts.boardId)) ||
    pickRandom(MOTHERBOARD_PRESETS);
  const audioDisplay =
    (opts?.audioDisplayId && AUDIO_DISPLAY_PRESETS.find((a) => a.id === opts.audioDisplayId)) ||
    pickRandom(AUDIO_DISPLAY_PRESETS);
  const { macAddress, macVendor } = generateConsumerMac();
  const uuid = generateUuidV4();
  const machineId = generateMachineId();
  const hostname = `${board.hostPrefix}-${randomFromAlphabet('abcdefghjkmnpqrstuvwxyz23456789', 6)}`;
  const username = opts?.keepUsername?.trim() || generateRealisticUsername();
  const asset = randomFromAlphabet('0123456789', 6);

  return {
    hostname,
    username,
    machineId,
    uuid,
    macAddress,
    macVendor,
    boardId: board.id,
    smbios: {
      system: {
        manufacturer: board.systemVendor,
        product: board.systemProduct,
        version: board.systemVersion,
        serial: board.serialPrefix + randomFromAlphabet('ABCDEFGHJKLMNPQRSTUVWXYZ0123456789', 8),
        uuid,
        sku: board.sku,
        family: board.family,
      },
      baseboard: {
        manufacturer: board.boardVendor,
        product: board.boardProduct,
        version: board.boardVersion,
        serial: board.boardSerialPrefix + randomFromAlphabet('0123456789', 8),
        assetTag: `MB-${asset}`,
      },
      chassis: {
        manufacturer: board.chassisVendor,
        type: 3,
        version: board.chassisVersion,
        serial: `CH-${randomFromAlphabet('ABCDEFGHJKLMNPQRSTUVWXYZ0123456789', 8)}`,
        assetTag: `AT-${asset}`,
      },
    },
    audioDisplayId: audioDisplay.id,
    audioDisplay,
  };
}

export function validateMacAddress(mac: string): { valid: boolean; error?: string } {
  const norm = mac.trim().toLowerCase().replace(/-/g, ':');
  if (!/^([0-9a-f]{2}:){5}[0-9a-f]{2}$/.test(norm)) {
    return { valid: false, error: 'MAC 格式无效（应为 xx:xx:xx:xx:xx:xx）' };
  }
  const firstOctet = parseInt(norm.slice(0, 2), 16);
  if ((firstOctet & 1) !== 0) {
    return { valid: false, error: 'MAC 首字节最低位必须为 0（单播地址）' };
  }
  if (norm === '00:00:00:00:00:00' || norm === 'ff:ff:ff:ff:ff:ff') {
    return { valid: false, error: 'MAC 不能为全零或广播地址' };
  }
  const oui = norm.slice(0, 8);
  if (FORBIDDEN_HYPERVISOR_OUIS[oui]) {
    return { valid: false, error: `禁止使用虚拟化厂商 OUI ${oui} (${FORBIDDEN_HYPERVISOR_OUIS[oui]})` };
  }
  return { valid: true };
}

export function validateMachineId(id: string): boolean {
  const norm = id.trim().toLowerCase();
  return /^[0-9a-f]{32}$/.test(norm) && norm !== '0'.repeat(32);
}

export function validateUuid(id: string): boolean {
  return /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(id.trim());
}

export function detectHypervisorLeaks(fp: HardwareFingerprint): string[] {
  const fields: Record<string, string> = {
    hostname: fp.hostname,
    username: fp.username,
    macVendor: fp.macVendor,
    'system.manufacturer': fp.smbios.system.manufacturer,
    'system.product': fp.smbios.system.product,
    'system.serial': fp.smbios.system.serial,
    'baseboard.manufacturer': fp.smbios.baseboard.manufacturer,
    'baseboard.product': fp.smbios.baseboard.product,
    'baseboard.serial': fp.smbios.baseboard.serial,
    'chassis.manufacturer': fp.smbios.chassis.manufacturer,
    'audioDisplay.summary': fp.audioDisplay.summary,
  };
  const leaks: string[] = [];
  for (const [k, v] of Object.entries(fields)) {
    const low = v.toLowerCase();
    for (const term of FORBIDDEN_HYPERVISOR_TERMS) {
      if (low.includes(term)) {
        leaks.push(`${k} contains "${term}"`);
        break;
      }
    }
  }
  const macCheck = validateMacAddress(fp.macAddress);
  if (!macCheck.valid && macCheck.error) {
    leaks.push(macCheck.error);
  }
  return leaks;
}

export function escapeQemuSmbios(val: string): string {
  return val.replace(/,/g, ',,');
}

export function formatQemuSmbiosArgs(fp: HardwareFingerprint): string[] {
  const t1 = fp.smbios.system;
  const t2 = fp.smbios.baseboard;
  const t3 = fp.smbios.chassis;
  return [
    `-uuid ${fp.uuid}`,
    `-smbios type=1,manufacturer=${escapeQemuSmbios(t1.manufacturer)},product=${escapeQemuSmbios(t1.product)},version=${escapeQemuSmbios(t1.version)},serial=${escapeQemuSmbios(t1.serial)},uuid=${escapeQemuSmbios(fp.uuid)},sku=${escapeQemuSmbios(t1.sku)},family=${escapeQemuSmbios(t1.family)}`,
    `-smbios type=2,manufacturer=${escapeQemuSmbios(t2.manufacturer)},product=${escapeQemuSmbios(t2.product)},version=${escapeQemuSmbios(t2.version)},serial=${escapeQemuSmbios(t2.serial)},asset=${escapeQemuSmbios(t2.assetTag)}`,
    `-smbios type=3,manufacturer=${escapeQemuSmbios(t3.manufacturer)},type=${t3.type || 3},version=${escapeQemuSmbios(t3.version)},serial=${escapeQemuSmbios(t3.serial)},asset=${escapeQemuSmbios(t3.assetTag)}`,
  ];
}
