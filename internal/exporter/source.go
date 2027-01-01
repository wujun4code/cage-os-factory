package exporter

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"filippo.io/age"
	"golang.org/x/term"
)

const (
	ageHeaderPrefix = "age-encryption.org/v1"
)

// DetectSource inspects inputPath and classifies it as a Lima/Claude-Cage instance
// directory, an age-encrypted .tar.gz.age backup, or a standalone disk image file.
// Unless force is true, running Lima VM lock/pid indicators cause an error.
func DetectSource(inputPath string, force bool) (*SourceInfo, error) {
	if strings.TrimSpace(inputPath) == "" {
		return nil, fmt.Errorf("input path is required")
	}
	absPath, err := filepath.Abs(inputPath)
	if err != nil {
		return nil, fmt.Errorf("resolve input path: %w", err)
	}
	st, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("stat input %q: %w", absPath, err)
	}

	if st.IsDir() {
		return detectLimaDirectory(absPath, force)
	}

	// Check if file is an age-encrypted backup (.tar.gz.age / .tgz.age / .age or age header).
	lower := strings.ToLower(absPath)
	isAgeExt := strings.HasSuffix(lower, ".tar.gz.age") ||
		strings.HasSuffix(lower, ".tgz.age") ||
		strings.HasSuffix(lower, ".age")
	hasAgeHeader, _ := fileHasAgeHeader(absPath)
	if isAgeExt || hasAgeHeader {
		vmName := deriveBaseName(absPath)
		return &SourceInfo{
			Kind:            SourceAgeBackup,
			InputPath:       absPath,
			DiskFormat:      DiskFormatUnknown,
			DetectedVMName:  vmName,
			RequiresDecrypt: true,
		}, nil
	}

	// Standalone disk image file.
	diskFmt, err := DetectDiskFormat(absPath)
	if err != nil {
		return nil, err
	}
	if diskFmt == DiskFormatUnknown {
		return nil, fmt.Errorf("unrecognized disk image format for %q (supported: .qcow2, .vhdx, .vmdk, .vdi, .raw, .img, .tar.gz.age, or Lima instance directory)", absPath)
	}

	return &SourceInfo{
		Kind:           SourceDiskFile,
		InputPath:      absPath,
		DiskPath:       absPath,
		DiskFormat:     diskFmt,
		DetectedVMName: deriveBaseName(absPath),
	}, nil
}

func detectLimaDirectory(dirPath string, force bool) (*SourceInfo, error) {
	info := &SourceInfo{
		Kind:           SourceLimaDir,
		InputPath:      dirPath,
		DetectedVMName: sanitizeName(filepath.Base(dirPath)),
	}

	// Check for Lima / Claude Cage running VM indicators.
	evidence := findRunningEvidence(dirPath)
	info.RunningEvidence = evidence
	if len(evidence) > 0 && !force {
		return info, fmt.Errorf(
			"source Lima/Claude-Cage VM in %q appears to be running (found: %s); stop the VM first or re-run with --force",
			dirPath, strings.Join(evidence, ", "),
		)
	}

	// Locate disk (Lima v2 single-disk or legacy diffdisk + basedisk).
	diskCandidate := filepath.Join(dirPath, "disk")
	diffCandidate := filepath.Join(dirPath, "diffdisk")
	baseCandidate := filepath.Join(dirPath, "basedisk")

	switch {
	case fileExists(diskCandidate):
		info.DiskPath = diskCandidate
		if fileExists(baseCandidate) {
			info.BaseDiskPath = baseCandidate
			info.HasBackingChain = true
		}
	case fileExists(diffCandidate):
		info.DiskPath = diffCandidate
		if fileExists(baseCandidate) {
			info.BaseDiskPath = baseCandidate
			info.HasBackingChain = true
		}
	default:
		// Look for a single recognized disk image inside the directory as a fallback.
		found, err := findSingleDiskInDir(dirPath)
		if err != nil {
			return nil, fmt.Errorf("directory %q does not contain a Lima 'disk' or 'diffdisk' file: %w", dirPath, err)
		}
		info.DiskPath = found
	}

	diskFmt, err := DetectDiskFormat(info.DiskPath)
	if err != nil {
		return nil, err
	}
	if diskFmt == DiskFormatUnknown {
		// Lima's extensionless disk/diffdisk defaults to qcow2 or raw; assume raw if header didn't match magic.
		diskFmt = DiskFormatRaw
	}
	info.DiskFormat = diskFmt

	// Parse optional lima.yaml for metadata hints (arch, cpus, memory).
	limaYaml := filepath.Join(dirPath, "lima.yaml")
	if fileExists(limaYaml) {
		info.LimaConfigPath = limaYaml
		parseLimaMetadata(limaYaml, info)
	}

	return info, nil
}

