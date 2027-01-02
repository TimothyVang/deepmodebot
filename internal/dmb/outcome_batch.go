package dmb

import (
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type EvalExit struct {
	Code    int64
	Seconds int
}

type EvalRunning struct {
	Name       string
	Directory  string
	Child      *sys.Child
	Files      []*sys.File
	Start      int
	StdoutDone bool
	StderrDone bool
}

func evalCloseFile(h *Host, file *sys.File) {
	_ = h.Fs.Close(file)
}

func evalStop(h *Host, running EvalRunning) {
	running.Child.Abort()
	rt.Each(running.Files, func(file *sys.File) { evalCloseFile(h, file) })
}

func evalNewFile(h *Host, dir, name string) (*sys.File, error) {
	path, err := workflowInside(h, dir, name)
	if err != nil {
		return nil, err
	}
	v, err := h.Fs.OpenMode(path, sys.OpenCreateNew, 384)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return v, nil
}

func evalEnvironment(h *Host, workspace string, env rt.Map[string, string]) ([]string, error) {
	temp, err := workflowInside(h, workspace, ".scratch/tmp")
	if err != nil {
		return nil, err
	}
	if err := h.Fs.MakeDirAll(temp); err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: temp + ": " + gateMapError(failure.Kind)}
	}
	entries := []string{"TEMP=" + temp, "TMP=" + temp, "TMPDIR=" + temp}
	keys := slices.Clone(env.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		var check string
		if sys.Target() == sys.Windows {
			check = rt.AsciiUpper(key)
		} else {
			check = key
		}
		if ciIn([]string{"TMP", "TEMP", "TMPDIR"}, check) {
			continue
		}
		v, _ := env.Get(key)
		entries = append(entries, key+"="+v)
	}
	return entries, nil
}

func evalStart(h *Host, attempt EvalAttempt, env rt.Map[string, string], delivery bool) (_ EvalRunning, err error) {
	if len(attempt.Argv) == 0 {
		return EvalRunning{}, UsageError{Message: "starting " + attempt.Name + ": missing executable"}
	}
	cmd := sys.NewCommand(attempt.Argv[0])
	cmd.Args = slices.Clone(attempt.Argv[1:len(attempt.Argv)])
	cmd.Cwd = attempt.Workspace
	var files []*sys.File
	defer func() {
		if err != nil {
			rt.Each(files, func(file *sys.File) { evalCloseFile(h, file) })
		}
	}()
	if delivery {
		v, err := evalNewFile(h, attempt.Directory, "delivery.json")
		if err != nil {
			return EvalRunning{}, err
		}
		files = append(files, v)
		v2, err := evalEnvironment(h, attempt.Directory, env)
		if err != nil {
			return EvalRunning{}, err
		}
		cmd.Env = new(v2)
	} else {
		v, err := evalEnvironment(h, attempt.Workspace, env)
		if err != nil {
			return EvalRunning{}, err
		}
		cmd.Env = new(v)
		v2, err := evalNewFile(h, attempt.Directory, "events.jsonl")
		if err != nil {
			return EvalRunning{}, err
		}
		files = append(files, v2)
		v3, err := evalNewFile(h, attempt.Directory, "stderr.txt")
		if err != nil {
			return EvalRunning{}, err
		}
		files = append(files, v3)
	}
	var v4 sys.Stream
	if delivery {
		v4 = sys.Inherit
	} else {
		v4 = sys.Capture
	}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: v4, OwnGroup: true, ResetSigpipe: true}
	start := h.Clock.Now()
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return EvalRunning{}, UsageError{Message: "starting " + attempt.Name + ": " + gateMapError(failure.Kind)}
	}
	return EvalRunning{Name: attempt.Name, Directory: attempt.Directory, Child: child, Files: files, Start: start, StderrDone: delivery}, nil
}

// Keep the exclusive handles open throughout capture. Never reopen a validated
// path for truncation, and always poll both pipes to avoid starving stderr.
func evalReadPipes(h *Host, proc *EvalRunning, chunk *[]byte) (bool, error) {
	read := false
	if !proc.StdoutDone {
		*chunk = (*chunk)[:0]
		subject := rt.Try(proc.Child.ReadStdoutWithin(chunk, 0))
		if subject.Err == nil && subject.Value == 0 {
			proc.StdoutDone = true
		} else if subject.Err == nil {
			if err := h.Fs.WriteAll(proc.Files[0], *chunk); err != nil {
				return false, err
			}
			read = true
		} else {
			errorValue := subject.Err.(sys.IoError)
			if errorValue.Kind != sys.TimedOut {
				return false, errorValue
			}
		}
	}
	if !proc.StderrDone {
		*chunk = (*chunk)[:0]
		subject := rt.Try(proc.Child.ReadStderrWithin(chunk, 0))
		if subject.Err == nil && subject.Value == 0 {
			proc.StderrDone = true
		} else if subject.Err == nil {
			if err := h.Fs.WriteAll(proc.Files[1], *chunk); err != nil {
				return false, err
			}
			read = true
		} else {
			errorValue := subject.Err.(sys.IoError)
			if errorValue.Kind != sys.TimedOut {
				return false, errorValue
			}
		}
	}
	return read, nil
}

