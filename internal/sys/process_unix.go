//go:build unix

package sys

import (
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"syscall"

	"golang.org/x/sys/unix"
)

func findProgram(cmd Command, env []string) (string, error) {
	// A path is looked up by the system, from the folder the program starts in.
	if strings.Contains(cmd.Program, "/") {
		return cmd.Program, nil
	}
	path := ""
	for _, entry := range env {
		if value, ok := strings.CutPrefix(entry, "PATH="); ok {
			path = value
			break
		}
	}
	if found := findPosix(SystemFs(), cmd.Program, path); found != nil {
		return *found, nil
	}
	return "", IoError{NotFound, cmd.Program}
}

func sysAttr(_ Command, options SpawnOptions) *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: options.Detached, Setpgid: options.OwnGroup && !options.Detached}
}

// tree is the process group of a program. The zero tree has none.
type tree struct {
	group int
	// left tells that the leader is gone while others of its group still ran.
	left *atomic.Bool
	gone *atomic.Bool
}

func launch(path string, args []string, attr *os.ProcAttr, options SpawnOptions) (*os.Process, tree, error) {
	p, err := os.StartProcess(path, args, attr)
	if err != nil || !options.OwnGroup && !options.Detached {
		return p, tree{}, err
	}
	return p, tree{group: p.Pid, left: new(atomic.Bool), gone: new(atomic.Bool)}, nil
}

// kill ends the whole group. It reports false when there is none.
func (t tree) kill() bool {
	if t.group == 0 || t.gone.Load() && !t.left.Load() {
		return false
	}
	return unix.Kill(-t.group, unix.SIGKILL) == nil
}

// reaped runs once the leader was waited for. Its number may then belong to someone else, unless the group lives on.
func (t tree) reaped() {
	if t.group != 0 {
		t.left.Store(unix.Kill(-t.group, 0) == nil)
		t.gone.Store(true)
	}
}

func (t tree) letGo() error { return nil }
func (t tree) release()     {}
func (t tree) close()       {}

func exitOf(state *os.ProcessState) Exit {
	status := state.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		return ExitSignal(byte(status.Signal()))
	}
	return ExitCode(byte(status.ExitStatus()))
}

func outputPipe() (ours, theirs *os.File, err error) { return os.Pipe() }

func inputPipe() (theirs, ours *os.File, err error) { return os.Pipe() }

func writeOnce(f *os.File, data []byte) (int, error) {
	conn, err := f.SyscallConn()
	if err != nil {
		return 0, err
	}
	n, failed := 0, error(nil)
	err = conn.Write(func(fd uintptr) bool {
		for {
			n, failed = unix.Write(int(fd), data)
			if !errors.Is(failed, unix.EINTR) {
				return true
			}
		}
	})
	return max(n, 0), errors.Join(err, failed)
}

func killPID(pid int, signal int32) error {
	err := unix.Kill(pid, syscall.Signal(signal))
	if code, ok := err.(syscall.Errno); ok {
		return Errno{int32(code)}
	}
	return err
}