func findRunningEvidence(dirPath string) []string {
	candidates := []string{
		"ha.pid",
		"vz.pid",
		"qemu.pid",
		"lima.pid",
		"vm.pid",
		"pid",
		".lock",
		"lima.lock",
		"instance.lock",
		"guestagent.sock",
		"ssh.sock",
		"qmp.sock",
	}
	var found []string
	for _, name := range candidates {
		p := filepath.Join(dirPath, name)
		st, err := os.Lstat(p)
		if err != nil {
			continue
		}
		// Ignore zero-byte lock/pid files only if they aren't sockets or explicit lock files.
		if strings.HasSuffix(name, ".pid") || name == "pid" {
			data, _ := os.ReadFile(p)
			if strings.TrimSpace(string(data)) == "" {
				continue
			}
		}
		if st.Mode().IsRegular() || st.Mode()&os.ModeSocket != 0 || st.Mode()&os.ModeSymlink != 0 {
			found = append(found, name)
		}
	}
	return found
}

func findSingleDiskInDir(dirPath string) (string, error) {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return "", err
	}
	var matches []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		switch ext {
		case ".qcow2", ".vhdx", ".vmdk", ".vdi", ".raw", ".img":
			matches = append(matches, filepath.Join(dirPath, e.Name()))
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("multiple disk files found (%d); specify the disk file directly", len(matches))
	}
	return "", fmt.Errorf("no disk file found")
}

// DetectDiskFormat inspects magic bytes first and falls back to filename extension.
func DetectDiskFormat(path string) (DiskFormat, error) {
	f, err := os.Open(path)
	if err != nil {
		return DiskFormatUnknown, fmt.Errorf("open disk %q: %w", path, err)
	}
	defer f.Close()

	buf := make([]byte, 512)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return DiskFormatUnknown, fmt.Errorf("read disk header %q: %w", path, err)
	}
	hdr := buf[:n]

	// QCOW2 magic: "QFI\xfb"
	if len(hdr) >= 4 && hdr[0] == 'Q' && hdr[1] == 'F' && hdr[2] == 'I' && hdr[3] == 0xfb {
		return DiskFormatQCOW2, nil
	}
	// VHDX magic: "vhdxfile"
	if len(hdr) >= 8 && string(hdr[:8]) == "vhdxfile" {
		return DiskFormatVHDX, nil
	}
	// VMDK sparse magic: "KDMV" or text descriptor "# Disk DescriptorFile"
	if len(hdr) >= 4 && string(hdr[:4]) == "KDMV" {
		return DiskFormatVMDK, nil
	}
	if bytes.HasPrefix(hdr, []byte("# Disk DescriptorFile")) {
		return DiskFormatVMDK, nil
	}
	// VDI magic: signature 0xbeda107f at offset 0x40 or banner string
	if len(hdr) >= 0x44 && binary.LittleEndian.Uint32(hdr[0x40:0x44]) == 0xbeda107f {
		return DiskFormatVDI, nil
	}
	if bytes.Contains(hdr, []byte("Oracle VM VirtualBox Disk Image")) {
		return DiskFormatVDI, nil
	}

	// Extension fallback
	switch strings.ToLower(filepath.Ext(path)) {
	case ".qcow2":
		return DiskFormatQCOW2, nil
	case ".vhdx":
		return DiskFormatVHDX, nil
	case ".vmdk":
		return DiskFormatVMDK, nil
	case ".vdi":
		return DiskFormatVDI, nil
	case ".raw", ".img":
		return DiskFormatRaw, nil
	}

	// Lima extensionless disk / diffdisk / basedisk fallback to raw if MBR/GPT signature present or named disk
	base := strings.ToLower(filepath.Base(path))
	if base == "disk" || base == "diffdisk" || base == "basedisk" {
		return DiskFormatRaw, nil
	}
	if len(hdr) >= 512 && hdr[510] == 0x55 && hdr[511] == 0xaa {
		return DiskFormatRaw, nil
	}

	return DiskFormatUnknown, nil
}

func fileHasAgeHeader(path string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()

	buf := make([]byte, len(ageHeaderPrefix))
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return false, err
	}
	return string(buf[:n]) == ageHeaderPrefix, nil
}

