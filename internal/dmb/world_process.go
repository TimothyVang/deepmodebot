package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// A process whose creation time was read; on Windows the open handle keeps its pid from being reused.
type WorldProcess struct {
	PID    uint32
	Handle int
}

// The shell of a copy this command started.
type WorldChild struct {
	PID    uint32
	Handle int
}

func worldHex8(value uint32) string {
	digits := "0123456789abcdef"
	var out strings.Builder
	var divisor uint32 = 268435456
	for divisor > 0 {
		digit := int(value / divisor % 16)
		out.WriteString(digits[digit : digit+1])
		divisor /= 16
	}
	return out.String()
}

// The start time from `/proc/PID/stat`, or None when the process ended or does not lead its group.
func worldLinuxStart(stat string, pid uint32) *string {
	end, ok := rt.FindLast(stat, ")")
	if !ok {
		return nil
	}
	fields := rt.Fields(stat[end+1 : len(stat)])
	if len(fields) < 20 || fields[0] == "Z" || fields[0] == "X" || fields[2] != strconv.Itoa(int(pid)) {
		return nil
	}
	return new(fields[19])
}

func worldClose(process WorldProcess) {
	if sys.Target() == sys.Windows && process.Handle != 0 {
		WorldHostClose(process.Handle)
	}
}

// The live process behind a pid with its creation time, or None when it is gone.
func worldIdentify(h *Host, pid uint32) (*rt.Tuple2[WorldProcess, string], error) {
	if sys.Target() == sys.Windows {
		return worldIdentifyWindows(h, pid)
	}
	if sys.Target() == sys.MacOS {
		info := rt.Filled[uint32](34, 0)
		if WorldHostBsdInfo(int32(pid), 3, 0, &info, 136) != 136 {
			if rt.TryUnit(h.Process.Kill(int(pid), 0)).Err == nil {
				return nil, UsageError{Message: "the process creation time cannot be read"}
			}
			return nil, nil
		}
		if info[1] == 5 || info[25] != pid {
			return nil, nil
		}
		return new(rt.Tuple2[WorldProcess, string]{A: WorldProcess{PID: pid, Handle: 0}, B: strconv.Itoa(int(info[30])) + ":" + strconv.Itoa(int(info[32]))}), nil
	}
	stat, err := h.Fs.ReadText("/proc/" + strconv.Itoa(int(pid)) + "/stat")
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, UsageError{Message: gateMapError(failure2.Kind)}
		}
		return nil, UsageError{Message: "the process state cannot be read"}
	}
	found := worldLinuxStart(stat, pid)
	if found == nil {
		return nil, nil
	}
	start := *found
	boot, err := h.Fs.ReadText("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return nil, UsageError{Message: "the boot id cannot be read"}
	}
	return new(rt.Tuple2[WorldProcess, string]{A: WorldProcess{PID: pid, Handle: 0}, B: rt.Trim(boot) + ":" + start}), nil
}

func worldIdentifyWindows(h *Host, pid uint32) (*rt.Tuple2[WorldProcess, string], error) {
	handle := WorldHostOpen(0x101000, 0, pid)
	if handle == 0 {
		if rt.TryUnit(h.Process.Kill(int(pid), 0)).Err == nil {
			return nil, UsageError{Message: "the process cannot be opened"}
		}
		return nil, nil
	}
	process := WorldProcess{PID: pid, Handle: handle}
	state := WorldHostWait(handle, 0)
	if state == 0 {
		worldClose(process)
		return nil, nil
	}
	created := []uint32{0, 0}
	exited := []uint32{0, 0}
	kernel := []uint32{0, 0}
	user := []uint32{0, 0}
	if state != 0x102 || WorldHostTimes(handle, &created, &exited, &kernel, &user) == 0 {
		worldClose(process)
		return nil, UsageError{Message: "the process creation time cannot be read"}
	}
	return new(rt.Tuple2[WorldProcess, string]{A: process, B: worldHex8(created[1]) + worldHex8(created[0])}), nil
}

