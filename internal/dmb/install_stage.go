package dmb

import (
	"encoding/binary"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type InstallStage struct {
	Root    string
	Version string
	Binary  string
	Stage   string
}

func installStageDir(h *Host) (string, error) {
	versions := wsAbsolute(h, nativeJoin(deepmodebotHome(h), "versions"))
	if !installPlain(h, versions) {
		return "", UsageError{Message: "refusing linked versions directory: " + versions}
	}
	v, err := installNonce(h)
	if err != nil {
		return "", err
	}
	stage := nativeJoin(versions, "stage-"+v)
	if err := func() error {
		if err := h.Fs.MakeDirAll(versions); err != nil {
			return err
		}
		if err := h.Fs.CreateDirMode(stage, 448); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "cannot create staging directory: " + gateMapError(failure.Kind)}
	}
	return stage, nil
}

// A stripped Windows environment can omit both processor variables.
// In that case identify the running build from the PE machine field.
func installWindowsX64(data []byte) bool {
	if len(data) < 64 || binary.LittleEndian.Uint16(data[0:]) != 0x5a4d {
		return false
	}
	offset := int(binary.LittleEndian.Uint32(data[60:]))
	return offset >= 64 && offset+6 <= len(data) && binary.LittleEndian.Uint32(data[offset:]) == 0x4550 && binary.LittleEndian.Uint16(data[(offset+4):]) == 0x8664
}

func installStageTarget(h *Host) string {
	if sys.Target() == sys.Windows {
		found := h.Env.Var("PROCESSOR_ARCHITEW6432")
		if found == nil {
			found = new(rt.Or(h.Env.Var("PROCESSOR_ARCHITECTURE"), ""))
		}
		arch := *found
		if arch == "" {
			exe, err := studioExecutable(h)
			if err != nil {
				return ""
			}
			bytesValue, err := h.Fs.Read(exe)
			if err != nil {
				return ""
			}
			if installWindowsX64(bytesValue) {
				return "win32-x64"
			}
		}
		if rt.AsciiLower(arch) == "amd64" {
			return "win32-x64"
		}
		return ""
	}
	arch := installCommand(h, "/usr/bin/uname", []string{"-m"})
	if !arch.OK {
		return ""
	}
	if sys.Target() == sys.Linux && rt.Trim(arch.Stdout) == "x86_64" {
		return "linux-x64"
	}
	if sys.Target() == sys.MacOS && rt.Trim(arch.Stdout) == "arm64" {
		return "darwin-arm64"
	}
	return ""
}

// A manifest without the Go runtime describes an older build and cannot qualify this release.
func installPrebuilt(h *Host, root string, version, target string) (*string, error) {
	if target == "" {
		return nil, nil
	}
	manifest := nativeJoin(root, "prebuilt/manifest.json")
	if !fileExists(h, manifest) {
		return nil, nil
	}
	if !installPlain(h, manifest) {
		return nil, UsageError{Message: "refusing linked prebuilt manifest"}
	}
	raw, err := h.Fs.ReadText(manifest)
	if err != nil {
		return nil, UsageError{Message: "cannot read prebuilt manifest"}
	}
	metadata, err := jsonx.Parse(raw)
	if err != nil {
		return nil, UsageError{Message: "invalid prebuilt manifest"}
	}
	if !rt.Equal(hookString(metadata, "runtime"), new(runtimeName)) {
		return nil, nil
	}
	if !rt.Equal(hookString(metadata, "version"), new(version)) {
		return nil, UsageError{Message: "prebuilt manifest version mismatch"}
	}
	v, _ := metadata.Get("sha256")
	found := hookString(v, target)
	if found == nil {
		return nil, UsageError{Message: "missing prebuilt digest"}
	}
	expected := *found
	binaryValue := nativeJoin(root, "prebuilt/"+target+"/"+prebuiltName(target))
	ok2 := !installPlain(h, binaryValue) || !fileExists(h, binaryValue)
	if !ok2 {
		v2, err := installExecutableFingerprint(h, binaryValue)
		if err != nil {
			return nil, err
		}
		ok2 = v2 != expected
	}
	if ok2 {
		return nil, UsageError{Message: "prebuilt integrity check failed"}
	}
	return new(binaryValue), nil
}

func installGoSource(h *Host, root string) (string, error) {
	manifest := nativeJoin(root, "go.mod")
	entry := nativeJoin(root, "cmd/dmb/main.go")
	for _, path := range []string{manifest, entry} {
		if !installPlain(h, path) || !fileExists(h, path) {
			return "", UsageError{Message: "Go source unavailable: expected " + path}
		}
	}
	return root, nil
}