// ResolvePassword obtains the scrypt passphrase for an age-encrypted backup
// from either --password-file, a custom PasswordReader, or an interactive TTY prompt.
// It never logs the password and never accepts it on the command line argv.
func ResolvePassword(passwordFile string, customReader func() (string, error), promptOut io.Writer) (string, error) {
	if strings.TrimSpace(passwordFile) != "" {
		raw, err := os.ReadFile(passwordFile)
		if err != nil {
			return "", fmt.Errorf("read password file %q: %w", passwordFile, err)
		}
		pw := strings.TrimRight(string(raw), "\r\n")
		if pw == "" {
			return "", fmt.Errorf("password file %q is empty", passwordFile)
		}
		return pw, nil
	}

	if customReader != nil {
		pw, err := customReader()
		if err != nil {
			return "", err
		}
		pw = strings.TrimRight(pw, "\r\n")
		if pw == "" {
			return "", fmt.Errorf("empty password provided")
		}
		return pw, nil
	}

	if promptOut != nil {
		fmt.Fprint(promptOut, "Enter age backup passphrase: ")
	}
	fd := int(os.Stdin.Fd())
	if term.IsTerminal(fd) {
		pwBytes, err := term.ReadPassword(fd)
		if promptOut != nil {
			fmt.Fprintln(promptOut)
		}
		if err != nil {
			return "", fmt.Errorf("read passphrase from terminal: %w", err)
		}
		pw := strings.TrimRight(string(pwBytes), "\r\n")
		if pw == "" {
			return "", fmt.Errorf("empty passphrase")
		}
		return pw, nil
	}

	// Non-TTY stdin fallback (e.g. piped via stdin, never argv).
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read passphrase from stdin: %w", err)
	}
	pw := strings.TrimRight(line, "\r\n")
	if pw == "" {
		return "", fmt.Errorf("empty passphrase (use --password-file or interactive terminal)")
	}
	return pw, nil
}

// DecryptAndExtractAgeBackup decrypts an age scrypt-encrypted .tar.gz.age backup
// into destDir and detects the extracted disk (or diffdisk + basedisk) inside it.
func DecryptAndExtractAgeBackup(archivePath, destDir, password string) (*SourceInfo, error) {
	if strings.TrimSpace(password) == "" {
		return nil, fmt.Errorf("age backup passphrase must not be empty")
	}
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return nil, fmt.Errorf("create extract dir: %w", err)
	}

	inFile, err := os.Open(archivePath)
	if err != nil {
		return nil, fmt.Errorf("open age backup %q: %w", archivePath, err)
	}
	defer inFile.Close()

	identity, err := age.NewScryptIdentity(password)
	if err != nil {
		return nil, fmt.Errorf("initialize age scrypt identity: %w", err)
	}

	plainReader, err := age.Decrypt(inFile, identity)
	if err != nil {
		return nil, fmt.Errorf("decrypt age backup (check passphrase): %w", err)
	}

	gzReader, err := gzip.NewReader(plainReader)
	if err != nil {
		return nil, fmt.Errorf("open gzip stream inside age backup: %w", err)
	}
	defer gzReader.Close()

	if err := extractTarSafe(gzReader, destDir); err != nil {
		return nil, fmt.Errorf("extract tar stream: %w", err)
	}

	extractedInfo, err := locateDiskInExtractedTree(destDir, archivePath)
	if err != nil {
		return nil, err
	}
	return extractedInfo, nil
}

// EncryptTarGzAge creates an age scrypt-encrypted .tar.gz.age archive from srcDir.
// Used by tests and backup tooling.
func EncryptTarGzAge(srcDir, archivePath, password string) error {
	if strings.TrimSpace(password) == "" {
		return fmt.Errorf("passphrase must not be empty")
	}
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return fmt.Errorf("create age scrypt recipient: %w", err)
	}
	// Keep work factor reasonable when called programmatically; default is secure.
	outFile, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("create archive %q: %w", archivePath, err)
	}
	defer outFile.Close()

	ageWriter, err := age.Encrypt(outFile, recipient)
	if err != nil {
		return fmt.Errorf("init age encryptor: %w", err)
	}
	gzWriter := gzip.NewWriter(ageWriter)
	tarWriter := tar.NewWriter(gzWriter)

	err = filepath.Walk(srcDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tarWriter.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			_, copyErr := io.Copy(tarWriter, f)
			f.Close()
			if copyErr != nil {
				return copyErr
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := tarWriter.Close(); err != nil {
		return err
	}
	if err := gzWriter.Close(); err != nil {
		return err
	}
	if err := ageWriter.Close(); err != nil {
		return err
	}
	return outFile.Sync()
}

func extractTarSafe(r io.Reader, destDir string) error {
	cleanDest, err := filepath.Abs(destDir)
	if err != nil {
		return err
	}
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}

		// Sanitize entry path to prevent zip-slip / absolute path traversal.
		cleanName := filepath.Clean(filepath.FromSlash(hdr.Name))
		if cleanName == "." || cleanName == "" {
			continue
		}
		if filepath.IsAbs(cleanName) || strings.HasPrefix(cleanName, ".."+string(filepath.Separator)) || cleanName == ".." {
			return fmt.Errorf("refusing unsafe archive entry %q", hdr.Name)
		}

		targetPath := filepath.Join(cleanDest, cleanName)
		relCheck, err := filepath.Rel(cleanDest, targetPath)
		if err != nil || strings.HasPrefix(relCheck, "..") {
			return fmt.Errorf("archive entry %q escapes extraction root", hdr.Name)
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(targetPath, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
			if err != nil {
				return err
			}
			if _, err := io.Copy(f, tr); err != nil {
				f.Close()
				return err
			}
			if err := f.Close(); err != nil {
				return err
			}
		case tar.TypeSymlink, tar.TypeLink:
			// Ignore symlinks inside untrusted backup archives for safety.
			continue
		}
	}
	return nil
}

