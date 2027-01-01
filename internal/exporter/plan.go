package exporter

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// BuildPlan validates ExportOptions, inspects the source, resolves the backend,
// and returns a full execution plan without modifying any disk image.
func BuildPlan(ctx context.Context, opts ExportOptions) (*Plan, string, error) {
	caps := DetectHostCapabilities(ctx)
	return BuildPlanWithCapabilities(opts, caps)
}

// BuildPlanWithCapabilities constructs a Plan using injected HostCapabilities
// (enabling deterministic cross-OS unit tests).
func BuildPlanWithCapabilities(opts ExportOptions, caps HostCapabilities) (*Plan, string, error) {
	if strings.TrimSpace(opts.InputPath) == "" {
		return nil, "", fmt.Errorf("--input is required")
	}
	if len(opts.Formats) == 0 {
		return nil, "", fmt.Errorf("at least one --format is required")
	}
	if opts.Mode == "" {
		opts.Mode = ModeClean
	}
	if opts.Network == "" {
		opts.Network = NetworkCageOS
	}
	if opts.Backend == "" {
		opts.Backend = BackendAuto
	}

	src, err := DetectSource(opts.InputPath, opts.Force)
	if err != nil {
		return nil, "", err
	}

	resolvedBackend, warning, err := SelectBackend(opts.Backend, opts.SkipClean, caps, opts.DryRun)
	if err != nil {
		return nil, "", err
	}

	vmName := sanitizeName(opts.Name)
	if strings.TrimSpace(opts.Name) == "" {
		vmName = sanitizeName(src.DetectedVMName)
	}

	arch := strings.TrimSpace(opts.Arch)
	if arch == "" {
		if src.DetectedArch != "" {
			arch = src.DetectedArch
		} else {
			arch = "amd64"
		}
	}

	cpus := opts.CPUs
	if cpus <= 0 {
		if src.DetectedCPUs > 0 {
			cpus = src.DetectedCPUs
		} else {
			cpus = 4
		}
	}
	memGB := opts.MemoryGB
	if memGB <= 0 {
		if src.DetectedMemoryGB > 0 {
			memGB = src.DetectedMemoryGB
		} else {
			memGB = 4
		}
	}
	if strings.TrimSpace(opts.Username) == "" {
		opts.Username = "agent"
	}
	if strings.TrimSpace(opts.GuestOS) == "" {
		if src.Kind == SourceLimaDir || src.Kind == SourceAgeBackup {
			opts.GuestOS = "debian"
		} else {
			opts.GuestOS = "ubuntu"
		}
	}

	outDir := opts.OutputDir
	if strings.TrimSpace(outDir) == "" {
		outDir = filepath.Join(".", "dist-export", vmName)
	}
	absOutDir, err := filepath.Abs(outDir)
	if err != nil {
		return nil, "", fmt.Errorf("resolve output dir: %w", err)
	}

	workDir := opts.WorkDir
	if strings.TrimSpace(workDir) == "" {
		workDir = filepath.Join(absOutDir, ".cage-export-work")
	}
	absWorkDir, err := filepath.Abs(workDir)
	if err != nil {
		return nil, "", fmt.Errorf("resolve work dir: %w", err)
	}

	cleanScriptPath := opts.CleanScript
	if !opts.SkipClean {
		if resolved, resolveErr := ResolveCleanScript(opts.CleanScript); resolveErr == nil {
			cleanScriptPath = resolved
		} else if !opts.DryRun {
			return nil, "", resolveErr
		} else if cleanScriptPath == "" {
			cleanScriptPath = CleanScriptRelPath
		}
	}

	// Build logical path mapping for planned step commands.
	mapPath := func(p string) string {
		if resolvedBackend == BackendWSL {
			if mapped, mErr := WindowsToWSLPath(p); mErr == nil {
				return mapped
			}
		}
		if resolvedBackend == BackendDocker {
			return "/work/" + filepath.Base(p)
		}
		return p
	}

	rawDiskHost := filepath.Join(absWorkDir, vmName+".raw")
	rawDiskMapped := mapPath(rawDiskHost)
	stageDirMapped := mapPath(filepath.Join(absWorkDir, "cage-assets"))

	var steps []PlanStep

	// Step 1: Decrypt .tar.gz.age if applicable
	if src.Kind == SourceAgeBackup {
		pwSource := "interactive TTY prompt"
		if opts.PasswordFile != "" {
			pwSource = fmt.Sprintf("--password-file %s", opts.PasswordFile)
		}
		steps = append(steps, PlanStep{
			Name:        "decrypt-age-backup",
			Description: fmt.Sprintf("Decrypt age scrypt backup %s (%s) and safely extract disk into workdir", filepath.Base(src.InputPath), pwSource),
			Backend:     "go-native",
		})
	}

	// Step 2: Rebase legacy backing chain if needed
	if src.HasBackingChain && src.BaseDiskPath != "" {
		steps = append(steps, PlanStep{
			Name:        "rebase-backing-chain",
			Description: "Ensure diffdisk points to extracted/local basedisk before flattening",
			Backend:     string(resolvedBackend),
			Command:     BuildRebaseCommand(mapPath(src.DiskPath), mapPath(src.BaseDiskPath)),
		})
	}

	// Step 3: Flatten to standalone raw disk
	flattenSrc := *src
	if src.Kind == SourceAgeBackup {
		flattenSrc.DiskPath = mapPath(filepath.Join(absWorkDir, "extracted", "disk"))
	} else {
		flattenSrc.DiskPath = mapPath(src.DiskPath)
	}
	steps = append(steps, PlanStep{
		Name:        "flatten-to-raw",
		Description: "Flatten input disk / backing chain into standalone raw image",
		Backend:     string(resolvedBackend),
		Command:     BuildFlattenCommand(&flattenSrc, rawDiskMapped),
	})

	// Step 4: Offline guest sysprep & hardening
	if opts.SkipClean {
		steps = append(steps, PlanStep{
			Name:        "offline-sysprep",
			Description: "Skipped (--skip-clean): pure fast format conversion mode",
			Backend:     "none",
			Skipped:     true,
		})
	} else {
		assetsArg := ""
		if opts.Network == NetworkCageOS {
			assetsArg = stageDirMapped
		}
		scriptMapped := mapPath(cleanScriptPath)
		if resolvedBackend == BackendDocker {
			scriptMapped = "/usr/local/bin/cage-export-clean.sh"
		}
		steps = append(steps, PlanStep{
			Name:        "offline-sysprep",
			Description: fmt.Sprintf("Offline rootfs cleaning (mode=%s, network=%s, fstab UUID, UEFI fallback, fstrim)", opts.Mode, opts.Network),
			Backend:     string(resolvedBackend),
			Command:     BuildCleanCommand(scriptMapped, rawDiskMapped, opts.Mode, opts.Network, arch, assetsArg),
		})
	}

	// Step 5: 1 MiB alignment if VHDX requested
	if HasFormat(opts.Formats, FormatVHDX) {
		steps = append(steps, PlanStep{
			Name:        "align-raw-1mib",
			Description: "Pad standalone raw disk to exact 1 MiB boundary for Hyper-V Gen 2 VHDX compatibility",
			Backend:     "go-native",
		})
	}

	// Step 6: Multi-format conversion + OVA builder
	var outputs []string
	producedVMDK := false
	vmdkPlannedPath := filepath.Join(absOutDir, vmName+".vmdk")

	for _, f := range opts.Formats {
		outFileName := vmName + f.FileExtension()
		outHostPath := filepath.Join(absOutDir, outFileName)
		outputs = append(outputs, outFileName)

		switch f {
		case FormatRaw:
			steps = append(steps, PlanStep{
				Name:        "export-raw",
				Description: fmt.Sprintf("Write standalone raw disk image %s", outFileName),
				Backend:     "go-native",
			})
		case FormatOVA:
			vmdkForOVA := vmdkPlannedPath
			if !HasFormat(opts.Formats, FormatVMDK) && !producedVMDK {
				vmdkForOVA = filepath.Join(absWorkDir, vmName+"-ova.vmdk")
				cmd, _ := BuildConvertCommand(rawDiskMapped, FormatVMDK, mapPath(vmdkForOVA))
				steps = append(steps, PlanStep{
					Name:        "convert-vmdk-for-ova",
					Description: "Convert raw disk to streamOptimized VMDK for OVA packaging",
					Backend:     string(resolvedBackend),
					Command:     cmd,
				})
				producedVMDK = true
			}
			steps = append(steps, PlanStep{
				Name:        "build-ova",
				Description: fmt.Sprintf("Package OVF 1.0 + SHA256 .mf + streamOptimized VMDK into %s (pure Go DMTF OVA)", outFileName),
				Backend:     "go-native",
			})
		case FormatVMDK:
			cmd, _ := BuildConvertCommand(rawDiskMapped, FormatVMDK, mapPath(outHostPath))
			steps = append(steps, PlanStep{
				Name:        "convert-vmdk",
				Description: fmt.Sprintf("Convert raw disk to streamOptimized VMDK (%s)", outFileName),
				Backend:     string(resolvedBackend),
				Command:     cmd,
			})
			producedVMDK = true
		default:
			cmd, _ := BuildConvertCommand(rawDiskMapped, f, mapPath(outHostPath))
			steps = append(steps, PlanStep{
				Name:        "convert-" + string(f),
				Description: fmt.Sprintf("Convert raw disk to %s (%s)", strings.ToUpper(string(f)), outFileName),
				Backend:     string(resolvedBackend),
				Command:     cmd,
			})
		}
	}

	scaffolds := PlannedScaffoldFiles(opts.Formats)
	steps = append(steps,
		PlanStep{
			Name:        "write-sha256sums",
			Description: fmt.Sprintf("Compute SHA256SUMS.txt for %d exported artifact(s)", len(outputs)),
			Backend:     "go-native",
		},
		PlanStep{
			Name:        "generate-scaffolds",
			Description: fmt.Sprintf("Generate hypervisor import helper scripts (%s)", strings.Join(scaffolds, ", ")),
			Backend:     "go-native",
		},
	)

	hostOS := caps.HostOS
	if hostOS == "" {
		hostOS = runtime.GOOS
	}

	opts.CleanScript = cleanScriptPath
	plan := &Plan{
		Options:         opts,
		Source:          *src,
		ResolvedBackend: resolvedBackend,
		HostOS:          hostOS,
		VMName:          vmName,
		Arch:            arch,
		CPUs:            cpus,
		MemoryGB:        memGB,
		WorkDir:         absWorkDir,
		OutputDir:       absOutDir,
		Outputs:         outputs,
		Scaffolds:       scaffolds,
		Steps:           steps,
	}
	return plan, warning, nil
}

