package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const installRetired string = ".dmb-retired-"

var installAliases []string = []string{"dmb", "deepmode", "deepmodebot", "dmb-gate", "dmb-net", "dmb-studio"}

func installNonce(h *Host) (string, error) {
	bytesValue, err := h.Random.Bytes(12)
	if err != nil {
		return "", UsageError{Message: "cannot generate binary staging name"}
	}
	return hex.EncodeToString(bytesValue), nil
}

func installVacate(h *Host, path string) error {
	var kind sys.IoKind
	subject := rt.TryUnit(h.Fs.Remove(path))
	if subject.Err == nil {
		return nil
	}
	errValue := subject.Err.(sys.IoError)
	kind = errValue.Kind
	if kind == sys.NotFound {
		return nil
	}
	errorValue := UsageError{Message: gateMapError(kind)}
	if sys.Target() != sys.Windows || kind != sys.Denied || !fileExists(h, path) {
		return errorValue
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return errorValue
	}
	alias, err := rt.FileNameIn(rt.HostFlavor(), path)
	if err != nil {
		return errorValue
	}
	nonce, err := installNonce(h)
	if err != nil {
		return err
	}
	retired := nativeJoin(dir, installRetired+nonce+"-"+alias)
	if err := h.Fs.Rename(path, retired); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func installSweepRetired(h *Host, dir string) {
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		if entry.Kind == sys.KindFile && strings.HasPrefix(entry.Name, installRetired) {
			_ = h.Fs.Remove(nativeJoin(dir, entry.Name))
		}
	}
}

func installRetainPreviousAlias(h *Host, dst, backup string) error {
	if err := installVacate(h, backup); err != nil {
		failure := err.(UsageError)
		return UsageError{Message: "previous alias still in use " + backup + ": " + failure.Message}
	}
	if rt.TryUnit(h.Fs.Link(dst, backup)).Err == nil {
		return nil
	}
	if _, err := h.Fs.CopyFileWith(dst, backup, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed retaining " + dst + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func installReplaceBinary(h *Host, staged string, dst, backup string) error {
	var kind sys.IoKind
	subject := rt.TryUnit(h.Fs.Rename(staged, dst))
	if subject.Err == nil {
		return nil
	}
	errValue := subject.Err.(sys.IoError)
	kind = errValue.Kind
	if sys.Target() != sys.Windows || kind != sys.Denied || !fileExists(h, backup) {
		return UsageError{Message: "failed installing " + dst + ": " + gateMapError(kind)}
	}
	if err := installVacate(h, backup); err != nil {
		return err
	}
	if err := h.Fs.Rename(dst, backup); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed installing " + dst + ": " + gateMapError(failure.Kind)}
	}
	if err := h.Fs.Rename(staged, dst); err != nil {
		failure := err.(sys.IoError)
		message := "failed installing " + dst + ": " + gateMapError(failure.Kind)
		if err := h.Fs.Rename(backup, dst); err != nil {
			failure2 := err.(sys.IoError)
			return UsageError{Message: message + "; restore from " + backup + " failed: " + gateMapError(failure2.Kind)}
		}
		return UsageError{Message: message}
	}
	return nil
}

func installCopyBinaryFile(h *Host, src, dst string) error {
	source, err := normCompareKey(h, src)
	if err != nil {
		return UsageError{Message: "cannot resolve binary source " + src}
	}
	target, err := normCompareKey(h, dst)
	if err != nil {
		return UsageError{Message: "invalid binary destination " + dst}
	}
	if source == target {
		return nil
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), dst)
	if err != nil {
		return UsageError{Message: "invalid binary destination " + dst}
	}
	alias, err := rt.FileNameIn(rt.HostFlavor(), dst)
	if err != nil {
		return UsageError{Message: "missing binary alias name"}
	}
	backup := nativeJoin(dir, ".dmb-previous-"+alias)
	suffix, err := installNonce(h)
	if err != nil {
		return err
	}
	staged := nativeJoin(dir, ".dmb-stage-"+suffix)
	defer func() {
		installSweepRetired(h, dir)
	}()
	if _, err := h.Fs.CopyFileWith(src, staged, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed staging " + dst + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Remove(staged)
	}()
	hash, err := installExecutableFingerprint(h, staged)
	if err != nil {
		return err
	}
	v, err := installExecutableFingerprint(h, src)
	if err != nil {
		return err
	}
	if v != hash {
		return UsageError{Message: "staged binary differs from " + src}
	}
	v2, _ := h.Fs.Exists(dst)
	if v2 {
		old, err := installExecutableFingerprint(h, dst)
		if err != nil {
			return err
		}
		if old == hash {
			return nil
		}
		if err := installRetainPreviousAlias(h, dst, backup); err != nil {
			return err
		}
	}
	if err := installReplaceBinary(h, staged, dst, backup); err != nil {
		return err
	}
	return nil
}

func installAliasesFrom(h *Host, src, binDir string) (string, error) {
	if err := h.Fs.MakeDirAll(binDir); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: "failed creating " + binDir + ": " + gateMapError(failure.Kind)}
	}
	ext := sys.ExeSuffix
	for _, alias := range installAliases {
		if err := installCopyBinaryFile(h, src, nativeJoin(binDir, alias+ext)); err != nil {
			return "", err
		}
	}
	return nativeJoin(binDir, "dmb"+ext), nil
}

func installBinAliases(h *Host, binDir string) (string, error) {
	src, err := studioExecutable(h)
	if err != nil {
		failure := err.(DbError)
		return "", UsageError{Message: "cannot locate current executable: " + failure.Message}
	}
	v, err := installAliasesFrom(h, src, binDir)
	if err != nil {
		return "", err
	}
	return v, nil
}