// Ends a process and everything it started.
func worldKillTree(h *Host, pid uint32) {
	if pid < 2 {
		return
	}
	if sys.Target() == sys.Windows {
		cmd := sys.NewCommand("taskkill")
		cmd.Args = []string{"/T", "/F", "/PID", strconv.Itoa(int(pid))}
		cmd.Stdout = sys.Discard
		cmd.Stderr = sys.Discard
		rt.Try(h.Process.RunStatus(cmd))
		return
	}
	WorldHostKillpg(int32(pid), 9)
}

func worldGroupLeft(pid uint32) bool {
	return sys.Target() != sys.Windows && WorldHostKillpg(int32(pid), 0) == 0
}

// The app outlives this command, so it must not keep our own output pipes open.
func worldSpawnWindows(h *Host, line string, root, log string) *WorldChild {
	attrs := []int{24, 0, 1}
	out := WorldHostFile(ciWide(log), 0x40000000, 3, attrs, 2, 0x80, 0)
	if out == math.MaxInt {
		return nil
	}
	defer func() {
		WorldHostClose(out)
	}()
	sink := WorldHostFile(ciWide("NUL"), 0x80000000, 3, attrs, 3, 0, 0)
	if sink == math.MaxInt {
		return nil
	}
	defer func() {
		WorldHostClose(sink)
	}()
	var held []int
	which := []uint32{0xfffffff6, 0xfffffff5, 0xfffffff4}
	for _, id := range which {
		handle := WorldHostStdHandle(id)
		flags := []uint32{0}
		if handle == 0 || handle == math.MaxInt || WorldHostHandleFlags(handle, &flags) == 0 || flags[0]%2 == 0 {
			continue
		}
		if WorldHostSetFlags(handle, 1, 0) != 0 {
			held = append(held, handle)
		}
	}
	defer func() {
		for i := range len(held) {
			WorldHostSetFlags(held[i], 1, 1)
		}
	}()
	system := rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows")
	cmd := ciWide("\"" + system + `\System32\cmd.exe" /d /s /c "` + line + "\"")
	startup := rt.Filled[int](13, 0)
	startup[0] = 104
	startup[7] = 256 * 4294967296
	startup[10] = sink
	startup[11] = out
	startup[12] = out
	info := rt.Filled[int](3, 0)
	if WorldHostStart(0, &cmd, 0, 0, 1, 0x08000000, 0, ciWide(root), startup, &info) == 0 {
		return nil
	}
	WorldHostClose(info[1])
	return new(WorldChild{PID: uint32(info[2] % 4294967296), Handle: info[0]})
}

// Starts a shell command that keeps running after this command ends, with its output in `log`.
func worldSpawn(h *Host, line string, root, log string) *WorldChild {
	if sys.Target() == sys.Windows {
		return worldSpawnWindows(h, line, root, log)
	}
	cmd := boardShell(h, root, line)
	opts := sys.SpawnOptions{
		Stdin:        sys.StdinNull,
		Stdout:       sys.ToFile(log),
		Stderr:       sys.ToFile(log),
		OwnGroup:     false,
		ResetSigpipe: true,
		Detached:     true,
	}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return nil
	}
	subject := child.Detach()
	if subject.Err == nil {
		return new(WorldChild{PID: subject.Value, Handle: 0})
	}
	errorValue := subject.Err.(sys.IoDetachError)
	errorValue.Child.Abort()
	return nil
}

func worldWindowsStatus(code uint32) string {
	if code >= 2147483648 {
		return "exit code: 0x" + worldHex8(code)
	}
	return "exit code: " + strconv.Itoa(int(code))
}

// How the started shell ended, or None while it runs.
func worldEnded(child WorldChild) *string {
	if sys.Target() == sys.Windows {
		if WorldHostWait(child.Handle, 0) != 0 {
			return nil
		}
		code := []uint32{1}
		WorldHostExitCode(child.Handle, &code)
		return new(worldWindowsStatus(code[0]))
	}
	status := []int32{0}
	usage := rt.Filled[int](32, 0)
	if WorldHostWait4(int32(child.PID), &status, 1, &usage) != int32(child.PID) {
		return nil
	}
	signal := status[0] % 128
	if signal != 0 {
		return new("signal: " + strconv.Itoa(int(signal)))
	}
	return new("exit status: " + strconv.Itoa(int(status[0]/256%256)))
}
