package sys

import (
	"os"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// maxCapture is how many bytes of one stream Run keeps. A program that writes more is killed.
const maxCapture = 128 << 20

// Process runs other programs.
type Process interface {
	// Run fails with Nonzero when the program does not end with code 0.
	Run(cmd Command) (Output, error)
	RunStatus(cmd Command) (Output, error)
	// RunBytes keeps at most limit bytes of each stream, and kills a program that writes more.
	RunBytes(cmd Command, limit int) (BytesOutput, error)
	Spawn(cmd Command, options SpawnOptions) (*Child, error)
	Kill(pid int, signal int32) error
	SelfPath() (string, error)
}

// SystemProcess runs real programs.
func SystemProcess() Process { return systemProcess{} }

type systemProcess struct{}

func (p systemProcess) Run(cmd Command) (Output, error) {
	out, err := p.RunStatus(cmd)
	if err != nil {
		return Output{}, err
	}
	if !out.Status.Exited() || out.Status.Number != 0 {
		return Output{}, Nonzero{out}
	}
	return out, nil
}

func (systemProcess) RunStatus(cmd Command) (Output, error) {
	out, err := capture(cmd, maxCapture)
	if err != nil {
		return Output{}, err
	}
	if out.Truncated {
		return Output{}, ErrnoError(errFileTooLarge, cmd.Program)
	}
	return Output{Status: out.Status, Stdout: rt.Lossy(out.Stdout), Stderr: rt.Lossy(out.Stderr), ElapsedMs: out.ElapsedMs}, nil
}

func (systemProcess) RunBytes(cmd Command, limit int) (BytesOutput, error) {
	if limit == 0 {
		limit = maxCapture
	}
	return capture(cmd, limit)
}

func (systemProcess) Spawn(cmd Command, options SpawnOptions) (*Child, error) {
	cmd.Stdout, cmd.Stderr = options.Stdout, options.Stderr
	return start(cmd, options, 0)
}

func (systemProcess) Kill(pid int, signal int32) error {
	if pid <= 0 || pid > 1<<31-1 || signal < 0 || signal > 255 {
		return Errno{errInvalid}
	}
	return killPID(pid, signal)
}

func (systemProcess) SelfPath() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", ioError(err, "")
	}
	return path, nil
}

// PID is the number of this process.
func PID() uint32 { return uint32(os.Getpid()) }

func capture(cmd Command, limit int) (BytesOutput, error) {
	began := time.Now()
	c, err := start(cmd, SpawnOptions{Stdin: StdinNull, OwnGroup: true}, limit)
	if err != nil {
		return BytesOutput{}, err
	}
	timer, stop := until(c.deadline)
	defer stop()
	truncated := false
	select {
	case <-c.done:
	case <-c.over:
		truncated = true
		c.killTree()
	case <-timer:
		c.Abort()
		return BytesOutput{}, IoError{TimedOut, cmd.Program}
	}
	<-c.done
	// A program may leave others running. They keep running, and nobody waits for what they write.
	c.tree.release()
	out := BytesOutput{Status: c.exit, Stdout: c.stdout.finish(), Stderr: c.stderr.finish()}
	out.Truncated = truncated || len(out.Stdout) > limit || len(out.Stderr) > limit
	out.Stdout = out.Stdout[:min(limit, len(out.Stdout))]
	out.Stderr = out.Stderr[:min(limit, len(out.Stderr))]
	out.ElapsedMs = int(time.Since(began).Milliseconds())
	return out, nil
}

// until is a channel that reports the deadline, or nil when there is none.
func until(deadline time.Time) (<-chan time.Time, func()) {
	if deadline.IsZero() {
		return nil, func() {}
	}
	timer := time.NewTimer(time.Until(deadline))
	return timer.C, func() { timer.Stop() }
}

