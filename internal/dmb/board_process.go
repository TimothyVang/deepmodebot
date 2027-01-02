package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const boardPipeCap int = 1048576

// Keep the last MiB of each pipe without repeatedly shifting previously read bytes.
type BoardTail struct {
	Data []byte
	Head int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoardTail) SetDefaults() {
	v.Data = []byte(nil)
}

func boardTailPush(tail *BoardTail, chunk []byte) {
	n := len(chunk)
	if n >= boardPipeCap {
		tail.Data = tail.Data[:0]
		tail.Data = append(tail.Data, chunk[n-boardPipeCap:n]...)
		tail.Head = 0
		return
	}
	fill := min(n, boardPipeCap-len(tail.Data))
	if fill > 0 {
		tail.Data = append(tail.Data, chunk[:fill]...)
	}
	if n == fill {
		return
	}
	first := min(n-fill, boardPipeCap-tail.Head)
	copy(tail.Data[tail.Head:], chunk[fill:fill+first])
	if n > fill+first {
		copy(tail.Data[0:], chunk[(fill+first):(fill+first)+(n-fill-first)])
	}
	tail.Head = (tail.Head + n - fill) % boardPipeCap
}

func boardTailText(tail BoardTail) string {
	data := tail.Data
	if tail.Head == 0 {
		return rt.Lossy(data)
	}
	ordered := []byte(nil)
	ordered = append(ordered, data[tail.Head:len(data)]...)
	ordered = append(ordered, data[:tail.Head]...)
	return rt.Lossy(ordered)
}

func boardShell(h *Host, root, command string) sys.Command {
	windows := sys.Target() == sys.Windows
	var v string
	if windows {
		v = nativeJoin(rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows"), "System32/cmd.exe")
	} else {
		v = "sh"
	}
	cmd := sys.NewCommand(v)
	if windows {
		cmd.RawWinArgs = new("/d /s /c \"" + command + "\"")
	} else {
		cmd.Args = []string{"-c", command}
	}
	cmd.Cwd = root
	env := []string{"PYTHONDONTWRITEBYTECODE=1"}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childKey(key) == childKey("PYTHONDONTWRITEBYTECODE") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	return cmd
}

func boardReadPipe(child *sys.Child, wait int, stderr bool, chunk *[]byte, tail *BoardTail) (bool, error) {
	*chunk = (*chunk)[:0]
	var read rt.Result[int, error]
	if stderr {
		read = rt.Try(child.ReadStderrWithin(chunk, wait))
	} else {
		read = rt.Try(child.ReadStdoutWithin(chunk, wait))
	}
	if read.Err == nil && read.Value == 0 {
		return true, nil
	}
	if read.Err == nil {
		boardTailPush(tail, *chunk)
	} else {
		e := read.Err.(sys.IoError)
		if e.Kind != sys.TimedOut {
			return false, e
		}
	}
	return false, nil
}

func boardPipes(h *Host, child *sys.Child, deadline int, bounded bool) (string, string, error) {
	out := BoardTail{Data: []byte(nil)}
	errValue := BoardTail{Data: []byte(nil)}
	chunk := []byte(nil)
	stdoutDone := false
	stderrDone := false
	var exited *int
	for {
		remaining, err := pipeBudget(h, child, deadline, &exited, bounded)
		if err != nil {
			return "", "", err
		}
		if remaining == 0 {
			break
		}
		var v int
		if exited != nil {
			v = 1000000
		} else {
			v = 25000000
		}
		wait := min(remaining, v)
		if stdoutDone && stderrDone {
			v2, err := child.WaitWithin(wait)
			if err != nil {
				return "", "", err
			}
			if v2 != nil {
				break
			}
			continue
		}
		// Either read can buffer bytes from its sibling. Poll both even on timeout.
		if !stdoutDone {
			v3, err := boardReadPipe(child, wait, false, &chunk, &out)
			if err != nil {
				return "", "", err
			}
			stdoutDone = v3
		}
		if !stderrDone {
			var v4 int
			if stdoutDone {
				v4 = wait
			} else {
				v4 = 0
			}
			v5, err := boardReadPipe(child, v4, true, &chunk, &errValue)
			if err != nil {
				return "", "", err
			}
			stderrDone = v5
		}
	}
	return boardTailText(out), boardTailText(errValue), nil
}

func boardDrain(h *Host, child *sys.Child, deadline int) (string, error) {
	stdout, stderr, err := boardPipes(h, child, deadline, false)
	if err != nil {
		return "", err
	}
	return rt.Trim(stdout + "\n" + stderr), nil
}

func boardProcessError(kind sys.IoKind, timeout int) (int32, string) {
	if kind == sys.TimedOut {
		return 124, "timed out after " + strconv.Itoa(timeout) + "s"
	}
	return 1, gateMapError(kind)
}

func boardProcess(h *Host, root, command string, timeout int) (int32, string) {
	return boardExecuteShell(h, boardShell(h, root, command), timeout)
}

func boardExecuteShell(h *Host, cmd sys.Command, timeout int) (int32, string) {
	failed := rt.Tuple2[int32, string]{A: 127, B: "failed to spawn proof command"}
	info, err := h.Fs.Stat(cmd.Cwd)
	if err != nil {
		return failed.A, failed.B
	}
	if info.Kind != sys.KindDir {
		return failed.A, failed.B
	}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return failed.A, failed.B
	}
	now := h.Clock.Now()
	seconds := max(timeout, 1)
	var deadline int
	if seconds > (math.MaxInt-now)/1000000000 {
		deadline = math.MaxInt
	} else {
		deadline = now + seconds*1000000000
	}
	text, err := boardDrain(h, child, deadline)
	if err != nil {
		failure := err.(sys.IoError)
		child.Abort()
		return boardProcessError(failure.Kind, timeout)
	}
	status, err := child.CloseExit()
	if err != nil {
		failure := err.(sys.IoError)
		return boardProcessError(failure.Kind, timeout)
	}
	var code int32
	if status.Exited() {
		code = int32(status.Number)
	} else {
		code = 1
	}
	return code, text
}
