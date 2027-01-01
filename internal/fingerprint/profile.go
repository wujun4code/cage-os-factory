package fingerprint

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SMBIOSType1 holds SMBIOS Type 1 (System Information) fields.
type SMBIOSType1 struct {
	Manufacturer string `json:"manufacturer"`
	Product      string `json:"product"`
	Version      string `json:"version"`
	Serial       string `json:"serial"`
	UUID         string `json:"uuid"`
	SKU          string `json:"sku"`
	Family       string `json:"family"`
}

// SMBIOSType2 holds SMBIOS Type 2 (Baseboard Information) fields.
type SMBIOSType2 struct {
	Manufacturer string `json:"manufacturer"`
	Product      string `json:"product"`
	Version      string `json:"version"`
	Serial       string `json:"serial"`
	AssetTag     string `json:"asset_tag"`
}

// SMBIOSType3 holds SMBIOS Type 3 (Chassis Information) fields.
type SMBIOSType3 struct {
	Manufacturer string `json:"manufacturer"`
	Type         int    `json:"type"`
	Version      string `json:"version"`
	Serial       string `json:"serial"`
	AssetTag     string `json:"asset_tag"`
}

// SMBIOSProfile groups Type 1, Type 2, and Type 3 hardware descriptors.
type SMBIOSProfile struct {
	System    SMBIOSType1 `json:"system"`
	Baseboard SMBIOSType2 `json:"baseboard"`
	Chassis   SMBIOSType3 `json:"chassis"`
}

// AudioDisplayPreset describes realistic desktop audio & display characteristics.
type AudioDisplayPreset struct {
	AudioDevice string `json:"audio_device"`
	Resolution  string `json:"resolution"`
	Width       int    `json:"width"`
	Height      int    `json:"height"`
	Summary     string `json:"summary"`
	QEMUAudio   string `json:"qemu_audio"`
	QEMUDisplay string `json:"qemu_display"`
}

// Profile is a complete realistic machine identity & hardware fingerprint.
type Profile struct {
	Hostname     string             `json:"hostname"`
	Username     string             `json:"username"`
	MachineID    string             `json:"machine_id"`
	UUID         string             `json:"uuid"`
	MACAddress   string             `json:"mac_address"`
	MACVendor    string             `json:"mac_vendor"`
	SMBIOS       SMBIOSProfile      `json:"smbios"`
	AudioDisplay AudioDisplayPreset `json:"audio_display"`
}

// InspectReport captures the current host's visible hardware/OS identifiers and hypervisor leak checks.
type InspectReport struct {
	Hostname        string   `json:"hostname"`
	MachineID       string   `json:"machine_id"`
	MACAddress      string   `json:"mac_address,omitempty"`
	SystemVendor    string   `json:"system_vendor,omitempty"`
	ProductName     string   `json:"product_name,omitempty"`
	BoardVendor     string   `json:"board_vendor,omitempty"`
	BoardName       string   `json:"board_name,omitempty"`
	BIOSVendor      string   `json:"bios_vendor,omitempty"`
	ProductUUID     string   `json:"product_uuid,omitempty"`
	HypervisorLeaks []string `json:"hypervisor_leaks"`
	Clean           bool     `json:"clean"`
}

type boardTemplate struct {
	HostPrefix        string
	SystemVendor      string
	SystemProduct     string
	SystemVersion     string
	SKU               string
	Family            string
	BoardVendor       string
	BoardProduct      string
	BoardVersion      string
	ChassisVendor     string
	ChassisVersion    string
	SerialPrefix      string
	BoardSerialPrefix string
}

type nicOUI struct {
	Prefix [3]byte
	Vendor string
}