// start runs cmd. Its streams are captured up to just over limit bytes, or without a limit when that is 0.
func start(cmd Command, options SpawnOptions, limit int) (*Child, error) {
	if err := checkCommand(cmd); err != nil {
		return nil, err
	}
	c := &Child{program: cmd.Program, done: make(chan struct{}), over: make(chan struct{}, 2)}
	var theirs []*os.File
	started := false
	defer func() {
		for _, f := range theirs {
			f.Close()
		}
		if !started {
			c.closePipes()
		}
	}()
	open := func(s Stream, inherited *os.File) (*os.File, *pump, error) {
		switch s.to {
		case toInherit:
			return inherited, nil, nil
		case toNull:
			f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
			if err != nil {
				return nil, nil, ioError(err, os.DevNull)
			}
			theirs = append(theirs, f)
			return f, nil, nil
		case toFile:
			flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
			if s.append {
				flags = os.O_WRONLY | os.O_CREATE | os.O_APPEND
			}
			f, err := os.OpenFile(s.path, flags, 0o666)
			if err != nil {
				return nil, nil, ioError(err, s.path)
			}
			theirs = append(theirs, f)
			return f, nil, nil
		}
		ours, child, err := outputPipe()
		if err != nil {
			return nil, nil, ioError(err, cmd.Program)
		}
		theirs = append(theirs, child)
		return child, &pump{file: ours, limit: limit, over: c.over, ready: make(chan struct{}, 1), stopped: make(chan struct{})}, nil
	}

	files := make([]*os.File, 3)
	var err error
	if files[1], c.stdout, err = open(cmd.Stdout, os.Stdout); err != nil {
		return nil, err
	}
	if cmd.Stderr.to == toStdout {
		files[2] = files[1]
	} else if files[2], c.stderr, err = open(cmd.Stderr, os.Stderr); err != nil {
		return nil, err
	}
	switch options.Stdin {
	case StdinInherit:
		files[0] = os.Stdin
	case StdinNull:
		if files[0], err = os.Open(os.DevNull); err != nil {
			return nil, ioError(err, os.DevNull)
		}
		theirs = append(theirs, files[0])
	case StdinPipe:
		if files[0], c.stdin, err = inputPipe(); err != nil {
			return nil, ioError(err, cmd.Program)
		}
		theirs = append(theirs, files[0])
	}

	env := os.Environ()
	if cmd.Env != nil {
		env = append([]string{}, *cmd.Env...)
	}
	path, err := findProgram(cmd, env)
	if err != nil {
		return nil, err
	}
	if cmd.Cwd != "" {
		if st, err := os.Stat(cmd.Cwd); err != nil || !st.IsDir() {
			return nil, IoError{NotDir, cmd.Program}
		}
	}
	attr := &os.ProcAttr{Dir: cmd.Cwd, Env: childEnv(env), Files: files, Sys: sysAttr(cmd, options)}
	c.process, c.tree, err = launch(path, append([]string{cmd.Program}, cmd.Args...), attr, options)
	if err != nil {
		return nil, ioError(err, cmd.Program)
	}
	started = true
	c.pid = c.process.Pid
	if cmd.TimeoutNs > 0 {
		c.deadline = time.Now().Add(time.Duration(cmd.TimeoutNs))
	}
	c.stdout.run()
	c.stderr.run()
	go func() {
		state, err := c.process.Wait()
		if err == nil {
			c.exit = exitOf(state)
		}
		c.tree.reaped()
		close(c.done)
	}()
	return c, nil
}

func checkCommand(cmd Command) error {
	if cmd.Program == "" {
		return IoError{NotFound, ""}
	}
	bad := hasNUL(cmd.Program) || hasNUL(cmd.Cwd) || cmd.Stdout.to == toStdout
	for _, arg := range cmd.Args {
		bad = bad || hasNUL(arg)
	}
	if cmd.RawWinArgs != nil {
		bad = bad || hasNUL(*cmd.RawWinArgs)
	}
	if cmd.Env != nil {
		for _, entry := range *cmd.Env {
			bad = bad || hasNUL(entry) || strings.Index(entry, "=") < 1
		}
	}
	if bad {
		return IoError{Invalid, cmd.Program}
	}
	return nil
}

// TestProcess answers every command with success and runs nothing.
func TestProcess() Process { return testProcess{} }

type testProcess struct{}

func (p testProcess) Run(cmd Command) (Output, error) { return p.RunStatus(cmd) }

func (testProcess) RunStatus(cmd Command) (Output, error) {
	if cmd.Program == "" {
		return Output{}, IoError{NotFound, ""}
	}
	return Output{Status: ExitCode(0)}, nil
}

func (testProcess) RunBytes(cmd Command, _ int) (BytesOutput, error) {
	return BytesOutput{}, IoError{Denied, cmd.Program}
}

func (testProcess) Spawn(cmd Command, _ SpawnOptions) (*Child, error) {
	return nil, IoError{Denied, cmd.Program}
}

func (testProcess) Kill(int, int32) error { return Errno{errNoProcess} }

func (testProcess) SelfPath() (string, error) { return "", IoError{NotFound, ""} }
