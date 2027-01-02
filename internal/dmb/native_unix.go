// Written by hand, not translated.

//go:build unix

package dmb

import "golang.org/x/sys/unix"

func result(err error) int32 {
	if err != nil {
		return -1
	}
	return 0
}

// wait4 stores the peak memory of pid in word 4 of usage, where struct rusage has it.
func wait4(pid int32, status *[]int32, options int32, usage *[]int) int32 {
	var ended unix.WaitStatus
	var used unix.Rusage
	got, err := unix.Wait4(int(pid), &ended, int(options), &used)
	if err != nil {
		return -1
	}
	(*status)[0] = int32(ended)
	if usage != nil {
		(*usage)[4] = int(used.Maxrss)
	}
	return int32(got)
}

func BenchHostWait4(pid int32, status *[]int32, options int32, usage *[]int) int32 {
	return wait4(pid, status, options, usage)
}

func WorldHostWait4(pid int32, status *[]int32, options int32, usage *[]int) int32 {
	return wait4(pid, status, options, usage)
}

func WorldHostKillpg(group, signal int32) int32 {
	return result(unix.Kill(-int(group), unix.Signal(signal)))
}

func LeaseHostPipe(ends *[]int32) int32 {
	p := make([]int, 2)
	if err := unix.Pipe(p); err != nil {
		return -1
	}
	(*ends)[0], (*ends)[1] = int32(p[0]), int32(p[1])
	return 0
}

func LeaseHostClose(fd int32) int32 { return result(unix.Close(int(fd))) }

func LeaseHostFlags(fd, command, value int32) int32 {
	got, err := unix.FcntlInt(uintptr(fd), int(command), int(value))
	if err != nil {
		return -1
	}
	return int32(got)
}

// LeaseHostPoll takes one struct pollfd as two words: the descriptor, then events and revents.
func LeaseHostPoll(event *[]int32, _ int, millis int32) int32 {
	fds := []unix.PollFd{{Fd: (*event)[0], Events: int16((*event)[1])}}
	got, err := unix.Poll(fds, int(millis))
	if err == unix.EINTR {
		return 0
	}
	if err != nil {
		return -1
	}
	(*event)[1] = int32(fds[0].Events) | int32(fds[0].Revents)<<16
	return int32(got)
}

func LeaseHostSignal(pid, signal int32) int32 {
	return result(unix.Kill(int(pid), unix.Signal(signal)))
}

func LeaseHostWait(pid int32, status *[]int32, flags int32) int32 {
	return wait4(pid, status, flags, nil)
}

// CiVolumesStatvfs stores f_frsize in word 1 and f_bavail in word 4, as struct statvfs does.
func CiVolumesStatvfs(path string, data *[]int) int32 {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return -1
	}
	(*data)[1], (*data)[4] = int(s.Bsize), int(s.Bavail)
	return 0
}

// The calls below are made only on Windows.

func BenchHostAssign(_, _ int) int32                   { return 0 }
func BenchHostExitCode(_ int, _ *[]uint32) int32       { return 0 }
func BenchHostJob(_, _ int) int                        { return 0 }
func BenchHostResume(_ int) uint32                     { return ^uint32(0) }
func BenchHostStop(_ int, _ uint32) int32              { return 0 }
func BenchHostWait(_ int, _ uint32) uint32             { return ^uint32(0) }
func CiMemoryWindows(_ *[]int) int32                   { return 0 }
func CiVolumesAssignJob(_, _ int) int32                { return 0 }
func CiVolumesAttributes(_ []uint16) uint32            { return ^uint32(0) }
func CiVolumesClose(_ int) int32                       { return 0 }
func CiVolumesCreateJob(_, _ int) int                  { return 0 }
func CiVolumesCurrentProcess() int                     { return -1 }
func CiVolumesDriveType(_ []uint16) uint32             { return 0 }
func CiVolumesID(_ int, _ *[]uint32) int32             { return 0 }
func LoadCpuWindows(_, _, _ *[]int) int32              { return 0 }
func WorldHostClose(_ int) int32                       { return 0 }
func WorldHostExitCode(_ int, _ *[]uint32) int32       { return 0 }
func WorldHostHandleFlags(_ int, _ *[]uint32) int32    { return 0 }
func WorldHostOpen(_ uint32, _ int32, _ uint32) int    { return 0 }
func WorldHostSetFlags(_ int, _, _ uint32) int32       { return 0 }
func WorldHostStdHandle(_ uint32) int                  { return -1 }
func WorldHostTimes(_ int, _, _, _, _ *[]uint32) int32 { return 0 }
func WorldHostWait(_ int, _ uint32) uint32             { return ^uint32(0) }

func BenchHostNullFile(_ []uint16, _, _ uint32, _ []int, _, _ uint32, _ int) int { return -1 }
func BenchHostQuery(_ int, _ uint32, _ *[]int, _ uint32, _ int) int32            { return 0 }
func BenchHostStart(_ int, _ *[]uint16, _, _ int, _ int32, _ uint32, _, _ int, _ []int, _ *[]int) int32 {
	return 0
}
func CiVolumesBasic(_ int, _ uint32, _ *[]int, _ uint32) int32 { return 0 }
func CiVolumesDiskFree(_ []uint16, _ *[]int, _, _ int) int32   { return 0 }
func CiVolumesInfo(_ []uint16, _ int, _ uint32, _, _, _ int, _ *[]uint16, _ uint32) int32 {
	return 0
}
func CiVolumesIoctl(_ int, _ uint32, _ int, _ uint32, _ *[]byte, _ uint32, _ *[]uint32, _ int) int32 {
	return 0
}
func CiVolumesJobLimits(_ int, _ uint32, _ []int, _ uint32) int32            { return 0 }
func CiVolumesOpen(_ []uint16, _, _ uint32, _ int, _, _ uint32, _ int) int   { return -1 }
func CiVolumesRoot(_ []uint16, _ *[]uint16, _ uint32) int32                  { return 0 }
func WorldHostFile(_ []uint16, _, _ uint32, _ []int, _, _ uint32, _ int) int { return -1 }
func WorldHostStart(_ int, _ *[]uint16, _, _ int, _ int32, _ uint32, _ int, _ []uint16, _ []int, _ *[]int) int32 {
	return 0
}