func installMirrorDmbBinary(h *Host, src, targetDir string) (string, error) {
	ext := sys.ExeSuffix
	dst := nativeJoin(targetDir, "dmb"+ext)
	if err := installCopyBinaryFile(h, src, dst); err != nil {
		return "", err
	}
	_ = installCopyBinaryFile(h, src, nativeJoin(targetDir, "deepmode"+ext))
	return dst, nil
}

func installPathKeys(h *Host, raw string) rt.Set[string] {
	var keys rt.Set[string]
	for _, entry := range rt.SplitPaths(raw) {
		key, err := normCompareKey(h, entry)
		if err != nil {
			continue
		}
		keys.Insert(key)
	}
	return keys
}

func installFindActiveUserPathBinDir(h *Host, home string, pathEnv *string, primaryBinDir string) *string {
	if pathEnv == nil {
		return nil
	}
	raw := *pathEnv
	primary, err := normCompareKey(h, primaryBinDir)
	if err != nil {
		return nil
	}
	active := installPathKeys(h, raw)
	var candidates []string
	if found := h.Env.Var("CARGO_HOME"); found != nil {
		candidates = append(candidates, nativeJoin(*found, "bin"))
	}
	for _, child := range []string{".cargo/bin", ".local/bin", "bin"} {
		candidates = append(candidates, nativeJoin(home, child))
	}
	for _, candidate := range candidates {
		if !wsIsDir(h, candidate) {
			continue
		}
		key, err := normCompareKey(h, candidate)
		if err != nil {
			continue
		}
		if key != primary && active.Has(key) {
			return new(candidate)
		}
	}
	return nil
}

func installUserPathCommand(h *Host, binDir string) sys.Command {
	script := strings.Join([]string{"$entry = $env:DMB_ADD_PATH_DIR", "$userPath = [Environment]::GetEnvironmentVariable('Path', 'User')", "if ($null -eq $userPath) { $userPath = '' }", "$parts = @($userPath -split ';' | Where-Object { $_ -and $_.Trim() -ne '' })", "$normEntry = $entry.TrimEnd('\\').ToLowerInvariant()", "$exists = $false", "foreach ($p in $parts) {", "  if ($p.TrimEnd('\\').ToLowerInvariant() -eq $normEntry) { $exists = $true; break }", "}", "if (-not $exists) {", "  $next = (@($entry) + $parts) -join ';'", "  [Environment]::SetEnvironmentVariable('Path', $next, 'User')", "  Write-Output 'ADDED'", "} else {", "  Write-Output 'PRESENT'", "}"}, "\n")
	cmd := sys.NewCommand("powershell")
	cmd.Args = []string{"-NoProfile", "-NonInteractive", "-Command", script}
	env := []string{"DMB_ADD_PATH_DIR=" + binDir}
	for _, pair := range h.Env.Entries() {
		name, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if rt.AsciiLower(name) == "dmb_add_path_dir" {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, name+"="+value)
	}
	cmd.Env = new(env)
	return cmd
}

func installEnsureBinDirOnUserPath(h *Host, binDir string) (bool, string) {
	key, _ := normCompareKey(h, binDir)
	active := installPathKeys(h, rt.Or(h.Env.Var("PATH"), "")).Has(key)
	if sys.Target() != sys.Windows {
		if active {
			return true, binDir + " already on PATH"
		}
		return true, "add to your shell rc: export PATH=\"" + binDir + ":$PATH\""
	}
	output, err := h.Process.Run(installUserPathCommand(h, binDir))
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			output = failure.Output
		case sys.IoError:
			detail := firstChars(gateMapError(failure.Kind), 180)
			return active, "could not update Windows User PATH (" + detail + "); add " + binDir + " manually"
		}
	}
	if output.Status == sys.ExitCode(0) {
		if strings.Contains(output.Stdout, "ADDED") {
			return true, "added " + binDir + " to Windows User PATH"
		}
		return true, binDir + " already on Windows User PATH"
	}
	detail := firstChars(rt.Trim(strings.Join([]string{output.Stdout, output.Stderr}, "")), 180)
	return active, "could not update Windows User PATH (" + detail + "); add " + binDir + " manually"
}

func installMirrorNote(h *Host, binDir string, quiet bool) string {
	current, err := studioExecutable(h)
	if err != nil {
		return ""
	}
	found := installFindActiveUserPathBinDir(h, homeDir(h), h.Env.Var("PATH"), binDir)
	if found == nil {
		return ""
	}
	dir := *found
	mirrored, err := installMirrorDmbBinary(h, current, dir)
	if err != nil {
		failure := err.(UsageError)
		if !quiet {
			_ = h.Stdio.Write([]byte("  WARN active-PATH mirror (" + dir + "): " + failure.Message + "\n"))
		}
		return ""
	}
	return "; mirrored " + mirrored
}

func installSetupUserBinAndPath(h *Host, quiet bool) bool {
	binDir := nativeJoin(deepmodebotHome(h), "bin")
	path, err := installBinAliases(h, binDir)
	if err != nil {
		failure := err.(UsageError)
		if !quiet {
			_ = h.Stdio.Write([]byte("  WARN bin install: " + failure.Message + "\n"))
		}
		return doctorTool(h, "dmb") != nil
	}
	note := installMirrorNote(h, binDir, quiet)
	ok, detail := installEnsureBinDirOnUserPath(h, binDir)
	reachable := fileExists(h, path) || doctorTool(h, "dmb") != nil
	if !quiet {
		var status string
		if ok && reachable {
			status = "ok  "
		} else {
			status = "WARN"
		}
		var verified string
		if reachable {
			verified = "verified"
		} else {
			verified = "not found"
		}
		_ = h.Stdio.Write([]byte("  " + status + " PATH / bin: " + detail + note + " (dmb binary " + verified + ")\n"))
	}
	return reachable
}
