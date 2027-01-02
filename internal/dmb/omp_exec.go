package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type OmpCliStatus struct {
	Available  bool    `json:"available"`
	Executable *string `json:"executable"`
	Version    *string `json:"version"`
}

func parseTimeoutSeconds(raw *jsonx.Value) (float64, error) {
	if raw == nil {
		return 540.0, nil
	}
	if raw.IsNull() {
		return 540.0, nil
	}
	seconds := rt.Or(raw.AsFloat(), 0.0)
	if seconds <= 0.0 || !rt.IsFinite(seconds) {
		return 0, UsageError{Message: "`timeoutSeconds` must be a positive finite number."}
	}
	if seconds < 0.05 {
		return 0.05, nil
	}
	if seconds > 3300.0 {
		return 3300.0, nil
	}
	return seconds, nil
}

func ompExe(h *Host) *string {
	bin := rt.Trim(rt.Or(h.Env.Var("OMP_BIN"), ""))
	if !(bin == "") {
		v2, err := func() (bool, error) {
			v, err := h.Fs.Stat(bin)
			if err != nil {
				return false, err
			}
			return v.Kind == sys.KindFile, nil
		}()
		if err != nil {
			switch err.(type) {
			case sys.IoError:
				v2 = false
			}
		}
		if v2 {
			v3, err := realPath(h, bin)
			if err != nil {
				v3 = bin
			}
			return new(v3)
		}
	}
	return ompExeSearch(h)
}

func ompExeSearch(h *Host) *string {
	windows := sys.Target() == sys.Windows
	var names []string
	if windows {
		names = []string{"omp.exe", "omp.cmd", "omp.bat", "omp"}
	} else {
		names = []string{"omp"}
	}
	path := rt.Or(h.Env.Var("PATH"), "")
	var v4 string
	if windows {
		v4 = ";"
	} else {
		v4 = ":"
	}
	for _, entry := range rt.Split(path, v4) {
		if entry == "" {
			continue
		}
		var dir string
		if windows {
			dir = rt.Replace(entry, "\"", "")
		} else {
			dir = entry
		}
		for _, name := range names {
			file := nativeJoin(dir, name)
			info, err := h.Fs.Stat(file)
			if err != nil {
				continue
			}
			if info.Kind == sys.KindFile {
				return new(file)
			}
		}
	}
	return nil
}

func ompNeedsQuotes(arg string, force bool) bool {
	if force || arg == "" {
		return true
	}
	for c := range rt.Chars(arg) {
		if c <= 32 || c == 34 || c == 38 || c == 124 || c == 60 || c == 62 || c == 94 || c == 40 || c == 41 || c == 37 || c == 33 || c == 59 || c == 44 || c == 61 {
			return true
		}
	}
	return false
}

func ompWindowsArg(out *string, quoted *bool, arg string, force bool) {
	quote := ompNeedsQuotes(arg, force)
	if !quote {
		*out += arg
		return
	}
	*out += "\""
	*quoted = !*quoted
	slashes := 0
	for c := range rt.Chars(arg) {
		if c == 92 {
			slashes++
			continue
		}
		var count int
		if c == 34 {
			count = slashes*2 + 1
		} else {
			count = slashes
		}
		for range count {
			*out += "\\"
		}
		slashes = 0
		if c == 34 {
			*quoted = !*quoted
		}
		if c == 37 {
			var v string
			if *quoted {
				v = "\"^%\""
			} else {
				v = "^^^%"
			}
			*out += v
			continue
		}
		if !*quoted && (c == 38 || c == 124 || c == 60 || c == 62 || c == 94 || c == 40 || c == 41 || c == 33) {
			*out += "^^^"
		}
		*out += string(rune(c))
	}
	for range slashes * 2 {
		*out += "\\"
	}
	*out += "\""
	*quoted = !*quoted
}