var boardTemplates = []boardTemplate{
	{
		HostPrefix:        "b850ilt",
		SystemVendor:      "ASUSTeK COMPUTER INC.",
		SystemProduct:     "ROG STRIX B850-I GAMING WIFI",
		SystemVersion:     "Rev 1.xx",
		SKU:               "90MB1JS0-M0EAY0",
		Family:            "ROG STRIX",
		BoardVendor:       "ASUSTeK COMPUTER INC.",
		BoardProduct:      "ROG STRIX B850-I GAMING WIFI",
		BoardVersion:      "Rev 1.xx",
		ChassisVendor:     "ASUS",
		ChassisVersion:    "Rev 1.0",
		SerialPrefix:      "S9M0CX",
		BoardSerialPrefix: "240938",
	},
	{
		HostPrefix:        "b760tuf",
		SystemVendor:      "ASUSTeK COMPUTER INC.",
		SystemProduct:     "TUF GAMING B760M-PLUS WIFI",
		SystemVersion:     "Rev 1.xx",
		SKU:               "90MB1ER0-M0EAY0",
		Family:            "TUF GAMING",
		BoardVendor:       "ASUSTeK COMPUTER INC.",
		BoardProduct:      "TUF GAMING B760M-PLUS WIFI",
		BoardVersion:      "Rev 1.xx",
		ChassisVendor:     "ASUS",
		ChassisVersion:    "Rev 1.0",
		SerialPrefix:      "S7M0CY",
		BoardSerialPrefix: "231145",
	},
	{
		HostPrefix:        "b650tom",
		SystemVendor:      "Micro-Star International Co., Ltd.",
		SystemProduct:     "MS-7D75",
		SystemVersion:     "1.0",
		SKU:               "7D75-001R",
		Family:            "MAG Series",
		BoardVendor:       "Micro-Star International Co., Ltd.",
		BoardProduct:      "MAG B650 TOMAHAWK WIFI (MS-7D75)",
		BoardVersion:      "1.0",
		ChassisVendor:     "Micro-Star International Co., Ltd.",
		ChassisVersion:    "1.0",
		SerialPrefix:      "07D7511_",
		BoardSerialPrefix: "07D7511_N",
	},
	{
		HostPrefix:        "z790pro",
		SystemVendor:      "Micro-Star International Co., Ltd.",
		SystemProduct:     "MS-7E07",
		SystemVersion:     "2.0",
		SKU:               "7E07-003R",
		Family:            "PRO Series",
		BoardVendor:       "Micro-Star International Co., Ltd.",
		BoardProduct:      "PRO Z790-A MAX WIFI (MS-7E07)",
		BoardVersion:      "2.0",
		ChassisVendor:     "Micro-Star International Co., Ltd.",
		ChassisVersion:    "2.0",
		SerialPrefix:      "07E0721_",
		BoardSerialPrefix: "07E0721_M",
	},
	{
		HostPrefix:        "b650ael",
		SystemVendor:      "Gigabyte Technology Co., Ltd.",
		SystemProduct:     "B650 AORUS ELITE AX",
		SystemVersion:     "1.2",
		SKU:               "B650-AORUS-ELITE-AX",
		Family:            "AORUS",
		BoardVendor:       "Gigabyte Technology Co., Ltd.",
		BoardProduct:      "B650 AORUS ELITE AX",
		BoardVersion:      "x.x",
		ChassisVendor:     "Gigabyte Technology Co., Ltd.",
		ChassisVersion:    "1.0",
		SerialPrefix:      "SN2418",
		BoardSerialPrefix: "MB2418",
	},
	{
		HostPrefix:        "z790ud",
		SystemVendor:      "Gigabyte Technology Co., Ltd.",
		SystemProduct:     "Z790 UD AC",
		SystemVersion:     "1.0",
		SKU:               "Z790-UD-AC",
		Family:            "Ultra Durable",
		BoardVendor:       "Gigabyte Technology Co., Ltd.",
		BoardProduct:      "Z790 UD AC",
		BoardVersion:      "x.x",
		ChassisVendor:     "Gigabyte Technology Co., Ltd.",
		ChassisVersion:    "1.0",
		SerialPrefix:      "SN2406",
		BoardSerialPrefix: "MB2406",
	},
	{
		HostPrefix:        "b650prs",
		SystemVendor:      "ASRock",
		SystemProduct:     "B650M Pro RS",
		SystemVersion:     "1.0",
		SKU:               "90-MXBLP0-A0UAYZ",
		Family:            "Pro Series",
		BoardVendor:       "ASRock",
		BoardProduct:      "B650M Pro RS",
		BoardVersion:      "1.0",
		ChassisVendor:     "ASRock",
		ChassisVersion:    "1.0",
		SerialPrefix:      "E80-",
		BoardSerialPrefix: "M80-",
	},
	{
		HostPrefix:        "x670stl",
		SystemVendor:      "ASRock",
		SystemProduct:     "X670E Steel Legend",
		SystemVersion:     "1.0",
		SKU:               "90-MXBJ40-A0UAYZ",
		Family:            "Steel Legend",
		BoardVendor:       "ASRock",
		BoardProduct:      "X670E Steel Legend",
		BoardVersion:      "1.0",
		ChassisVendor:     "ASRock",
		ChassisVersion:    "1.0",
		SerialPrefix:      "E90-",
		BoardSerialPrefix: "M90-",
	},
}

