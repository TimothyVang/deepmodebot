package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func installCommitUpdate(h *Host, state InstallState, staged *InstallStage, quiet bool) (bool, error) {
	next := rt.Clone(state)
	var journal *UpgradeJournal
	if staged != nil {
		backup := nativeJoin(staged.Stage, "previous-binaries")
		plan, err := installPrepareUpgradeJournal(h, state, backup)
		if err != nil {
			return false, err
		}
		if err := installWriteJournal(h, plan); err != nil {
			return false, err
		}
		journal = new(plan)
		next.PkgRoot = new(staged.Root)
		next.Version = new(staged.Version)
	}
	root := rt.Or(next.PkgRoot, "")
	version := rt.Or(next.Version, "")
	results := installSyncClients(h, next.Clients, root, version)
	ok := installReport(h, results, quiet)
	if journal != nil && staged != nil {
		if !ok {
			return false, UsageError{Message: "client synchronization failed"}
		}
		for _, entry := range journal.Binaries {
			if err := installCopyBinaryFile(h, staged.Binary, entry.Destination); err != nil {
				return false, err
			}
		}
		v, err := installExecutableFingerprint(h, staged.Binary)
		if err != nil {
			return false, err
		}
		next.ExecutableSha256 = new(v)
	}
	v2, err := installRuntimeFingerprint(h, root)
	if err != nil {
		return false, err
	}
	next.RuntimeSha256 = new(v2)
	next.LastUpdate = new(installNowIso8601Ms(h))
	next.LastResult = rt.Try(jsonx.Parse(jsonx.Encode(results))).Option()
	if err := installWriteState(h, next); err != nil {
		return false, err
	}
	if staged != nil {
		if err := installClearJournal(h); err != nil {
			return false, err
		}
		backup := nativeJoin(staged.Stage, "previous-binaries")
		if installBackupDirValid(h, backup) && installPlain(h, backup) {
			if err := h.Fs.RemoveTree(backup); err != nil {
				installLog(h, "retained upgrade scratch previous-binaries")
			}
		}
	}
	var summary []string
	for _, result := range results {
		var tag string
		if result.OK {
			tag = "ok"
		} else {
			tag = "FAIL"
		}
		summary = append(summary, result.ID+"="+tag+" ("+result.Detail+")")
	}
	installLog(h, version+": "+strings.Join(summary, "; "))
	return ok, nil
}

func installUpdate(h *Host, opts InstallOptions) byte {
	st := installReadState(h)
	if len(st.Clients) == 0 {
		rulesPrint(h, "Nothing configured yet. Run: dmb setup")
		return 1
	}
	root, err := installPkgRoot(h, st, false)
	if err != nil {
		failure := err.(UsageError)
		if !opts.Quiet {
			h.Stdio.Eprintln("deepmodebot update: " + failure.Message)
		}
		return 1
	}
	ver := installPkgVersion(h, root)
	st.PkgRoot = new(root)
	st.Version = new(ver)
	var staged *InstallStage
	if opts.SelfUpdate {
		v, err := installSelfUpdate(h, ver, opts.Quiet, opts.Dry)
		if err != nil {
			failure := err.(UsageError)
			if !opts.Quiet {
				h.Stdio.Eprintln("self-update: " + failure.Message)
			}
			return 1
		}
		staged = v
	}
	if opts.Dry {
		if !opts.Quiet && staged == nil {
			var ids []string
			for _, id := range st.Clients {
				ids = append(ids, jsonx.Encode(id))
			}
			rulesPrint(h, "dry-run: would sync clients ["+strings.Join(ids, ", ")+"]")
		}
		return 0
	}
	ok, err := installCommitUpdate(h, st, staged, opts.Quiet)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmodebot update: " + failure.Message)
		if staged != nil {
			if err := installRecoverUpgrade(h); err != nil {
				switch failure2 := err.(type) {
				case UsageError:
					h.Stdio.Eprintln("deepmodebot update: rollback incomplete: " + failure2.Message)
				}
			}
		}
		return 1
	}
	rulesCLI(h, []string{"watch", "check", "--notify", "toast,orca"}, false)
	if ok {
		return 0
	}
	return 1
}

func installLocked(h *Host, command string, opts InstallOptions) (byte, error) {
	found := installLock(h)
	if found == nil {
		if command == "update" {
			if !opts.Quiet {
				h.Stdio.Eprintln("Another installation is running or the update lock is unavailable.")
			}
			return 1, nil
		}
		return 0, UsageError{Message: "another installation is running"}
	}
	token := *found
	defer func() {
		installUnlock(h, token)
	}()
	if opts.Dry {
		journal, err := installReadJournal(h)
		if err != nil {
			failure := err.(UsageError)
			return 0, UsageError{Message: "cannot read upgrade journal: " + failure.Message}
		}
		if journal != nil {
			return 0, UsageError{Message: "pending upgrade recovery; run without --dry-run"}
		}
	} else if err := installRecoverUpgrade(h); err != nil {
		return 0, err
	}
	if command == "setup" {
		v, err := installSetup(h, opts)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	if command == "update" {
		return installUpdate(h, opts), nil
	}
	return installUninstall(h), nil
}

func installCLI(h *Host, command string, args []string) byte {
	parsed, err := installOptions(h, command, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2
	}
	if parsed == nil {
		return 0
	}
	opts := *parsed
	if command == "doctor" {
		if installDoctor(h) == 0 {
			return 0
		}
		return 1
	}
	if command == "build-native" {
		return installBuildNative(h, opts.Prebuilt)
	}
	v, err := installLocked(h, command, opts)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("deepmodebot " + command + ": " + failure.Message)
			v = 1
		}
	}
	return v
}