func ompCommand(h *Host, exe string, args []string) (sys.Command, error) {
	for _, arg := range args {
		if strings.Contains(arg, "\r") || strings.Contains(arg, "\n") || strings.Contains(arg, "\x00") {
			return sys.Command{}, UsageError{Message: "Refusing to invoke omp with control characters in CLI arguments."}
		}
	}
	lower := rt.AsciiLower(exe)
	if sys.Target() == sys.Windows && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")) {
		if strings.Contains(exe, "\r") || strings.Contains(exe, "\n") || strings.Contains(exe, "\x00") {
			return sys.Command{}, UsageError{Message: "refusing .cmd/.bat execution with control character in executable path"}
		}
		found := h.Env.Var("ComSpec")
		if found == nil {
			found = new(nativeJoin(rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows"), "System32/cmd.exe"))
		}
		shell := *found
		cmd := sys.NewCommand(shell)
		raw := "/d /s /c \""
		quoted := false
		ompWindowsArg(&raw, &quoted, exe, true)
		for _, arg2 := range args {
			raw += " "
			ompWindowsArg(&raw, &quoted, arg2, false)
		}
		raw += "\""
		cmd.RawWinArgs = new(raw)
		return cmd, nil
	}
	cmd2 := sys.NewCommand(exe)
	cmd2.Args = slices.Clone(args)
	return cmd2, nil
}

func inspectOmpCLI(h *Host) OmpCliStatus {
	found := ompExe(h)
	if found == nil {
		return OmpCliStatus{}
	}
	status := OmpCliStatus{Executable: new(*found)}
	cmd, err := ompCommand(h, *found, []string{"--version"})
	if err != nil {
		return status
	}
	cmd.TimeoutNs = 20000000000
	out, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			out = failure.Output
		case sys.IoError:
			return status
		}
	}
	if out.Status.Exited() {
		status.Available = out.Status.Number == 0
	} else {
		status.Available = false
	}
	var end int
	if len(out.Stdout) > 65536 {
		end = 65536
	} else {
		end = len(out.Stdout)
	}
	text := rt.Lossy([]byte(out.Stdout)[:end])
	for _, line := range rt.Split(text, "\n") {
		if !(rt.Trim(line) == "") {
			status.Version = new(rt.Trim(line))
		}
	}
	return status
}

// A pre-existing ignore file or link belongs to the workspace.
func ompIgnore(h *Host, path string) {
	exists, err := func() (bool, error) {
		if _, err := h.Fs.Lstat(path); err != nil {
			return false, err
		}
		return true, nil
	}()
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			exists = false
		} else if _, ok := err.(sys.IoError); ok {
			exists = true
		}
	}
	if !exists {
		_ = h.Fs.WriteText(path, "*\n")
	}
}

func ompEnv(h *Host, cwd string, subscription bool) []string {
	env := []string{"PYTHONDONTWRITEBYTECODE=1"}
	scratch := nativeJoin(cwd, ".scratch")
	tmp := nativeJoin(scratch, "tmp")
	v, _ := inside(h, tmp, cwd)
	ok := v
	ok = ompTempWritable(h, tmp, ok)
	ready := ok
	if ready {
		ignore := nativeJoin(scratch, ".gitignore")
		v3, err := h.Fs.Exists(ignore)
		if err != nil {
			v3 = true
		}
		if !v3 {
			v4, _ := inside(h, ignore, cwd)
			if v4 {
				ompIgnore(h, ignore)
			}
		}
		for _, key := range []string{"TMP", "TEMP", "TMPDIR"} {
			env = append(env, key+"="+tmp)
		}
	}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if subscription && childScrub(key, true) && !childScrub(key, false) {
			continue
		}
		var upper string
		if sys.Target() == sys.Windows {
			upper = rt.AsciiUpper(key)
		} else {
			upper = key
		}
		if upper == "PYTHONDONTWRITEBYTECODE" || ready && (upper == "TEMP" || upper == "TMP" || upper == "TMPDIR") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	return env
}

func ompTempWritable(h *Host, tmp string, ok bool) bool {
	if ok {
		v2, err := func() (bool, error) {
			if err := h.Fs.MakeDirAll(tmp); err != nil {
				return false, err
			}
			return true, nil
		}()
		if err != nil {
			switch err.(type) {
			case sys.IoError:
				v2 = false
			}
		}
		ok = v2
	}
	return ok
}

func ompReadOutput(child *sys.Child, chunk *[]byte, wait int, state *OmpStream, pending *[]byte) (bool, error) {
	*chunk = (*chunk)[:0]
	read := rt.Try(child.ReadStdoutWithin(chunk, wait))
	if read.Err == nil && read.Value == 0 {
		return true, nil
	}
	if read.Err == nil {
		ompChunk(state, pending, *chunk)
	} else {
		errValue := read.Err.(sys.IoError)
		if errValue.Kind != sys.TimedOut {
			return false, errValue
		}
	}
	return false, nil
}