func locateDiskInExtractedTree(rootDir, origArchive string) (*SourceInfo, error) {
	var diskPath, diffPath, basePath, limaYaml string
	var fallbackDisk string

	err := filepath.Walk(rootDir, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil || info.IsDir() {
			return walkErr
		}
		base := strings.ToLower(info.Name())
		switch base {
		case "disk":
			if diskPath == "" {
				diskPath = path
			}
		case "diffdisk":
			if diffPath == "" {
				diffPath = path
			}
		case "basedisk":
			if basePath == "" {
				basePath = path
			}
		case "lima.yaml":
			if limaYaml == "" {
				limaYaml = path
			}
		default:
			ext := strings.ToLower(filepath.Ext(base))
			switch ext {
			case ".qcow2", ".vhdx", ".vmdk", ".vdi", ".raw", ".img":
				if fallbackDisk == "" {
					fallbackDisk = path
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan extracted backup: %w", err)
	}

	out := &SourceInfo{
		Kind:           SourceAgeBackup,
		InputPath:      origArchive,
		DetectedVMName: deriveBaseName(origArchive),
	}

	switch {
	case diskPath != "":
		out.DiskPath = diskPath
		if basePath != "" {
			out.BaseDiskPath = basePath
			out.HasBackingChain = true
		}
	case diffPath != "":
		out.DiskPath = diffPath
		if basePath != "" {
			out.BaseDiskPath = basePath
			out.HasBackingChain = true
		}
	case fallbackDisk != "":
		out.DiskPath = fallbackDisk
	default:
		return nil, fmt.Errorf("no VM disk ('disk', 'diffdisk', or disk image) found inside decrypted backup %q", origArchive)
	}

	diskFmt, err := DetectDiskFormat(out.DiskPath)
	if err != nil {
		return nil, err
	}
	if diskFmt == DiskFormatUnknown {
		diskFmt = DiskFormatRaw
	}
	out.DiskFormat = diskFmt

	if limaYaml != "" {
		out.LimaConfigPath = limaYaml
		parseLimaMetadata(limaYaml, out)
	}

	return out, nil
}

func parseLimaMetadata(path string, info *SourceInfo) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	text := string(raw)
	if m := regexp.MustCompile(`(?m)^arch:\s*["']?([a-zA-Z0-9_-]+)["']?`).FindStringSubmatch(text); len(m) == 2 {
		switch strings.ToLower(m[1]) {
		case "x86_64", "amd64":
			info.DetectedArch = "amd64"
		case "aarch64", "arm64":
			info.DetectedArch = "arm64"
		}
	}
	if m := regexp.MustCompile(`(?m)^cpus:\s*(\d+)`).FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			info.DetectedCPUs = n
		}
	}
	if m := regexp.MustCompile(`(?m)^memory:\s*["']?(\d+)\s*[gG]i?[bB]?["']?`).FindStringSubmatch(text); len(m) == 2 {
		if n, err := strconv.Atoi(m[1]); err == nil && n > 0 {
			info.DetectedMemoryGB = n
		}
	}
}

func deriveBaseName(path string) string {
	name := filepath.Base(path)
	lower := strings.ToLower(name)
	for _, suffix := range []string{".tar.gz.age", ".tgz.age", ".age", ".qcow2", ".vhdx", ".vmdk", ".vdi", ".raw", ".img"} {
		if strings.HasSuffix(lower, suffix) {
			name = name[:len(name)-len(suffix)]
			break
		}
	}
	return sanitizeName(name)
}

func sanitizeName(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "cage-exported"
	}
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "cage-exported"
	}
	return res
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
