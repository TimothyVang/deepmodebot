package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type InstallSource struct {
	Root    string
	Version string
	Home    string
}

type InstallOptions struct {
	Clients    *string
	Prebuilt   bool
	Quiet      bool
	Dry        bool
	Auto       bool
	Init       bool
	Yes        bool
	SelfUpdate bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *InstallOptions) SetDefaults() {
	v.Auto = true
	v.Init = true
	v.SelfUpdate = true
}

func installSwitch(command, arg string, opts *InstallOptions, valid *bool) {
	switch arg {
	case "--dry-run":
		opts.Dry = true
	case "--quiet":
		opts.Quiet = true
	case "--yes":
		opts.Yes = true
		*valid = *valid && command == "setup"
	case "--no-init":
		opts.Init = false
		*valid = *valid && command == "setup"
	case "--no-auto-update":
		opts.Auto = false
		*valid = *valid && command == "setup"
	case "--no-self-update":
		opts.SelfUpdate = false
		*valid = *valid && command == "update"
	default:
		*valid = false
	}
}

func installOptions(h *Host, command string, args []string) (*InstallOptions, error) {
	var suffix string
	switch command {
	case "build-native":
		suffix = " [--prebuilt]"
	case "setup":
		suffix = " [--clients LIST] [--no-init] [--no-auto-update] [--yes] [--quiet] [--dry-run]"
	case "update":
		suffix = " [--no-self-update] [--quiet] [--dry-run]"
	default:
		suffix = ""
	}
	usage := "Usage: dmb " + command + suffix
	opts := InstallOptions{Auto: true, Init: true, SelfUpdate: true}
	var seen rt.Set[string]
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "-h" || arg == "--help" {
			rulesPrint(h, usage)
			return nil, nil
		}
		key := rt.Split(arg, "=")[0]
		valid := !seen.Has(key)
		seen.Insert(key)
		if command == "build-native" {
			valid = valid && arg == "--prebuilt"
			opts.Prebuilt = true
		} else if command == "setup" && key == "--clients" {
			var value string
			if key == arg {
				i++
				v, _ := rt.At(args, i-1)
				value = v
			} else {
				value = arg[len(key)+1 : len(arg)]
			}
			if value == "" || strings.HasPrefix(value, "-") {
				valid = false
			}
			opts.Clients = new(value)
		} else if suffix == "" {
			valid = false
		} else {
			installSwitch(command, arg, &opts, &valid)
		}
		if !valid {
			return nil, UsageError{Message: command + ": unexpected or incomplete argument " + arg + "\n" + usage}
		}
	}
	return new(opts), nil
}

func installDetectClients(h *Host, only *string) ([]string, error) {
	var unknown []string
	var ids []string
	for _, raw := range rt.Split(rt.Or(only, "claude,omp,codex,agy"), ",") {
		id := rt.Trim(raw)
		if id == "" {
			continue
		}
		found := installClientByID(id)
		if found == nil {
			unknown = append(unknown, id)
			continue
		}
		client := *found
		if doctorTool(h, client.Bin) != nil {
			ids = append(ids, id)
		}
	}
	if !(len(unknown) == 0) {
		return nil, UsageError{Message: "unknown client(s): " + strings.Join(unknown, ", ") + " (use claude, omp, codex, agy)"}
	}
	return ids, nil
}

func installSyncClients(h *Host, ids []string, root, ver string) []ClientResult {
	var results []ClientResult
	source := InstallSource{Root: root, Version: ver, Home: homeDir(h)}
	for _, id := range ids {
		found := installClientByID(id)
		if found == nil {
			results = append(results, ClientResult{ID: id, OK: false, Detail: "unknown client"})
			continue
		}
		client := *found
		if doctorTool(h, client.Bin) == nil {
			results = append(results, ClientResult{ID: id, OK: false, Detail: "not on PATH, skipped"})
			continue
		}
		results = append(results, installEnsureClient(h, id, source))
	}
	return results
}

func installLabel(id string) string {
	found := installClientByID(id)
	if found == nil {
		return id
	}
	client := *found
	return client.Label
}

func installReport(h *Host, results []ClientResult, quiet bool) bool {
	ok := true
	for _, r := range results {
		if !quiet {
			var tag string
			if r.OK {
				tag = "ok  "
			} else {
				tag = "FAIL"
			}
			rulesPrint(h, "  "+tag+" "+installLabel(r.ID)+": "+r.Detail)
		}
		if !r.OK {
			ok = false
		}
	}
	return ok
}

func installPrompt(h *Host) bool {
	if err := h.Stdio.Write([]byte("Apply? [Y/n] ")); err != nil {
		return false
	}
	input := []byte(nil)
	v, _ := h.Stdio.Read(&input)
	if v == 0 {
		return false
	}
	v2, err := rt.Text(input)
	if err != nil {
		v2 = "no"
	}
	answer := rt.AsciiLower(rt.Trim(v2))
	return answer == "" || answer == "yes" || answer == "y"
}