// Consumer desktop/motherboard NIC vendor OUIs (strictly unicast + globally unique, zero hypervisor OUIs).
var consumerNICOUIs = []nicOUI{
	{Prefix: [3]byte{0x00, 0x1b, 0x21}, Vendor: "Intel Corporate"},
	{Prefix: [3]byte{0x68, 0x05, 0xca}, Vendor: "Intel Corporate"},
	{Prefix: [3]byte{0xa4, 0xbf, 0x01}, Vendor: "Intel Corporate"},
	{Prefix: [3]byte{0x3c, 0xfd, 0xfe}, Vendor: "Intel Corporate"},
	{Prefix: [3]byte{0x04, 0xd4, 0xc4}, Vendor: "ASUSTek Computer"},
	{Prefix: [3]byte{0xf4, 0x6d, 0x04}, Vendor: "ASUSTek Computer"},
	{Prefix: [3]byte{0xd8, 0xcb, 0x8a}, Vendor: "Micro-Star Intl"},
	{Prefix: [3]byte{0x30, 0x9c, 0x23}, Vendor: "Micro-Star Intl"},
	{Prefix: [3]byte{0x2c, 0xf0, 0x5d}, Vendor: "Micro-Star Intl"},
	{Prefix: [3]byte{0xb4, 0x2e, 0x99}, Vendor: "Giga-Byte Technology"},
	{Prefix: [3]byte{0x18, 0xc0, 0x4d}, Vendor: "Giga-Byte Technology"},
	{Prefix: [3]byte{0x70, 0x85, 0xc2}, Vendor: "ASRock Incorporation"},
	{Prefix: [3]byte{0xa8, 0xa1, 0x59}, Vendor: "ASRock Incorporation"},
	{Prefix: [3]byte{0x00, 0xe0, 0x4c}, Vendor: "Realtek Semiconductor"},
}

var forbiddenHypervisorOUIs = map[string]string{
	"00:15:5d": "Microsoft Hyper-V",
	"52:54:00": "QEMU/KVM",
	"00:0c:29": "VMware",
	"00:50:56": "VMware",
	"00:05:69": "VMware",
	"08:00:27": "VirtualBox",
	"00:16:3e": "Xen",
	"00:1c:42": "Parallels",
}

var forbiddenHypervisorTerms = []string{
	"qemu",
	"kvm",
	"hyper-v",
	"hyperv",
	"microsoft",
	"vmware",
	"virtualbox",
	"vbox",
	"bochs",
	"xen",
	"parallels",
	"innotek",
	"red hat",
	"redhat",
	"seabios",
	"ovmf",
	"standard pc",
	"virtual",
	"tianocore",
	"edk ii",
}

var realisticUserNames = []string{
	"kai", "casey", "alex", "devon", "samir", "noah",
	"riley", "morgan", "jordan", "quinn", "taylor", "parker",
	"ethan", "lucas", "mia", "chloe", "owen", "leo",
	"evan", "maya", "liam", "nora", "cole", "jade",
}

