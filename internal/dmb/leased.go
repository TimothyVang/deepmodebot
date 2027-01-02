package dmb

import (
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LeasedChild struct {
	Child  *sys.Child
	Cancel int32
}

func leasedSpawn(h *Host, lock *sys.File, cmd sys.Command, options sys.SpawnOptions) (LeasedChild, error) {
	if sys.Target() == sys.Windows {
		v, err := h.Process.Spawn(cmd, options)
		if err != nil {
			return LeasedChild{}, err
		}
		return LeasedChild{Child: v, Cancel: -1}, nil
	}
	exe, err := studioExecutable(h)
	if err != nil {
		return LeasedChild{}, sys.IoError{Kind: sys.NotFound, Path: "dmb"}
	}
	fd := lock.Number()
	v, err := leasedUnix(h, fd, exe, cmd, options)
	if err != nil {
		return LeasedChild{}, err
	}
	return v, nil
}

// Spawns are serialized by the worker loop. Only the supervisor inherits the duplicate and the read end.
func leasedUnix(h *Host, fd int32, exe string, cmd sys.Command, options sys.SpawnOptions) (LeasedChild, error) {
	ends := rt.Filled[int32](2, 0)
	if LeaseHostPipe(&ends) != 0 {
		return LeasedChild{}, sys.IoError{Kind: sys.Denied, Path: "lease pipe"}
	}
	defer func() {
		LeaseHostClose(ends[0])
	}()
	lease := LeaseHostFlags(fd, 0, 3)
	defer func() {
		if lease >= 0 {
			LeaseHostClose(lease)
		}
	}()
	if lease < 0 || LeaseHostFlags(ends[1], 2, 1) < 0 {
		LeaseHostClose(ends[1])
		return LeasedChild{}, sys.IoError{Kind: sys.Denied, Path: "lease descriptors"}
	}
	guard := sys.NewCommand(exe)
	guard.Cwd = cmd.Cwd
	guard.Env = rt.Clone(cmd.Env)
	guard.Args = []string{"__leased", strconv.Itoa(int(lease)), strconv.Itoa(int(ends[0])), cmd.Program}
	for _, arg := range cmd.Args {
		guard.Args = append(guard.Args, arg)
	}
	subject := rt.Try(h.Process.Spawn(guard, options))
	if subject.Err == nil {
		return LeasedChild{Child: subject.Value, Cancel: ends[1]}, nil
	}
	errValue := subject.Err.(sys.IoError)
	LeaseHostClose(ends[1])
	return LeasedChild{}, errValue
}

func leasedClose(cancel int32) {
	if cancel >= 0 && sys.Target() != sys.Windows {
		LeaseHostClose(cancel)
	}
}

func leasedWait(h *Host, held LeasedChild) (sys.Exit, error) {
	defer func() {
		leasedClose(held.Cancel)
	}()
	v, err := held.Child.Wait()
	if err != nil {
		return sys.Exit{}, err
	}
	return v, nil
}

func leasedAbort(h *Host, held LeasedChild) {
	if held.Cancel < 0 || sys.Target() == sys.Windows {
		held.Child.Abort()
		return
	}
	leasedClose(held.Cancel)
	rt.Try(held.Child.Wait())
}

func leasedDrain(h *Host, group int32) {
	if sys.Target() == sys.MacOS {
		for LeaseHostSignal(-group, 9) == 0 {
			h.Clock.Sleep(time.Duration(5) * time.Millisecond)
		}
		return
	}
	status := rt.Filled[int32](1, 0)
	for {
		pid := LeaseHostWait(-1, &status, 1)
		if pid < 0 {
			return
		}
		if pid != 0 {
			continue
		}
		children, _ := h.Fs.ReadText("/proc/thread-self/children")
		for _, word := range rt.Fields(children) {
			orphan, err := rt.ParseInt(word, int32(math.MaxInt32))
			if err != nil {
				continue
			}
			if orphan > 0 {
				LeaseHostSignal(orphan, 9)
			}
		}
		h.Clock.Sleep(time.Duration(5) * time.Millisecond)
	}
}

func leasedSupervise(h *Host, args []string) byte {
	if len(args) < 4 {
		return 2
	}
	lock, err := rt.ParseInt(args[1], int32(math.MaxInt32))
	if err != nil {
		return 2
	}
	cancel, err := rt.ParseInt(args[2], int32(math.MaxInt32))
	if err != nil {
		return 2
	}
	if lock < 3 || cancel < 3 || LeaseHostFlags(lock, 2, 1) < 0 || LeaseHostFlags(cancel, 2, 1) < 0 {
		return 2
	}
	if sys.Target() != sys.MacOS && LeaseHostSubreaper(36, 1) != 0 {
		return 1
	}
	cmd := sys.NewCommand(args[3])
	cmd.Args = slices.Clone(args[4:len(args)])
	opts := sys.SpawnOptions{Stdin: sys.StdinInherit, Stdout: sys.Inherit, Stderr: sys.Inherit, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("cannot start " + cmd.Program + ": " + gateMapError(failure.Kind))
		return 1
	}
	LeaseHostClose(0)
	group := int32(child.PID())
	event := []int32{cancel, 1}
	var result byte = 1
	for {
		status, err := child.TryWait()
		if err != nil {
			break
		}
		if status != nil {
			if status.Exited() {
				result = status.Number
			}
			break
		}
		if LeaseHostPoll(&event, 1, 20) != 0 {
			break
		}
	}
	child.Abort()
	leasedDrain(h, group)
	return result
}