func evalCapture(h *Host, proc *EvalRunning) (bool, error) {
	chunk := []byte(nil)
	progress := false
	for range 64 {
		v, err := evalReadPipes(h, proc, &chunk)
		if err != nil {
			return false, err
		}
		if v {
			progress = true
		} else {
			break
		}
	}
	return progress, nil
}

func evalSeconds(ns int) int {
	whole := ns / 1000000000
	rest := ns % 1000000000
	if rest > 500000000 || rest == 500000000 && whole%2 == 1 {
		return whole + 1
	}
	return whole
}

func evalPoll(h *Host, proc *EvalRunning, timeout *int, busy *bool) (*EvalExit, error) {
	label := proc.Name
	read, err := evalCapture(h, proc)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "capturing " + label + ": " + gateMapError(failure.Kind)}
	}
	*busy = *busy || read
	status, err := proc.Child.TryWait()
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "waiting for " + label + ": " + gateMapError(failure.Kind)}
	}
	if status != nil {
		// Process exit can race the last pipe write. Drain the buffered tail.
		if _, err := evalCapture(h, proc); err != nil {
			failure := err.(sys.IoError)
			return nil, UsageError{Message: "capturing " + label + ": " + gateMapError(failure.Kind)}
		}
		var code int64
		if status.Exited() {
			code = int64(status.Number)
		} else if status.Signaled() {
			code = -int64(status.Number)
		} else if sys.Target() == sys.Windows {
			code = 1
		} else {
			code = -1
		}
		return new(EvalExit{Code: code, Seconds: evalSeconds(h.Clock.Now() - proc.Start)}), nil
	}
	if timeout != nil && (h.Clock.Now()-proc.Start)/1000000000 >= *timeout {
		return nil, UsageError{Message: label + " timed out; retained partial attempt evidence"}
	}
	return nil, nil
}

func outcomeBatch(h *Host, runtimeValue EvalRuntime, attemptsValue []EvalAttempt, timeout *int, output *string, results *rt.Map[string, EvalExit], saveJudges bool) error {
	var running []EvalRunning
	defer func() {
		rt.Each(running, func(running EvalRunning) { evalStop(h, running) })
	}()
	for _, attempt := range attemptsValue {
		v, err := evalStart(h, attempt, runtimeValue.Env, false)
		if err != nil {
			return err
		}
		running = append(running, v)
		*output += ("started " + attempt.Name + "\n")
	}
	for !(len(running) == 0) {
		i := 0
		busy := false
		for i < len(running) {
			v, err := evalPoll(h, &running[i], timeout, &busy)
			if err != nil {
				return err
			}
			if v == nil {
				i++
				continue
			}
			name := running[i].Name
			directory := running[i].Directory
			proc, ok := rt.RemoveAt(&running, i)
			if !ok {
				return UsageError{Message: "missing process " + name}
			}
			evalStop(h, proc)
			*output += ("finished " + name + " exit " + strconv.FormatInt(v.Code, 10) + " after " + strconv.Itoa(v.Seconds) + "s\n")
			results.Insert(name, *v)
			if saveJudges {
				if err := evalSaveJudge(h, directory, *v); err != nil {
					return err
				}
			}
		}
		if !busy && !(len(running) == 0) {
			h.Clock.Sleep(time.Duration(50) * time.Millisecond)
		}
	}
	return nil
}

func evalDeliveryProcess(h *Host, root string, directory, exe string, argv []string, env rt.Map[string, string]) (int64, error) {
	args := []string{exe}
	for _, arg := range argv {
		args = append(args, arg)
	}
	attempt := EvalAttempt{Name: "impact delivery", Directory: directory, Workspace: root, Argv: args}
	proc, err := evalStart(h, attempt, env, true)
	if err != nil {
		return 0, err
	}
	defer func() {
		evalStop(h, proc)
	}()
	for {
		busy := false
		v, err := evalPoll(h, &proc, new(1500), &busy)
		if err != nil {
			return 0, err
		}
		if v != nil {
			return v.Code, nil
		}
		if !busy {
			h.Clock.Sleep(time.Duration(50) * time.Millisecond)
		}
	}
}
