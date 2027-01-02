package dmb

import (
	"slices"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvStartCapture(h *Host, exe string, args []string, dir string, env rt.Map[string, string]) (_ EvalRunning, err error) {
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	cmd.Cwd = dir
	var entries []string
	keys := slices.Clone(env.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		v, _ := env.Get(key)
		entries = append(entries, key+"="+v)
	}
	cmd.Env = new(entries)
	var files []*sys.File
	defer func() {
		if err != nil {
			rt.Each(files, func(file *sys.File) { evalCloseFile(h, file) })
		}
	}()
	v, err := evalNewFile(h, dir, "stdout.txt")
	if err != nil {
		return EvalRunning{}, err
	}
	files = append(files, v)
	v2, err := evalNewFile(h, dir, "stderr.txt")
	if err != nil {
		return EvalRunning{}, err
	}
	files = append(files, v2)
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	start := h.Clock.Now()
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return EvalRunning{}, UsageError{Message: "starting omp: " + gateMapError(failure.Kind)}
	}
	return EvalRunning{Name: "omp", Directory: dir, Child: child, Files: files, Start: start}, nil
}

func rvCapture(h *Host, exe string, args []string, dir string, env rt.Map[string, string], timeout int) (int64, error) {
	proc, err := rvStartCapture(h, exe, args, dir, env)
	if err != nil {
		return 0, err
	}
	defer func() {
		evalStop(h, proc)
	}()
	for {
		busy := false
		result, err := evalPoll(h, &proc, new(timeout), &busy)
		if err != nil {
			return 0, err
		}
		for i := range 2 {
			meta, err := h.Fs.StatFd(proc.Files[i])
			if err != nil {
				failure := err.(sys.IoError)
				return 0, UsageError{Message: "capturing omp: " + gateMapError(failure.Kind)}
			}
			if meta.Len > rvStreamLimit {
				return 0, UsageError{Message: "omp exceeded 8 MiB per output stream; retained raw output files"}
			}
		}
		if result != nil {
			return result.Code, nil
		}
		if !busy {
			h.Clock.Sleep(time.Duration(10) * time.Millisecond)
		}
	}
}

func rvStreamText(h *Host, path string) (string, error) {
	if result := rt.Try(h.Fs.Lstat(path)); result.Err == nil && result.Value.Len > rvStreamLimit {
		return "", UsageError{Message: "omp output exceeded 8 MiB"}
	}
	bytesValue, err := h.Fs.ReadRegularBoundedNofollow(path, rvStreamLimit)
	if err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return rt.Replace(rt.Replace(rt.Lossy(bytesValue), "\r\n", "\n"), "\r", "\n"), nil
}