func installPlan(h *Host, opts InstallOptions, ids []string, git *string, root, ver string) {
	rulesPrint(h, "deepmodebot "+ver+" from "+root+"\nPlan:")
	for _, id := range ids {
		rulesPrint(h, "  - "+installLabel(id)+": install or update the deepmodebot plugin")
	}
	rulesPrint(h, "  - install `dmb` aliases in "+nativeJoin(deepmodebotHome(h), "bin")+" and ensure it is on User PATH")
	if opts.Auto {
		rulesPrint(h, "  - turn on hourly auto-update (dmb update --quiet)")
	}
	if git != nil {
		rulesPrint(h, "  - bootstrap "+*git+" (.deepmodebot/ci.yml, policy.xml, memory DB, AGENTS.md, CLAUDE.md)")
	}
}

func installBootstrap(h *Host, git *string, opts InstallOptions, ok *bool) {
	if git != nil {
		v, err := projectSetupCLI(h, []string{"--root", *git}, false)
		if err != nil {
			v = 1
		}
		if v != 0 {
			*ok = false
			if !opts.Quiet {
				h.Stdio.Eprintln("  FAIL repo bootstrap (" + *git + "): exited non-zero")
			}
		}
	}
}

func installSetup(h *Host, opts InstallOptions) (byte, error) {
	root, err := installPkgRoot(h, installReadState(h), false)
	if err != nil {
		return 0, err
	}
	ver := installPkgVersion(h, root)
	ids, err := installDetectClients(h, opts.Clients)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmodebot: " + failure.Message)
		return 1, nil
	}
	if len(ids) == 0 {
		rulesPrint(h, "No supported tool found on PATH (claude, omp, codex, agy).")
		return 1, nil
	}
	var git *string
	if opts.Init {
		git = installGitRoot(h)
	} else {
		git = nil
	}
	if !opts.Quiet {
		installPlan(h, opts, ids, git, root, ver)
	}
	if opts.Dry {
		return 0, nil
	}
	if !opts.Yes && !installPrompt(h) {
		return 1, nil
	}
	installed := installSetupUserBinAndPath(h, opts.Quiet)
	results := installSyncClients(h, ids, root, ver)
	ok := installReport(h, results, opts.Quiet) && installed
	exe, err := studioExecutable(h)
	if err != nil {
		return 0, UsageError{Message: "cannot resolve current executable"}
	}
	state := InstallState{
		Clients:          ids,
		Version:          new(ver),
		PkgRoot:          new(root),
		LastUpdate:       new(installNowIso8601Ms(h)),
		LastResult:       rt.Try(jsonx.Parse(jsonx.Encode(results))).Option(),
		ExecutableSha256: rt.Try(installExecutableFingerprint(h, exe)).Option(),
		RuntimeSha256:    rt.Try(installRuntimeFingerprint(h, root)).Option(),
	}
	if opts.Auto {
		enabled, detail := installEnableAutoUpdate(h, exe)
		state.AutoUpdate = enabled
		var tag string
		if enabled {
			tag = "ok  "
		} else {
			tag = "FAIL"
		}
		if !opts.Quiet {
			rulesPrint(h, "  "+tag+" auto-update: "+detail)
		}
	}
	if err := installWriteState(h, state); err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("deepmodebot setup: cannot save installation state: " + failure.Message)
			ok = false
		}
	}
	installBootstrap(h, git, opts, &ok)
	if !opts.Quiet {
		var v string
		if ok {
			v = "Done. Restart open tools to load the new version."
		} else {
			v = "Some tools failed; the hourly update retries them."
		}
		rulesPrint(h, v)
	}
	if ok {
		return 0, nil
	}
	return 1, nil
}

func installUninstall(h *Host) byte {
	state := installReadState(h)
	var failed []string
	for _, id := range state.Clients {
		found := installClientByID(id)
		if found == nil {
			continue
		}
		client := *found
		if doctorTool(h, client.Bin) == nil {
			continue
		}
		result := installUninstallClient(h, id)
		if !installReport(h, []ClientResult{result}, false) {
			failed = append(failed, id)
		}
	}
	installDisableAutoUpdate(h)
	if len(failed) == 0 {
		installClearState(h)
		rulesPrint(h, "Removed. To remove the package itself: npm uninstall -g deepmodebot")
		return 0
	}
	state.Clients = slices.Clone(failed)
	state.AutoUpdate = false
	if err := installWriteState(h, state); err != nil {
		switch failure := err.(type) {
		case UsageError:
			h.Stdio.Eprintln("deepmodebot uninstall: cannot save installation state: " + failure.Message)
		}
	}
	h.Stdio.Eprintln("deepmodebot uninstall: failed to remove " + strings.Join(failed, ", ") + " (kept in state for retry).")
	return 1
}