func installCompile(h *Host, root, stage string, quiet bool) (string, error) {
	source, err := installGoSource(h, root)
	if err != nil {
		return "", err
	}
	found := routeExecutable(h, "go")
	if found == nil {
		return "", UsageError{Message: "Go toolchain unavailable: install Go on PATH"}
	}
	compiler := *found
	target := nativeJoin(stage, "native-target")
	if err := h.Fs.CreateDir(target); err != nil {
		return "", UsageError{Message: "cannot create " + target}
	}
	binaryValue := nativeJoin(target, "dmb"+sys.ExeSuffix)
	cmd := sys.NewCommand(wsReal(h, compiler))
	cmd.Cwd = source
	cmd.Args = []string{"build", "-trimpath", "-o", binaryValue, "./cmd/dmb"}
	result, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			result = failure.Output
		case sys.IoError:
			return "", UsageError{Message: "Go build failed: " + gateMapError(failure.Kind)}
		}
	}
	output := result.Stdout + result.Stderr
	if result.Status != sys.ExitCode(0) {
		return "", UsageError{Message: "Go build failed: " + rt.Trim(output)}
	}
	if !quiet && !(rt.Trim(output) == "") {
		_ = h.Stdio.Write([]byte(rt.Trim(output) + "\n"))
	}
	if !installPlain(h, binaryValue) || !fileExists(h, binaryValue) {
		return "", UsageError{Message: "expected built binary at " + binaryValue}
	}
	return binaryValue, nil
}

func installProbe(h *Host, binaryValue, version string) error {
	if sys.Target() != sys.Windows {
		chmod := installCommand(h, "/bin/chmod", []string{"a+x", binaryValue})
		if !chmod.OK {
			return UsageError{Message: "cannot make staged binary executable: " + rt.Trim(chmod.Out)}
		}
	}
	runtimeValue := installCommand(h, binaryValue, []string{"--runtime"})
	if !runtimeValue.OK || rt.Trim(runtimeValue.Stdout) != runtimeMarker {
		return UsageError{Message: "staged binary is not a Go build"}
	}
	probe := installCommand(h, binaryValue, []string{"--version"})
	if !probe.OK || rt.Trim(probe.Stdout) != version {
		return UsageError{Message: "staged binary reports an unexpected version"}
	}
	return nil
}

func installStagePackage(h *Host, stage, version string) (string, error) {
	root := nativeJoin(stage, "node_modules/deepmodebot")
	metadata := nativeJoin(root, "package.json")
	invalid := UsageError{Message: "staged package is invalid or has an unexpected version"}
	if !installPlain(h, metadata) || !installPlain(h, nativeJoin(root, "plugins/deepmodebot")) || !installPackageValid(h, root) {
		return "", invalid
	}
	raw, err := h.Fs.ReadText(metadata)
	if err != nil {
		return "", invalid
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return "", invalid
	}
	if !rt.Equal(hookString(data, "name"), new("deepmodebot")) || !rt.Equal(hookString(data, "version"), new(version)) {
		return "", invalid
	}
	if _, err := installRuntimeFingerprint(h, root); err != nil {
		return "", err
	}
	return root, nil
}

func installStageUpgrade(h *Host, stage, version string) (InstallStage, error) {
	install := installCommand(h, "npm", []string{"install", "--prefix", stage, "--no-save", "--ignore-scripts", "deepmodebot@" + version})
	if !install.OK {
		return InstallStage{}, UsageError{Message: "npm install failed (" + strconv.Itoa(int(install.Code)) + "): " + firstChars(rt.Trim(install.Out), 300)}
	}
	root, err := installStagePackage(h, stage, version)
	if err != nil {
		return InstallStage{}, err
	}
	prebuilt, err := installPrebuilt(h, root, version, installStageTarget(h))
	if err != nil {
		return InstallStage{}, err
	}
	found := prebuilt
	if found == nil {
		v, err := installCompile(h, root, stage, true)
		if err != nil {
			return InstallStage{}, err
		}
		found = new(v)
	}
	binaryValue := *found
	if err := installProbe(h, binaryValue, version); err != nil {
		return InstallStage{}, err
	}
	return InstallStage{Root: root, Version: version, Binary: binaryValue, Stage: stage}, nil
}

