package dmb

import (
	"slices"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WfPhaseRequest struct {
	ID      string
	Phase   int
	Model   string
	Timeout int
	Argv    []string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WfPhaseRequest) SetDefaults() {
	v.Phase = 1
	v.Timeout = 1200
}

func wfStartPhase(h *Host, project, phase string, spec WfPhaseRequest) (_ EvalRunning, err error) {
	if len(spec.Argv) == 0 {
		return EvalRunning{}, UsageError{Message: "expected -- COMMAND ..."}
	}
	tmp, err := workflowInside(h, project, ".scratch/tmp")
	if err != nil {
		return EvalRunning{}, err
	}
	if err := f2pMkdir(h, tmp); err != nil {
		return EvalRunning{}, err
	}
	cmd := sys.NewCommand(spec.Argv[0])
	cmd.Args = slices.Clone(spec.Argv[1:len(spec.Argv)])
	cmd.Env = new(freezeEnvironment(h, tmp))
	cmd.Cwd = project
	var files []*sys.File
	defer func() {
		if err != nil {
			rt.Each(files, func(file *sys.File) { evalCloseFile(h, file) })
		}
	}()
	v, err := evalNewFile(h, phase, "stdout.txt")
	if err != nil {
		return EvalRunning{}, err
	}
	files = append(files, v)
	v2, err := evalNewFile(h, phase, "stderr.txt")
	if err != nil {
		return EvalRunning{}, err
	}
	files = append(files, v2)
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return EvalRunning{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	return EvalRunning{Name: "capture", Directory: phase, Child: child, Files: files, Start: h.Clock.Now()}, nil
}

func wfRunPhase(h *Host, project, phase string, request []byte, spec WfPhaseRequest) (*int32, error) {
	path, err := workflowInside(h, phase, "stdin.txt")
	if err != nil {
		return nil, err
	}
	if err := workflowWriteNew(h, path, request); err != nil {
		return nil, err
	}
	defer func() {
		_ = h.Fs.Remove(path)
	}()
	proc, err := wfStartPhase(h, project, phase, spec)
	if err != nil {
		return nil, err
	}
	defer func() {
		evalStop(h, proc)
	}()
	return wfPumpPhase(h, request, spec, &proc)
}

func wfPumpPhase(h *Host, request []byte, spec WfPhaseRequest, proc *EvalRunning) (*int32, error) {
	sent := 0
	closed := false
	for {
		busy := false
		if sent < len(request) {
			n, err := wfWritePhaseRequest(proc, request[sent:])
			if err != nil {
				return nil, err
			}
			sent += n
			busy = n != 0
		}
		if !closed && sent == len(request) {
			proc.Child.CloseStdin()
			closed = true
		}
		v, err := evalPoll(h, proc, nil, &busy)
		if err != nil {
			return nil, err
		}
		if v != nil {
			return new(int32(v.Code)), nil
		}
		if (h.Clock.Now()-proc.Start)/1000000000 >= spec.Timeout {
			return nil, nil
		}
		if !busy {
			h.Clock.Sleep(time.Duration(10) * time.Millisecond)
		}
	}
}

func wfWritePhaseRequest(proc *EvalRunning, pending []byte) (int, error) {
	n, err := proc.Child.WriteSome(pending)
	if failure, ok := err.(sys.IoError); ok {
		switch failure.Kind {
		case sys.WouldBlock:
			return 0, nil
		case sys.BrokenPipe:
			return len(pending), nil
		default:
			return 0, UsageError{Message: gateMapError(failure.Kind)}
		}
	}
	return n, nil
}

func wfCaptureArgs(args []string) (WfPhaseRequest, error) {
	index := 0
	var seen rt.Set[string]
	spec := WfPhaseRequest{Argv: []string{}, Phase: 1, Timeout: 1200}
	for index+1 < len(args) && args[index] != "--" {
		flag := args[index]
		value := args[index+1]
		if !seen.Insert(flag) {
			return WfPhaseRequest{}, UsageError{Message: "unexpected capture option " + flag}
		}
		switch flag {
		case "--id":
			spec.ID = value
		case "--model":
			spec.Model = value
		case "--phase":
			v, err := rt.ParseCount(value)
			if err != nil {
				return WfPhaseRequest{}, UsageError{Message: "invalid phase"}
			}
			spec.Phase = v
		case "--timeout":
			v2, _ := rt.ParseCount(value)
			spec.Timeout = v2
			if spec.Timeout < 1 || spec.Timeout > 86400 {
				return WfPhaseRequest{}, UsageError{Message: "timeout must be 1..=86400 seconds"}
			}
		default:
			return WfPhaseRequest{}, UsageError{Message: "unexpected capture option " + flag}
		}
		index += 2
	}
	if index+1 >= len(args) || args[index] != "--" {
		return WfPhaseRequest{}, UsageError{Message: "expected -- COMMAND ..."}
	}
	if !seen.Has("--id") {
		return WfPhaseRequest{}, UsageError{Message: "missing --id"}
	}
	if !seen.Has("--model") {
		return WfPhaseRequest{}, UsageError{Message: "missing --model"}
	}
	spec.Argv = slices.Clone(args[(index + 1):len(args)])
	return spec, nil
}
