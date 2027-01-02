package sys

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	resumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")
	pipeCount     atomic.Int64
)

func findProgram(cmd Command, env []string) (string, error) {
	path, ext := "", ""
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		switch {
		case strings.EqualFold(name, "PATH"):
			path = value
		case strings.EqualFold(name, "PATHEXT"):
			ext = value
		}
	}
	return findWindows(SystemFs(), cmd.Program, cmd.Cwd, path, ext, BinaryOnly)
}

func sysAttr(cmd Command, options SpawnOptions) *syscall.SysProcAttr {
	attr := &syscall.SysProcAttr{}
	if options.Detached {
		attr.CreationFlags = windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	} else {
		if options.OwnGroup {
			// It must not start anything before it is in its job.
			attr.CreationFlags = windows.CREATE_SUSPENDED
		}
		if options.Stdin != StdinInherit && cmd.Stdout.to != toInherit && cmd.Stderr.to != toInherit {
			attr.CreationFlags |= windows.CREATE_NO_WINDOW
		}
	}
	if cmd.RawWinArgs != nil {
		attr.CmdLine = syscall.EscapeArg(cmd.Program) + " " + *cmd.RawWinArgs
	}
	return attr
}

// tree is a job that holds a program and everything it starts. The zero tree has none.
type tree struct{ job *windows.Handle }

func launch(path string, args []string, attr *os.ProcAttr, options SpawnOptions) (*os.Process, tree, error) {
	if options.Detached || !options.OwnGroup {
		p, err := os.StartProcess(path, args, attr)
		return p, tree{}, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, tree{}, err
	}
	t := tree{&job}
	if err := t.killOnClose(true); err != nil {
		t.close()
		return nil, tree{}, err
	}
	p, err := os.StartProcess(path, args, attr)
	if err != nil {
		t.close()
		return nil, tree{}, err
	}
	var joined error
	err = p.WithHandle(func(h uintptr) {
		if joined = windows.AssignProcessToJobObject(job, windows.Handle(h)); joined != nil {
			return
		}
		if status, _, _ := resumeProcess.Call(h); status != 0 {
			joined = windows.NTStatus(status)
		}
	})
	if err = errors.Join(err, joined); err != nil {
		p.Kill()
		p.Wait()
		t.close()
		return nil, tree{}, err
	}
	return p, t, nil
}

func (t tree) killOnClose(on bool) error {
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	if on {
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	}
	_, err := windows.SetInformationJobObject(*t.job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}

// kill ends everything in the job. It reports false when there is no job.
func (t tree) kill() bool {
	return t.job != nil && *t.job != 0 && windows.TerminateJobObject(*t.job, killedCode) == nil
}

func (t tree) reaped() {}

// letGo frees the programs in the job, so that they outlive it.
func (t tree) letGo() error {
	if t.job == nil || *t.job == 0 {
		return nil
	}
	if err := t.killOnClose(false); err != nil {
		return err
	}
	t.close()
	return nil
}

func (t tree) release() {
	if t.letGo() != nil {
		t.close()
	}
}

// close ends whatever is still in the job.
func (t tree) close() {
	if t.job != nil && *t.job != 0 {
		windows.CloseHandle(*t.job)
		*t.job = 0
	}
}

func exitOf(state *os.ProcessState) Exit {
	return windowsExit(state.Sys().(syscall.WaitStatus).ExitCode)
}

// pipe makes a pipe whose own end can time out, which the pipes of os.Pipe cannot on Windows.
func pipe(mode, access uint32, suffix string) (ours, theirs *os.File, err error) {
	name := fmt.Sprintf(`\\.\pipe\dmb-%d-%d-%s`, os.Getpid(), pipeCount.Add(1), suffix)
	wide, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, nil, err
	}
	const size = 64 << 10
	a, err := windows.CreateNamedPipe(wide, mode|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, size, size, 0, nil)
	if err != nil {
		return nil, nil, err
	}
	b, err := windows.CreateFile(wide, access, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		windows.CloseHandle(a)
		return nil, nil, err
	}
	return os.NewFile(uintptr(a), name), os.NewFile(uintptr(b), name), nil
}

func outputPipe() (ours, theirs *os.File, err error) {
	return pipe(windows.PIPE_ACCESS_INBOUND, windows.GENERIC_WRITE|windows.FILE_READ_ATTRIBUTES, "out")
}

func inputPipe() (theirs, ours *os.File, err error) {
	ours, theirs, err = pipe(windows.PIPE_ACCESS_OUTBOUND, windows.GENERIC_READ|windows.FILE_WRITE_ATTRIBUTES, "in")
	return theirs, ours, err
}

func writeOnce(f *os.File, data []byte) (int, error) { return f.Write(data[:min(len(data), 4096)]) }

// killPID ends pid with an exit code that stands for signal. Signal 0 only asks whether pid runs.
func killPID(pid int, signal int32) error {
	access := uint32(windows.SYNCHRONIZE)
	if signal != 0 {
		access |= windows.PROCESS_TERMINATE
	}
	h, err := windows.OpenProcess(access, false, uint32(pid))
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
		return Errno{errNoProcess}
	}
	if err != nil {
		return Errno{errNotPermitted}
	}
	defer windows.CloseHandle(h)
	if state, _ := windows.WaitForSingleObject(h, 0); state == windows.WAIT_OBJECT_0 {
		return Errno{errNoProcess}
	}
	if signal == 0 {
		return nil
	}
	code := signalCode + uint32(signal)
	if signal == 9 {
		code = killedCode
	}
	if windows.TerminateProcess(h, code) != nil {
		return Errno{errNotPermitted}
	}
	return nil
}