func installSelfUpdate(h *Host, ver string, quiet, dryRunValue bool) (*InstallStage, error) {
	if doctorTool(h, "npm") == nil {
		return nil, nil
	}
	view := installCommand(h, "npm", []string{"view", "deepmodebot@latest", "name", "version", "bin", "--json"})
	found := installCommandJSON(view)
	if found == nil {
		return nil, nil
	}
	var latest jsonx.Value = *found
	decision := upgradeDecision(ver, view.Stdout, "deepmodebot")
	if !quiet {
		_ = h.Stdio.Write([]byte("self-update check: " + decision.Reason + "\n"))
	}
	if !decision.Install {
		return nil, nil
	}
	found2 := hookString(latest, "version")
	if found2 == nil {
		return nil, nil
	}
	version := *found2
	spec := "deepmodebot@" + version
	if dryRunValue {
		if !quiet {
			_ = h.Stdio.Write([]byte("self-update dry-run: would stage " + spec + " in a versioned runtime and sync clients\n"))
		}
		return new(InstallStage{Version: version}), nil
	}
	installLog(h, "installing upgrade: "+spec+" ("+decision.Reason+")")
	stage, err := installStageDir(h)
	if err != nil {
		return nil, err
	}
	ready, err := installStageUpgrade(h, stage, version)
	if err != nil {
		failure := err.(UsageError)
		if installPlain(h, stage) {
			_ = h.Fs.RemoveTree(stage)
		}
		installLog(h, "upgrade failed: "+failure.Message)
		return nil, UsageError{Message: failure.Message}
	}
	installLog(h, "staged "+spec+" at "+ready.Root)
	return new(ready), nil
}

// Bind the release to the running executable, independent of the caller's
// working directory, npm settings and any previously saved package root.
func installRunningPrebuilt(h *Host) (string, string, error) {
	invalid := UsageError{Message: "run build-native --prebuilt from the extracted release executable"}
	exe, err := studioExecutable(h)
	if err != nil {
		return "", "", invalid
	}
	root := exe
	for range 3 {
		v, err := rt.ParentPathIn(rt.HostFlavor(), root)
		if err != nil {
			return "", "", invalid
		}
		root = v
	}
	if !assetsMatch(h, root) || !installPlain(h, nativeJoin(root, "plugins/deepmodebot")) {
		return "", "", invalid
	}
	// This executable is already running, including under emulation or a minimal PATH.
	var target string
	subject := sys.Target()
	switch subject {
	case sys.Windows:
		target = "win32-x64"
	case sys.Linux:
		target = "linux-x64"
	case sys.MacOS:
		target = "darwin-arm64"
	default:
		return "", "", invalid
	}
	v, err := installPrebuilt(h, root, dmbVersion, target)
	if err != nil {
		return "", "", err
	}
	if v == nil {
		return "", "", invalid
	}
	source := *v
	if wsReal(h, source) != exe {
		return "", "", invalid
	}
	return root, source, nil
}

func installBuildLocal(h *Host, prebuilt bool) error {
	found := installLock(h)
	if found == nil {
		return UsageError{Message: "another installation is running"}
	}
	token := *found
	defer func() {
		installUnlock(h, token)
	}()
	v, err := installReadJournal(h)
	if err != nil {
		return err
	}
	if v != nil {
		return UsageError{Message: "pending upgrade recovery; run dmb update first"}
	}
	if prebuilt {
		root, source, err := installRunningPrebuilt(h)
		if err != nil {
			return err
		}
		if err := installPublishAliases(h, root, source); err != nil {
			return err
		}
		return nil
	}
	root2, err := installPkgRoot(h, installReadState(h), false)
	if err != nil {
		return err
	}
	stage, err := installStageDir(h)
	if err != nil {
		return err
	}
	defer func() {
		if installPlain(h, stage) {
			_ = h.Fs.RemoveTree(stage)
		}
	}()
	binaryValue, err := installCompile(h, root2, stage, false)
	if err != nil {
		return err
	}
	if err := installProbe(h, binaryValue, installPkgVersion(h, root2)); err != nil {
		return err
	}
	if err := installPublishAliases(h, root2, binaryValue); err != nil {
		return err
	}
	return nil
}

func installPublishAliases(h *Host, root, binaryValue string) error {
	bin := nativeJoin(deepmodebotHome(h), "bin")
	ext := sys.ExeSuffix
	for _, alias := range installAliases {
		if _, err := installCheckAlias(h, nativeJoin(bin, alias+ext)); err != nil {
			return err
		}
	}
	state := installReadState(h)
	state.PkgRoot = new(wsReal(h, root))
	state.Version = new(installPkgVersion(h, root))
	v, err := installRuntimeFingerprint(h, root)
	if err != nil {
		return err
	}
	state.RuntimeSha256 = new(v)
	path, err := installAliasesFrom(h, binaryValue, bin)
	if err != nil {
		return err
	}
	v2, err := installExecutableFingerprint(h, path)
	if err != nil {
		return err
	}
	state.ExecutableSha256 = new(v2)
	if err := installWriteState(h, state); err != nil {
		return err
	}
	_ = h.Stdio.Write([]byte("Installed native binaries to " + bin + "\n"))
	return nil
}

func installBuildNative(h *Host, prebuilt bool) byte {
	if err := installBuildLocal(h, prebuilt); err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmodebot: " + failure.Message)
		return 1
	}
	return 0
}