var audioDisplayPresets = []AudioDisplayPreset{
	{
		AudioDevice: "Steinberg UR22C",
		Resolution:  "2880x1800",
		Width:       2880,
		Height:      1800,
		Summary:     "Steinberg UR22C · 2880x1800",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=2880,yres=1800",
	},
	{
		AudioDevice: "Focusrite Scarlett 2i2",
		Resolution:  "2560x1440",
		Width:       2560,
		Height:      1440,
		Summary:     "Focusrite Scarlett 2i2 · 2560x1440",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=2560,yres=1440",
	},
	{
		AudioDevice: "Realtek ALC1220-VB",
		Resolution:  "3840x2160",
		Width:       3840,
		Height:      2160,
		Summary:     "Realtek ALC1220-VB · 3840x2160",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=3840,yres=2160",
	},
	{
		AudioDevice: "Realtek ALC4080",
		Resolution:  "2560x1600",
		Width:       2560,
		Height:      1600,
		Summary:     "Realtek ALC4080 · 2560x1600",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=2560,yres=1600",
	},
	{
		AudioDevice: "Audient iD14 MKII",
		Resolution:  "3440x1440",
		Width:       3440,
		Height:      1440,
		Summary:     "Audient iD14 MKII · 3440x1440",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=3440,yres=1440",
	},
	{
		AudioDevice: "MOTU M2",
		Resolution:  "1920x1080",
		Width:       1920,
		Height:      1080,
		Summary:     "MOTU M2 · 1920x1080",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=1920,yres=1080",
	},
	{
		AudioDevice: "Universal Audio Volt 2",
		Resolution:  "2880x1800",
		Width:       2880,
		Height:      1800,
		Summary:     "Universal Audio Volt 2 · 2880x1800",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=2880,yres=1800",
	},
	{
		AudioDevice: "Schiit Modi+",
		Resolution:  "3840x2160",
		Width:       3840,
		Height:      2160,
		Summary:     "Schiit Modi+ · 3840x2160",
		QEMUAudio:   "ich9-intel-hda",
		QEMUDisplay: "virtio-vga,xres=3840,yres=2160",
	},
}

var (
	reHostname  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	reMachineID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	reUUID      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	reUsername  = regexp.MustCompile(`^[a-z][a-z0-9_-]{1,31}$`)
)

// Generate creates a fresh realistic hardware fingerprint using crypto/rand.
func Generate() (Profile, error) {
	return GenerateFromReader(rand.Reader)
}

// GenerateFromReader creates a realistic hardware fingerprint reading entropy from r.
func GenerateFromReader(r io.Reader) (Profile, error) {
	if r == nil {
		r = rand.Reader
	}

	boardIdx, err := randIndex(r, len(boardTemplates))
	if err != nil {
		return Profile{}, err
	}
	board := boardTemplates[boardIdx]

	nicIdx, err := randIndex(r, len(consumerNICOUIs))
	if err != nil {
		return Profile{}, err
	}
	nic := consumerNICOUIs[nicIdx]

	audioIdx, err := randIndex(r, len(audioDisplayPresets))
	if err != nil {
		return Profile{}, err
	}
	audio := audioDisplayPresets[audioIdx]

	userIdx, err := randIndex(r, len(realisticUserNames))
	if err != nil {
		return Profile{}, err
	}
	userNum, err := randIndex(r, 89)
	if err != nil {
		return Profile{}, err
	}
	username := fmt.Sprintf("%s%02d", realisticUserNames[userIdx], userNum+11)

	hostSuffix, err := randAlphaNumLower(r, 6)
	if err != nil {
		return Profile{}, err
	}
	hostname := fmt.Sprintf("%s-%s", board.HostPrefix, hostSuffix)

	uuidStr, err := generateUUIDv4(r)
	if err != nil {
		return Profile{}, err
	}

	machineID, err := generateMachineID(r)
	if err != nil {
		return Profile{}, err
	}

	mac, err := generateMAC(r, nic.Prefix)
	if err != nil {
		return Profile{}, err
	}

	sysSerialSuffix, err := randAlphaNumUpper(r, 8)
	if err != nil {
		return Profile{}, err
	}
	boardSerialSuffix, err := randDigits(r, 8)
	if err != nil {
		return Profile{}, err
	}
	chassisSerialSuffix, err := randAlphaNumUpper(r, 8)
	if err != nil {
		return Profile{}, err
	}
	assetSuffix, err := randDigits(r, 6)
	if err != nil {
		return Profile{}, err
	}

	prof := Profile{
		Hostname:   hostname,
		Username:   username,
		MachineID:  machineID,
		UUID:       uuidStr,
		MACAddress: mac,
		MACVendor:  nic.Vendor,
		SMBIOS: SMBIOSProfile{
			System: SMBIOSType1{
				Manufacturer: board.SystemVendor,
				Product:      board.SystemProduct,
				Version:      board.SystemVersion,
				Serial:       board.SerialPrefix + sysSerialSuffix,
				UUID:         uuidStr,
				SKU:          board.SKU,
				Family:       board.Family,
			},
			Baseboard: SMBIOSType2{
				Manufacturer: board.BoardVendor,
				Product:      board.BoardProduct,
				Version:      board.BoardVersion,
				Serial:       board.BoardSerialPrefix + boardSerialSuffix,
				AssetTag:     "MB-" + assetSuffix,
			},
			Chassis: SMBIOSType3{
				Manufacturer: board.ChassisVendor,
				Type:         3, // Desktop
				Version:      board.ChassisVersion,
				Serial:       "CH-" + chassisSerialSuffix,
				AssetTag:     "AT-" + assetSuffix,
			},
		},
		AudioDisplay: audio,
	}

	if err := ValidateProfile(prof); err != nil {
		return Profile{}, err
	}
	return prof, nil
}

