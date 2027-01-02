package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const installDoctorLimit int = 4 * 1024 * 1024

func installDoctorError(kind sys.IoKind) UsageError {
	var v string
	if kind == sys.TimedOut {
		v = "timed out after 8s"
	} else {
		v = gateMapError(kind)
	}
	return UsageError{Message: v}
}

func installDoctorRead(h *Host, child *sys.Child, deadline int) (string, error) {
	data := []byte(nil)
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return "", installDoctorError(sys.TimedOut)
		}
		n, err := child.ReadStdoutWithin(&data, deadline-now)
		if err != nil {
			return "", err
		}
		if len(data) > installDoctorLimit {
			return "", UsageError{Message: "command stdout exceeded 4 MiB"}
		}
		if n == 0 {
			break
		}
	}
	now := h.Clock.Now()
	ok := now >= deadline
	if !ok {
		v, err := child.WaitWithin(deadline - now)
		if err != nil {
			return "", err
		}
		ok = v == nil
	}
	if ok {
		return "", installDoctorError(sys.TimedOut)
	}
	return rt.Lossy(data), nil
}

func installDoctorRun(h *Host, cmd sys.Command) (int32, string, error) {
	deadline := h.Clock.Now() + 8000000000
	// Only stdout is part of the inventory. Never merge warnings into JSON.
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return 0, "", installDoctorError(failure.Kind)
	}
	stdout, err := installDoctorRead(h, child, deadline)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			return 0, "", installDoctorError(failure.Kind)
		case UsageError:
			child.Abort()
			return 0, "", UsageError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return 0, "", installDoctorError(failure.Kind)
	}
	var code int32
	if status.Exited() {
		code = int32(status.Number)
	} else {
		code = 1
	}
	return code, stdout, nil
}

func installDoctorCommand(h *Host, program string, args []string) (int32, string, error) {
	var exe string
	if strings.Contains(program, "/") || strings.Contains(program, "\\") {
		exe = program
	} else {
		exe = rt.Or(doctorTool(h, program), program)
	}
	v, err := ompCommand(h, exe, args)
	if err != nil {
		return 0, "", err
	}
	v2, v3, err := installDoctorRun(h, v)
	if err != nil {
		return 0, "", err
	}
	return v2, v3, nil
}

type InstallProbe struct {
	Cmd   *sys.Command
	Error string
}

type InstallInventory struct {
	Value jsonx.Value
	Error string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *InstallInventory) SetDefaults() {
	v.Value = jsonx.Value{}
}

func installDoctorPrepare(h *Host, client ClientMeta) InstallProbe {
	found := doctorTool(h, client.Bin)
	if found == nil {
		return InstallProbe{Error: "not on PATH"}
	}
	cmd, err := ompCommand(h, *found, []string{"plugin", "list", "--json"})
	if err != nil {
		failure := err.(UsageError)
		return InstallProbe{Error: failure.Message}
	}
	return InstallProbe{Cmd: new(cmd)}
}

func installDoctorDepth(text string) bool {
	depth := 0
	quoted := false
	escaped := false
	for _, b := range []byte(text) {
		if quoted {
			if escaped {
				escaped = false
			} else if b == 92 {
				escaped = true
			} else if b == 34 {
				quoted = false
			}
		} else if b == 34 {
			quoted = true
		} else if b == 123 || b == 91 {
			depth++
			if depth > 256 {
				return false
			}
		} else if b == 125 || b == 93 {
			if depth == 0 {
				return false
			}
			depth--
		}
	}
	return depth == 0
}

func installDoctorParse(code int32, stdout string) InstallInventory {
	if code != 0 {
		return InstallInventory{Error: "plugin list exited with code " + strconv.Itoa(int(code)), Value: jsonx.Value{}}
	}
	if !installDoctorDepth(stdout) {
		return InstallInventory{Error: "invalid plugin inventory JSON", Value: jsonx.Value{}}
	}
	value, err := jsonx.Parse(rt.Trim(stdout))
	if err != nil {
		return InstallInventory{Error: "invalid plugin inventory JSON", Value: jsonx.Value{}}
	}
	return InstallInventory{Value: value}
}

func installDoctorProbe(h *Host, probe InstallProbe) InstallInventory {
	if probe.Cmd == nil {
		return InstallInventory{Error: probe.Error, Value: jsonx.Value{}}
	}
	code, stdout, err := installDoctorRun(h, *probe.Cmd)
	if err != nil {
		failure := err.(UsageError)
		return InstallInventory{Error: failure.Message, Value: jsonx.Value{}}
	}
	return installDoctorParse(code, stdout)
}