// FormatPlan renders a readable summary of the export plan for --dry-run and logging.
func FormatPlan(w io.Writer, plan *Plan, warning string) {
	fmt.Fprintf(w, "=== cage-export execution plan ===\n")
	fmt.Fprintf(w, "Source         : %s (kind=%s, format=%s)\n", plan.Source.InputPath, plan.Source.Kind, plan.Source.DiskFormat)
	fmt.Fprintf(w, "VM Name        : %s (arch=%s, cpus=%d, memory=%d GiB)\n", plan.VMName, plan.Arch, plan.CPUs, plan.MemoryGB)
	fmt.Fprintf(w, "Mode / Network : mode=%s, network=%s, skip_clean=%v\n", plan.Options.Mode, plan.Options.Network, plan.Options.SkipClean)
	fmt.Fprintf(w, "Backend        : %s (host=%s)\n", plan.ResolvedBackend, plan.HostOS)
	fmt.Fprintf(w, "Output Dir     : %s\n", plan.OutputDir)
	fmt.Fprintf(w, "Artifacts      : %s\n", strings.Join(plan.Outputs, ", "))
	if len(plan.Scaffolds) > 0 {
		fmt.Fprintf(w, "Import Scripts : %s\n", strings.Join(plan.Scaffolds, ", "))
	}
	if warning != "" {
		fmt.Fprintf(w, "WARNING        : %s\n", warning)
	}
	fmt.Fprintf(w, "\nPlanned Steps:\n")
	for i, s := range plan.Steps {
		tag := s.Backend
		if s.Skipped {
			tag = "SKIPPED"
		}
		fmt.Fprintf(w, "  %d. [%s] %s — %s\n", i+1, tag, s.Name, s.Description)
		if len(s.Command) > 0 {
			fmt.Fprintf(w, "     $ %s\n", strings.Join(s.Command, " "))
		}
	}
}