// GenerateHostname creates a realistic consumer desktop hostname.
func GenerateHostname() (string, error) {
	p, err := Generate()
	if err != nil {
		return "", err
	}
	return p.Hostname, nil
}

// GenerateMachineID returns a random 32-character lowercase hexadecimal systemd machine-id.
func GenerateMachineID() (string, error) {
	return generateMachineID(rand.Reader)
}

func generateMachineID(r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("read random bytes for machine-id: %w", err)
	}
	// Ensure non-zero machine-id
	allZero := true
	for _, v := range b {
		if v != 0 {
			allZero = false
			break
		}
	}
	if allZero {
		b[0] = 0x4a
		b[15] = 0x9c
	}
	return hex.EncodeToString(b[:]), nil
}

func generateUUIDv4(r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("read random bytes for uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func generateMAC(r io.Reader, prefix [3]byte) (string, error) {
	var tail [3]byte
	if _, err := io.ReadFull(r, tail[:]); err != nil {
		return "", fmt.Errorf("read random bytes for mac: %w", err)
	}
	if tail[0] == 0 && tail[1] == 0 && tail[2] == 0 {
		tail[2] = 0x01
	}
	if tail[0] == 0xff && tail[1] == 0xff && tail[2] == 0xff {
		tail[2] = 0xfe
	}
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x",
		prefix[0], prefix[1], prefix[2], tail[0], tail[1], tail[2]), nil
}

func randIndex(r io.Reader, n int) (int, error) {
	if n <= 0 {
		return 0, errors.New("randIndex: n must be positive")
	}
	var b [2]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return 0, err
	}
	v := (int(b[0]) << 8) | int(b[1])
	return v % n, nil
}