func ompWritePrompt(h *Host, child *sys.Child, input []byte, offset *int, closed *bool) error {
	if *offset < len(input) {
		n, err := child.WriteSome(input[*offset:len(input)])
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
				n = 0
			} else if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.BrokenPipe {
				n = len(input) - *offset
			} else {
				return err
			}
		}
		*offset += n
	}
	if !*closed && *offset == len(input) {
		child.CloseStdin()
		*closed = true
	}
	return nil
}

func ompPump(h *Host, child *sys.Child, prompt string, deadline int, state *OmpStream, pending *[]byte) error {
	input := []byte(prompt)
	offset := 0
	closed := false
	stdoutDone := false
	stderrDone := false
	chunk := []byte(nil)
	for {
		now := h.Clock.Now()
		if now >= deadline {
			return sys.IoError{Kind: sys.TimedOut, Path: "omp"}
		}
		var v int
		if closed {
			v = 100000000
		} else {
			v = 1000000
		}
		wait := min(deadline-now, v)
		if err := ompWritePrompt(h, child, input, &offset, &closed); err != nil {
			return err
		}
		if stdoutDone && stderrDone {
			v2, err := child.WaitWithin(wait)
			if err != nil {
				return err
			}
			if v2 != nil {
				return nil
			}
			continue
		}
		if !stdoutDone {
			v3, err := ompReadOutput(child, &chunk, wait, state, pending)
			if err != nil {
				return err
			}
			stdoutDone = v3
		}
		if stderrDone {
			continue
		}
		chunk = chunk[:0]
		v4 := ompPumpWait(stdoutDone, wait)
		n, err := child.ReadStderrWithin(&chunk, v4)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.TimedOut {
				continue
			}
			return err
		}
		if n == 0 {
			stderrDone = true
		} else {
			ompStderr(state, chunk, false)
		}

	}
}

func ompPumpWait(stdoutDone bool, wait int) int {
	var v4 int
	if stdoutDone {
		v4 = wait
	} else {
		v4 = 0
	}
	return v4
}

func executeOmp(h *Host, args []string, cwd string, useSubscription bool, promptStdin string, timeoutSeconds float64) OmpExecResult {
	ok := cwd == ""
	if !ok {
		v, _ := h.Fs.Exists(cwd)
		ok = !v
	}
	if ok {
		return OmpExecResult{ExitCode: 2, Stderr: "Working directory does not exist: " + cwd}
	}
	found := ompExe(h)
	if found == nil {
		return OmpExecResult{ExitCode: 127, Stderr: "omp executable not found on PATH."}
	}
	cmd, err := ompCommand(h, *found, args)
	if err != nil {
		failure := err.(UsageError)
		return OmpExecResult{ExitCode: 2, Stderr: failure.Message, ErrorMessage: new(failure.Message)}
	}
	cmd.Cwd = cwd
	cmd.Env = new(ompEnv(h, cwd, useSubscription))
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return OmpExecResult{Stderr: "Failed to spawn omp: " + *found, ExitCode: 1}
	}
	deadline := h.Clock.Now() + max(int(math.Round(timeoutSeconds*1000.0)), 50)*1000000
	state := OmpStream{Result: OmpExecResult{ExitCode: 1}, Remaining: 262144}
	pending := []byte(nil)
	pump := rt.TryUnit(ompPump(h, child, promptStdin, deadline, &state, &pending))
	if pump.Err != nil {
		errValue := pump.Err.(sys.IoError)

		child.Abort()
		state.Result.TimedOut = errValue.Kind == sys.TimedOut
		if !state.Result.TimedOut {
			state.Result.Stderr += "omp I/O failed"
		}
	} else {
		exit := rt.Try(child.CloseExit())
		if exit.Err == nil && exit.Value.Exited() {
			state.Result.ExitCode = int32(exit.Value.Number)
		} else {
			state.Result.ExitCode = 1
		}
	}
	ompFinish(&state, pending, timeoutSeconds)
	return state.Result
}