// Execute runs the validated export plan end-to-end.
func Execute(ctx context.Context, plan *Plan, stdout, stderr io.Writer) error {
	if plan == nil {
		return fmt.Errorf("nil plan")
	}
	if plan.Options.DryRun {
		FormatPlan(stdout, plan, "")
		return nil
	}

	if err := os.MkdirAll(plan.OutputDir, 0o755); err != nil {
		return fmt.Errorf("create output directory %q: %w", plan.OutputDir, err)
	}
	if err := os.MkdirAll(plan.WorkDir, 0o700); err != nil {
		return fmt.Errorf("create work directory %q: %w", plan.WorkDir, err)
	}
	if !plan.Options.KeepWorkDir {
		defer os.RemoveAll(plan.WorkDir)
	}

	activeSource := plan.Source

	// 1. Decrypt age backup if needed (runs natively in Go so passphrase never touches backend argv).
	if activeSource.Kind == SourceAgeBackup {
		fmt.Fprintf(stdout, "[1/6] Decrypting age-encrypted backup %s ...\n", filepath.Base(activeSource.InputPath))
		pw, err := ResolvePassword(plan.Options.PasswordFile, plan.Options.PasswordReader, stderr)
		if err != nil {
			return err
		}
		extractDir := filepath.Join(plan.WorkDir, "extracted")
		extracted, err := DecryptAndExtractAgeBackup(activeSource.InputPath, extractDir, pw)
		if err != nil {
			return err
		}
		activeSource = *extracted
		fmt.Fprintf(stdout, "      Extracted disk: %s (format=%s)\n", activeSource.DiskPath, activeSource.DiskFormat)
	}

	// 2. Stage Cage OS assets if --network cage-os and cleaning enabled.
	stageHostDir := ""
	if !plan.Options.SkipClean && plan.Options.Network == NetworkCageOS {
		stageHostDir = filepath.Join(plan.WorkDir, "cage-assets")
		_, copied, err := StageCageAssets(plan.Options.CageAssetsDir, stageHostDir)
		if err != nil {
			return fmt.Errorf("stage Cage OS assets: %w", err)
		}
		fmt.Fprintf(stdout, "[2/6] Staged Cage OS assets (%d files): %s\n", len(copied), strings.Join(copied, ", "))
	}

	// 3. Instantiate execution runner (Native, WSL2, or Docker).
	runner, err := createRunner(ctx, plan, &activeSource, stdout, stderr)
	if err != nil {
		return err
	}

	// 4. Flatten input disk (and rebase backing chain if extracted diffdisk + basedisk).
	if activeSource.HasBackingChain && activeSource.BaseDiskPath != "" && activeSource.Kind == SourceAgeBackup {
		diffMapped, err := runner.MapPath(activeSource.DiskPath)
		if err != nil {
			return err
		}
		baseMapped, err := runner.MapPath(activeSource.BaseDiskPath)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "[3/6] Rebasing extracted backing chain (%s -> %s) ...\n", filepath.Base(activeSource.DiskPath), filepath.Base(activeSource.BaseDiskPath))
		if err := runner.Run(ctx, BuildRebaseCommand(diffMapped, baseMapped), stdout, stderr); err != nil {
			return fmt.Errorf("rebase diffdisk: %w", err)
		}
	}

	rawHostPath := filepath.Join(plan.WorkDir, plan.VMName+".raw")
	rawMapped, err := runner.MapPath(rawHostPath)
	if err != nil {
		return err
	}
	srcMapped, err := runner.MapPath(activeSource.DiskPath)
	if err != nil {
		return err
	}
	flattenInfo := activeSource
	flattenInfo.DiskPath = srcMapped
	fmt.Fprintf(stdout, "[3/6] Flattening source disk to standalone raw image via %s ...\n", runner.Kind())
	if err := runner.Run(ctx, BuildFlattenCommand(&flattenInfo, rawMapped), stdout, stderr); err != nil {
		return fmt.Errorf("flatten source disk: %w", err)
	}

	// 5. Offline guest sysprep & hardening.
	if !plan.Options.SkipClean {
		fmt.Fprintf(stdout, "[4/6] Running offline guest sysprep (mode=%s, network=%s) ...\n", plan.Options.Mode, plan.Options.Network)
		var scriptMapped string
		if runner.Kind() == BackendDocker {
			scriptMapped = "/usr/local/bin/cage-export-clean.sh"
		} else {
			scriptMapped, err = runner.MapPath(plan.Options.CleanScript)
			if err != nil {
				return err
			}
		}
		assetsMapped := ""
		if stageHostDir != "" {
			assetsMapped, err = runner.MapPath(stageHostDir)
			if err != nil {
				return err
			}
		}
		cleanCmd := BuildCleanCommand(scriptMapped, rawMapped, plan.Options.Mode, plan.Options.Network, plan.Arch, assetsMapped)
		if err := runner.Run(ctx, cleanCmd, stdout, stderr); err != nil {
			return fmt.Errorf("offline guest cleaning failed: %w", err)
		}
	} else {
		fmt.Fprintf(stdout, "[4/6] Skipping offline cleaning (--skip-clean).\n")
	}

	// Ensure 1 MiB alignment if VHDX requested (also record raw disk logical capacity for OVA).
	rawSizeBytes := int64(0)
	if HasFormat(plan.Options.Formats, FormatVHDX) {
		aligned, err := EnsureRawAlignedMiB(rawHostPath)
		if err != nil {
			return err
		}
		rawSizeBytes = aligned
	} else if st, err := os.Stat(rawHostPath); err == nil {
		rawSizeBytes = st.Size()
	}

	// 6. Convert to every requested target format.
	fmt.Fprintf(stdout, "[5/6] Exporting %d target format(s): %v ...\n", len(plan.Options.Formats), plan.Options.Formats)
	var writtenArtifacts []string
	producedVMDKPath := ""

	// Convert non-OVA formats first so OVA can reuse .vmdk if both vmdk and ova were requested.
	for _, f := range plan.Options.Formats {
		if f == FormatOVA {
			continue
		}
		outFileName := plan.VMName + f.FileExtension()
		outHostPath := filepath.Join(plan.OutputDir, outFileName)

		if f == FormatRaw {
			fmt.Fprintf(stdout, "      Writing %s ...\n", outFileName)
			if err := CopyFile(rawHostPath, outHostPath); err != nil {
				return fmt.Errorf("write raw image %s: %w", outFileName, err)
			}
			writtenArtifacts = append(writtenArtifacts, outFileName)
			continue
		}

		outMapped, err := runner.MapPath(outHostPath)
		if err != nil {
			return err
		}
		convCmd, err := BuildConvertCommand(rawMapped, f, outMapped)
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "      Converting -> %s ...\n", outFileName)
		if err := runner.Run(ctx, convCmd, stdout, stderr); err != nil {
			return fmt.Errorf("convert to %s: %w", f, err)
		}
		if f == FormatVMDK {
			producedVMDKPath = outHostPath
		}
		writtenArtifacts = append(writtenArtifacts, outFileName)
	}

	if HasFormat(plan.Options.Formats, FormatOVA) {
		vmdkPath := producedVMDKPath
		if vmdkPath == "" {
			vmdkPath = filepath.Join(plan.WorkDir, plan.VMName+"-disk1.vmdk")
			vmdkMapped, err := runner.MapPath(vmdkPath)
			if err != nil {
				return err
			}
			convCmd, err := BuildConvertCommand(rawMapped, FormatVMDK, vmdkMapped)
			if err != nil {
				return err
			}
			fmt.Fprintf(stdout, "      Converting streamOptimized VMDK for OVA ...\n")
			if err := runner.Run(ctx, convCmd, stdout, stderr); err != nil {
				return fmt.Errorf("convert streamOptimized VMDK for OVA: %w", err)
			}
		}
		ovaName := plan.VMName + ".ova"
		ovaHostPath := filepath.Join(plan.OutputDir, ovaName)
		fmt.Fprintf(stdout, "      Packaging DMTF OVA archive -> %s ...\n", ovaName)
		_, err := BuildOVA(OVASpec{
			VMName:            plan.VMName,
			VMDKPath:          vmdkPath,
			VMDKFileName:      plan.VMName + "-disk1.vmdk",
			DiskCapacityBytes: rawSizeBytes,
			CPUs:              plan.CPUs,
			MemoryMB:          plan.MemoryGB * 1024,
			GuestOS:           plan.Options.GuestOS,
		}, ovaHostPath)
		if err != nil {
			return fmt.Errorf("build OVA %s: %w", ovaName, err)
		}
		writtenArtifacts = append(writtenArtifacts, ovaName)
	}

	// 7. Write SHA256SUMS.txt & per-platform import helper scripts.
	fmt.Fprintf(stdout, "[6/6] Writing SHA256SUMS.txt and hypervisor import helper scripts ...\n")
	if _, err := WriteSHA256Sums(plan.OutputDir, writtenArtifacts); err != nil {
		return err
	}
	scaffolds, err := GenerateScaffolds(plan.OutputDir, ScaffoldConfig{
		VMName:      plan.VMName,
		Arch:        plan.Arch,
		CPUs:        plan.CPUs,
		MemoryGB:    plan.MemoryGB,
		Username:    plan.Options.Username,
		NetworkMode: plan.Options.Network,
		Formats:     plan.Options.Formats,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "\nExport complete!\n")
	fmt.Fprintf(stdout, "  Output directory : %s\n", plan.OutputDir)
	fmt.Fprintf(stdout, "  Images           : %s\n", strings.Join(writtenArtifacts, ", "))
	fmt.Fprintf(stdout, "  Checksums        : SHA256SUMS.txt\n")
	if len(scaffolds) > 0 {
		fmt.Fprintf(stdout, "  Import scripts   : %s\n", strings.Join(scaffolds, ", "))
	}
	return nil
}

