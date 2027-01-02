package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func installRecoveryDestinations(h *Host) []string {
	primary := installStatePath(h, "bin")
	ext := sys.ExeSuffix
	var paths []string
	for _, alias := range installAliases {
		paths = append(paths, nativeJoin(primary, alias+ext))
	}
	if found := installFindActiveUserPathBinDir(h, homeDir(h), h.Env.Var("PATH"), primary); found != nil {
		for _, alias2 := range []string{"dmb", "deepmode"} {
			paths = append(paths, nativeJoin(*found, alias2+ext))
		}
	}
	return paths
}

// The staged native build and the prebuilt release put their backups at
// different depths. Accept only those two layouts beneath this install.
func installBackupDirValid(h *Host, dir string) bool {
	base := rt.Replace(installStatePath(h, "versions"), "\\", "/")
	suffix, ok := strings.CutPrefix(rt.Replace(dir, "\\", "/"), base+"/stage-")
	if !ok {
		return false
	}
	split, ok2 := rt.Find(suffix, "/")
	if !ok2 {
		return false
	}
	if split != 24 {
		return false
	}
	for i := range split {
		if !rt.IsASCIIHexDigit(suffix[i]) {
			return false
		}
	}
	tail := suffix[split:len(suffix)]
	return (tail == "/previous-binaries" || tail == "/node_modules/deepmodebot/previous-binaries") && installPlain(h, dir)
}

func installCheckAlias(h *Host, path string) (bool, error) {
	if !installPlain(h, path) {
		return false, UsageError{Message: "unsafe upgrade binary path: " + path}
	}
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return false, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return false, UsageError{Message: path + ": " + gateMapError(failure2.Kind)}
		}
	}
	if meta.Kind != sys.KindFile {
		return false, UsageError{Message: "expected a regular binary: " + path}
	}
	return true, nil
}

func installPrepareUpgradeJournal(h *Host, previous InstallState, backupDir string) (UpgradeJournal, error) {
	if !installBackupDirValid(h, backupDir) {
		return UpgradeJournal{}, UsageError{Message: "invalid upgrade backup directory: " + backupDir}
	}
	primary := installStatePath(h, "bin")
	if !installPlain(h, primary) {
		return UpgradeJournal{}, UsageError{Message: "unsafe upgrade bin directory: " + primary}
	}
	for _, path := range []string{backupDir, primary} {
		if err := h.Fs.MakeDirAll(path); err != nil {
			failure := err.(sys.IoError)
			return UpgradeJournal{}, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		}
	}
	var binaries []BinaryBackup
	for _, destination := range installRecoveryDestinations(h) {
		var backup *string
		v, err := installCheckAlias(h, destination)
		if err != nil {
			return UpgradeJournal{}, err
		}
		if v {
			file := nativeJoin(backupDir, strconv.Itoa(len(binaries))+".bin")
			if _, err := h.Fs.CopyFileWith(destination, file, sys.CopyOptions{Overwrite: sys.FailIfExists}); err != nil {
				failure := err.(sys.IoError)
				return UpgradeJournal{}, UsageError{Message: "cannot back up " + destination + ": " + gateMapError(failure.Kind)}
			}
			if !installEqual(h, destination, file) {
				return UpgradeJournal{}, UsageError{Message: "backup differs from " + destination}
			}
			backup = new(file)
		}
		binaries = append(binaries, BinaryBackup{Destination: destination, Backup: backup})
	}
	return UpgradeJournal{Previous: rt.Clone(previous), Binaries: binaries}, nil
}

func installValidateBackups(h *Host, binaries []BinaryBackup) error {
	allowed := installRecoveryDestinations(h)
	if len(binaries) != len(installAliases) && len(binaries) != len(allowed) {
		return UsageError{Message: "invalid upgrade journal alias list"}
	}
	stage := ""
	for i := range len(binaries) {
		target := binaries[i].Destination
		if target != allowed[i] {
			return UsageError{Message: "unexpected upgrade destination: " + target}
		}
		if _, err := installCheckAlias(h, target); err != nil {
			return err
		}
		if found := binaries[i].Backup; found != nil {
			parent, _ := rt.ParentPathIn(rt.HostFlavor(), *found)
			ok := !installBackupDirValid(h, parent) || *found != nativeJoin(parent, strconv.Itoa(i)+".bin") || !(stage == "") && parent != stage
			if !ok {
				v, err := installCheckAlias(h, *found)
				if err != nil {
					return err
				}
				ok = !v
			}
			if ok {
				return UsageError{Message: "invalid upgrade backup: " + *found}
			}
			stage = parent
		}
	}
	return nil
}

func installRestoreUpgradeBinaries(h *Host, binaries []BinaryBackup) error {
	if err := installValidateBackups(h, binaries); err != nil {
		return err
	}
	for _, binaryValue := range binaries {
		dst := binaryValue.Destination
		if binaryValue.Backup != nil {
			if err := installCopyBinaryFile(h, *binaryValue.Backup, dst); err != nil {
				return err
			}
		} else if err := h.Fs.Remove(dst); err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return UsageError{Message: "cannot remove " + dst + ": " + gateMapError(failure2.Kind)}
			}
		}
	}
	return nil
}

func installRecoverUpgrade(h *Host) error {
	if !installPlain(h, installStatePath(h, "upgrade-journal.json")) {
		return UsageError{Message: "unsafe upgrade journal path"}
	}
	v, err := installReadJournal(h)
	if err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	journal := *v
	previous := journal.Previous
	root := rt.Or(previous.PkgRoot, "")
	if !installPlain(h, root) || !installPlain(h, nativeJoin(root, "package.json")) || !installPlain(h, nativeJoin(root, "plugins/deepmodebot")) || !installPackageValid(h, root) {
		return UsageError{Message: "upgrade recovery needs the previous package root"}
	}
	if !installPlain(h, installStatePath(h, "state.json")) {
		return UsageError{Message: "unsafe install state path"}
	}
	if previous.Version == nil {
		return UsageError{Message: "upgrade recovery needs the previous version"}
	}
	version := *previous.Version
	if !installVersionName(version) {
		return UsageError{Message: "upgrade recovery needs a valid previous version"}
	}
	if err := installRestoreUpgradeBinaries(h, journal.Binaries); err != nil {
		return err
	}
	results := installSyncClients(h, previous.Clients, root, version)
	if !installReport(h, results, false) {
		return UsageError{Message: "upgrade recovery failed; journal retained for retry"}
	}
	if err := installWriteState(h, previous); err != nil {
		return err
	}
	if err := installClearJournal(h); err != nil {
		return err
	}
	return nil
}