func randFromAlphabet(r io.Reader, alphabet string, length int) (string, error) {
	buf := make([]byte, length)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	out := make([]byte, length)
	for i, b := range buf {
		out[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(out), nil
}

func randAlphaNumLower(r io.Reader, length int) (string, error) {
	return randFromAlphabet(r, "abcdefghjkmnpqrstuvwxyz23456789", length)
}

func randAlphaNumUpper(r io.Reader, length int) (string, error) {
	return randFromAlphabet(r, "ABCDEFGHJKLMNPQRSTUVWXYZ0123456789", length)
}

func randDigits(r io.Reader, length int) (string, error) {
	return randFromAlphabet(r, "0123456789", length)
}

// ValidateMAC verifies MAC syntax, unicast/non-broadcast validity, and rejects known hypervisor OUIs.
func ValidateMAC(mac string) error {
	normalized := strings.ToLower(strings.TrimSpace(mac))
	hw, err := net.ParseMAC(normalized)
	if err != nil {
		return fmt.Errorf("invalid mac address %q: %w", mac, err)
	}
	if len(hw) != 6 {
		return fmt.Errorf("mac address %q must be 6 octets", mac)
	}
	if hw[0]&0x01 != 0 {
		return fmt.Errorf("mac address %q is multicast (first octet LSB must be 0)", mac)
	}
	allZero := true
	allFF := true
	for _, b := range hw {
		if b != 0x00 {
			allZero = false
		}
		if b != 0xff {
			allFF = false
		}
	}
	if allZero || allFF {
		return fmt.Errorf("mac address %q cannot be all-zero or broadcast", mac)
	}
	oui := fmt.Sprintf("%02x:%02x:%02x", hw[0], hw[1], hw[2])
	if hv, bad := forbiddenHypervisorOUIs[oui]; bad {
		return fmt.Errorf("mac address %q uses hypervisor OUI %s (%s)", mac, oui, hv)
	}
	return nil
}

// ValidateHostname verifies an RFC 1123 lowercase hostname.
func ValidateHostname(h string) error {
	h = strings.TrimSpace(h)
	if !reHostname.MatchString(h) {
		return fmt.Errorf("invalid hostname %q (must match lowercase RFC 1123 label)", h)
	}
	return nil
}

// ValidateMachineID verifies a 32-character lowercase hex systemd machine-id.
func ValidateMachineID(id string) error {
	id = strings.TrimSpace(id)
	if !reMachineID.MatchString(id) || id == strings.Repeat("0", 32) {
		return fmt.Errorf("invalid machine-id %q (must be 32 lowercase hex chars and non-zero)", id)
	}
	return nil
}

// ValidateUUID verifies an RFC 4122 v4 UUID string.
func ValidateUUID(id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if !reUUID.MatchString(id) {
		return fmt.Errorf("invalid UUIDv4 %q", id)
	}
	return nil
}

// DetectHypervisorLeaks scans arbitrary key/value fingerprint strings for hypervisor signatures.
func DetectHypervisorLeaks(fields map[string]string) []string {
	var leaks []string
	for k, v := range fields {
		lower := strings.ToLower(v)
		for _, term := range forbiddenHypervisorTerms {
			if strings.Contains(lower, term) {
				leaks = append(leaks, fmt.Sprintf("%s=%q contains %q", k, v, term))
				break
			}
		}
	}
	return leaks
}

// ValidateProfile checks all fields of a generated Profile and guarantees zero hypervisor strings.
func ValidateProfile(p Profile) error {
	if err := ValidateHostname(p.Hostname); err != nil {
		return err
	}
	if !reUsername.MatchString(p.Username) {
		return fmt.Errorf("invalid username %q", p.Username)
	}
	if err := ValidateMachineID(p.MachineID); err != nil {
		return err
	}
	if err := ValidateUUID(p.UUID); err != nil {
		return err
	}
	if err := ValidateMAC(p.MACAddress); err != nil {
		return err
	}
	if strings.ToLower(p.SMBIOS.System.UUID) != strings.ToLower(p.UUID) {
		return errors.New("smbios system uuid must match profile uuid")
	}

	leaks := DetectHypervisorLeaks(map[string]string{
		"hostname":           p.Hostname,
		"username":           p.Username,
		"mac_vendor":         p.MACVendor,
		"type1.manufacturer": p.SMBIOS.System.Manufacturer,
		"type1.product":      p.SMBIOS.System.Product,
		"type1.version":      p.SMBIOS.System.Version,
		"type1.serial":       p.SMBIOS.System.Serial,
		"type1.sku":          p.SMBIOS.System.SKU,
		"type1.family":       p.SMBIOS.System.Family,
		"type2.manufacturer": p.SMBIOS.Baseboard.Manufacturer,
		"type2.product":      p.SMBIOS.Baseboard.Product,
		"type2.version":      p.SMBIOS.Baseboard.Version,
		"type2.serial":       p.SMBIOS.Baseboard.Serial,
		"type2.asset_tag":    p.SMBIOS.Baseboard.AssetTag,
		"type3.manufacturer": p.SMBIOS.Chassis.Manufacturer,
		"type3.version":      p.SMBIOS.Chassis.Version,
		"type3.serial":       p.SMBIOS.Chassis.Serial,
		"type3.asset_tag":    p.SMBIOS.Chassis.AssetTag,
		"audio_device":       p.AudioDisplay.AudioDevice,
		"display_summary":    p.AudioDisplay.Summary,
	})
	if len(leaks) > 0 {
		return fmt.Errorf("hypervisor signature leak detected: %s", strings.Join(leaks, "; "))
	}
	return nil
}

// escapeQEMUSMBIOS escapes literal commas for QEMU -smbios option values (QEMU uses ,, for literal comma).
func escapeQEMUSMBIOS(s string) string {
	return strings.ReplaceAll(s, ",", ",,")
}

// QEMUArgs returns QEMU command-line arguments (-uuid and -smbios type=1/2/3) for full KVM hardware spoofing.
func QEMUArgs(p Profile) []string {
	t1 := p.SMBIOS.System
	t2 := p.SMBIOS.Baseboard
	t3 := p.SMBIOS.Chassis
	chassisType := t3.Type
	if chassisType <= 0 {
		chassisType = 3
	}
	return []string{
		"-uuid", p.UUID,
		"-smbios", fmt.Sprintf(
			"type=1,manufacturer=%s,product=%s,version=%s,serial=%s,uuid=%s,sku=%s,family=%s",
			escapeQEMUSMBIOS(t1.Manufacturer),
			escapeQEMUSMBIOS(t1.Product),
			escapeQEMUSMBIOS(t1.Version),
			escapeQEMUSMBIOS(t1.Serial),
			escapeQEMUSMBIOS(t1.UUID),
			escapeQEMUSMBIOS(t1.SKU),
			escapeQEMUSMBIOS(t1.Family),
		),
		"-smbios", fmt.Sprintf(
			"type=2,manufacturer=%s,product=%s,version=%s,serial=%s,asset=%s",
			escapeQEMUSMBIOS(t2.Manufacturer),
			escapeQEMUSMBIOS(t2.Product),
			escapeQEMUSMBIOS(t2.Version),
			escapeQEMUSMBIOS(t2.Serial),
			escapeQEMUSMBIOS(t2.AssetTag),
		),
		"-smbios", fmt.Sprintf(
			"type=3,manufacturer=%s,type=%d,version=%s,serial=%s,asset=%s",
			escapeQEMUSMBIOS(t3.Manufacturer),
			chassisType,
			escapeQEMUSMBIOS(t3.Version),
			escapeQEMUSMBIOS(t3.Serial),
			escapeQEMUSMBIOS(t3.AssetTag),
		),
	}
}

// InspectHost inspects visible hardware/OS identifiers on the current machine (primarily Linux /sys/class/dmi/id).
func InspectHost() InspectReport {
	return InspectPaths("/sys/class/dmi/id", "/etc/machine-id")
}

// InspectPaths inspects DMI files and machine-id under the given directories (testable on any OS).
func InspectPaths(dmiDir, machineIDPath string) InspectReport {
	readTrim := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(b))
	}

	host, _ := os.Hostname()
	rep := InspectReport{
		Hostname:     host,
		MachineID:    readTrim(machineIDPath),
		SystemVendor: readTrim(filepath.Join(dmiDir, "sys_vendor")),
		ProductName:  readTrim(filepath.Join(dmiDir, "product_name")),
		BoardVendor:  readTrim(filepath.Join(dmiDir, "board_vendor")),
		BoardName:    readTrim(filepath.Join(dmiDir, "board_name")),
		BIOSVendor:   readTrim(filepath.Join(dmiDir, "bios_vendor")),
		ProductUUID:  readTrim(filepath.Join(dmiDir, "product_uuid")),
	}

	if ifaces, err := net.Interfaces(); err == nil {
		for _, iface := range ifaces {
			if iface.Flags&net.FlagLoopback != 0 || len(iface.HardwareAddr) != 6 {
				continue
			}
			rep.MACAddress = strings.ToLower(iface.HardwareAddr.String())
			break
		}
	}

	leaks := DetectHypervisorLeaks(map[string]string{
		"hostname":      rep.Hostname,
		"system_vendor": rep.SystemVendor,
		"product_name":  rep.ProductName,
		"board_vendor":  rep.BoardVendor,
		"board_name":    rep.BoardName,
		"bios_vendor":   rep.BIOSVendor,
	})
	if rep.MACAddress != "" {
		if err := ValidateMAC(rep.MACAddress); err != nil {
			leaks = append(leaks, err.Error())
		}
	}
	rep.HypervisorLeaks = leaks
	rep.Clean = len(leaks) == 0
	return rep
}