func installDoctorClient(h *Host, client ClientMeta, managed bool, inventory InstallInventory, root string, expected, home string) bool {
	var failure string
	if managed {
		failure = "FAIL"
	} else {
		failure = "-   "
	}
	errorValue := inventory.Error
	var plugins []jsonx.Value
	if errorValue == "" {
		v, err := installInstalledPlugins(client.ID, inventory.Value)
		if err != nil {
			switch failure2 := err.(type) {
			case UsageError:
				errorValue = failure2.Message
				v = []jsonx.Value{}
			}
		}
		plugins = v
	}
	if len(plugins) == 0 {
		if errorValue == "" {
			errorValue = "not installed"
		}
		if err := h.Stdio.Write([]byte("  " + failure + " " + client.Label + ": " + errorValue + "\n")); err != nil {
			return false
		}
		return !managed
	}
	ok := true
	source := InstallSource{Root: root, Version: expected, Home: home}
	for _, plugin := range plugins {
		version := hookString(plugin, "version")
		var diffs []string
		if managed {
			diffs = installRuntimeDiffs(h, client.ID, source, new(plugin))
		} else {
			diffs = []string{}
		}
		for _, diff := range diffs {
			h.Stdio.Eprintln("  FAIL " + client.Label + " runtime mismatch: " + diff)
		}
		good := rt.Equal(version, new(expected)) && len(diffs) == 0
		var tag string
		if good {
			tag = "ok  "
		} else {
			tag = failure
		}
		suffix := installDoctorSuffix(managed)
		label := rt.Or(version, "version unavailable")
		if err := h.Stdio.Write([]byte("  " + tag + " " + client.Label + ": " + label + suffix + "\n")); err != nil {
			return false
		}
		if !good && managed {
			ok = false
		}
	}
	return ok
}

func installDoctorSuffix(managed bool) string {
	var suffix string
	if managed {
		suffix = ""
	} else {
		suffix = " (not managed by setup)"
	}
	return suffix
}

func installDoctorClients(h *Host, state InstallState, root, expected string) bool {
	// Resolve PATH and Windows launchers before handing read-only probes to workers.
	var jobs []InstallProbe
	for _, client := range installClients {
		jobs = append(jobs, installDoctorPrepare(h, client))
	}
	results := rt.ParMap(h.Tasks, jobs, func(job InstallProbe) InstallInventory { return installDoctorProbe(h, job) })
	home := homeDir(h)
	ok := true
	for i := range len(installClients) {
		client2 := installClients[i]
		if !installDoctorClient(h, client2, slices.Contains(state.Clients, client2.ID), results[i], root, expected, home) {
			ok = false
		}
	}
	return ok
}

func installDoctorHash(h *Host, name, hash string, expected *string) bool {
	if err := h.Stdio.Write([]byte(name + " SHA-256: " + hash + "\n")); err != nil {
		return false
	}
	if rt.Equal(expected, new(hash)) {
		return true
	}
	h.Stdio.Eprintln("  FAIL " + name + " differs from setup fingerprint (or fingerprint is missing)")
	return false
}

func installDoctorBinary(h *Host, expected *string) bool {
	exe, err := studioExecutable(h)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("  FAIL executable fingerprint: " + failure.Message)
		return false
	}
	hash, err := installExecutableFingerprint(h, exe)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("  FAIL executable fingerprint: " + failure.Message)
		return false
	}
	ok := true
	if found := doctorTool(h, "dmb"); found != nil {
		running, _ := realPath(h, exe)
		ok2 := running == ""
		if !ok2 {
			v, _ := realPath(h, *found)
			ok2 = running != v
		}
		if ok2 {
			v2, _ := installExecutableFingerprint(h, *found)
			if v2 != hash {
				h.Stdio.Eprintln("  FAIL dmb on PATH differs from running executable")
				ok = false
			}
		}
	}
	return installDoctorHash(h, "executable", hash, expected) && ok
}

func installDoctor(h *Host) int32 {
	state := installReadState(h)
	root, err := installPkgRoot(h, state, true)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmodebot doctor: " + failure.Message)
		return 1
	}
	version := installPkgVersion(h, root)
	var auto string
	if state.AutoUpdate {
		auto = "on"
	} else {
		auto = "off"
	}
	var last string
	if state.LastUpdate != nil {
		last = ", last run " + *state.LastUpdate
	} else {
		last = ""
	}
	if err := h.Stdio.Write([]byte("deepmodebot " + version + " (Blood) at " + root + "\nauto-update: " + auto + last + "\n")); err != nil {
		return 1
	}
	ok := installDoctorBinary(h, state.ExecutableSha256)
	runtimeValue := rt.Try(installRuntimeFingerprint(h, root))
	if runtimeValue.Err == nil {
		if !installDoctorHash(h, "runtime", runtimeValue.Value, state.RuntimeSha256) {
			ok = false
		}
	} else {
		errValue := runtimeValue.Err.(UsageError)
		h.Stdio.Eprintln("  FAIL runtime fingerprint: " + errValue.Message)
		ok = false
	}
	if !installDoctorClients(h, state, root, version) {
		ok = false
	}
	if ok {
		return 0
	}
	return 1
}