func createRunner(ctx context.Context, plan *Plan, activeSource *SourceInfo, stdout, stderr io.Writer) (CommandRunner, error) {
	switch plan.ResolvedBackend {
	case BackendNative:
		return &NativeRunner{UseSudoForClean: true}, nil
	case BackendWSL:
		return &WSLRunner{Distro: plan.Options.WSLDistro}, nil
	case BackendDocker:
		mounts := []DockerMount{
			{HostDir: plan.WorkDir, ContainerDir: "/work/work"},
			{HostDir: plan.OutputDir, ContainerDir: "/work/out"},
		}
		srcDir := filepath.Dir(activeSource.DiskPath)
		if !isSubPath(plan.WorkDir, srcDir) {
			mounts = append(mounts, DockerMount{
				HostDir:      srcDir,
				ContainerDir: "/work/in",
				ReadOnly:     true,
			})
		}
		dr := &DockerRunner{
			Image:  plan.Options.DockerImage,
			Mounts: mounts,
		}
		if err := dr.EnsureImage(ctx, stdout, stderr); err != nil {
			return nil, err
		}
		return dr, nil
	default:
		return nil, fmt.Errorf("unsupported resolved backend %q", plan.ResolvedBackend)
	}
}

func isSubPath(parent, child string) bool {
	pAbs, err1 := filepath.Abs(parent)
	cAbs, err2 := filepath.Abs(child)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(pAbs, cAbs)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}
