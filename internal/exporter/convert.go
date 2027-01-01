package exporter

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const oneMiB int64 = 1024 * 1024

// AlignRawSizeMiB rounds sizeBytes up to the next 1 MiB boundary (Hyper-V VHDX requirement).
func AlignRawSizeMiB(sizeBytes int64) int64 {
	if sizeBytes <= 0 {
		return oneMiB
	}
	rem := sizeBytes % oneMiB
	if rem == 0 {
		return sizeBytes
	}
	return sizeBytes + (oneMiB - rem)
}

// EnsureRawAlignedMiB pads a raw disk file to an exact 1 MiB multiple if needed.
func EnsureRawAlignedMiB(rawPath string) (int64, error) {
	st, err := os.Stat(rawPath)
	if err != nil {
		return 0, fmt.Errorf("stat raw disk %q: %w", rawPath, err)
	}
	aligned := AlignRawSizeMiB(st.Size())
	if aligned == st.Size() {
		return aligned, nil
	}
	if err := os.Truncate(rawPath, aligned); err != nil {
		return 0, fmt.Errorf("align raw disk to 1 MiB (%d -> %d): %w", st.Size(), aligned, err)
	}
	return aligned, nil
}

// BuildRebaseCommand builds the qemu-img rebase command used when a legacy
// diffdisk + basedisk pair has been extracted into a new directory.
func BuildRebaseCommand(diffDisk, baseDisk string) []string {
	return []string{"qemu-img", "rebase", "-u", "-b", baseDisk, diffDisk}
}

// BuildFlattenCommand builds the qemu-img convert command to flatten any input
// disk (including backing chains) into a standalone raw disk image.
func BuildFlattenCommand(src *SourceInfo, rawOut string) []string {
	args := []string{"qemu-img", "convert"}
	if src != nil && src.DiskFormat != "" && src.DiskFormat != DiskFormatUnknown {
		args = append(args, "-f", string(src.DiskFormat))
	}
	diskPath := ""
	if src != nil {
		diskPath = src.DiskPath
	}
	args = append(args, "-O", "raw", diskPath, rawOut)
	return args
}

// BuildConvertCommand builds the qemu-img convert command from a standalone raw disk
// to a target format (vhdx, vdi, vmdk, qcow2).
func BuildConvertCommand(rawPath string, format Format, outPath string) ([]string, error) {
	switch format {
	case FormatVHDX:
		return []string{"qemu-img", "convert", "-f", "raw", "-O", "vhdx", "-o", "subformat=dynamic", rawPath, outPath}, nil
	case FormatVDI:
		return []string{"qemu-img", "convert", "-f", "raw", "-O", "vdi", rawPath, outPath}, nil
	case FormatVMDK:
		return []string{"qemu-img", "convert", "-f", "raw", "-O", "vmdk", "-o", "subformat=streamOptimized", rawPath, outPath}, nil
	case FormatQCOW2:
		return []string{"qemu-img", "convert", "-f", "raw", "-O", "qcow2", "-c", rawPath, outPath}, nil
	default:
		return nil, fmt.Errorf("format %q does not use direct qemu-img convert", format)
	}
}

// FileSHA256 computes the lowercase hex SHA256 digest and byte size of path.
func FileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

// WriteSHA256Sums writes a standard SHA256SUMS.txt file in outDir covering all
// listed relative filenames (sorted deterministically).
func WriteSHA256Sums(outDir string, filenames []string) (string, error) {
	sorted := append([]string(nil), filenames...)
	sort.Strings(sorted)

	var b strings.Builder
	for _, name := range sorted {
		fullPath := filepath.Join(outDir, name)
		sum, _, err := FileSHA256(fullPath)
		if err != nil {
			return "", fmt.Errorf("hash output %q: %w", name, err)
		}
		fmt.Fprintf(&b, "%s  %s\n", sum, name)
	}

	sumsPath := filepath.Join(outDir, "SHA256SUMS.txt")
	if err := os.WriteFile(sumsPath, []byte(b.String()), 0o644); err != nil {
		return "", fmt.Errorf("write SHA256SUMS.txt: %w", err)
	}
	return sumsPath, nil
}

// CopyFile copies src to dst safely without loading the file into memory.
func CopyFile(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// HasFormat returns true if target is present in formats.
func HasFormat(formats []Format, target Format) bool {
	for _, f := range formats {
		if f == target {
			return true
		}
	}
	return false
}
