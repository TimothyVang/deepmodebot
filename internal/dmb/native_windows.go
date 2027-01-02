// Written by hand, not translated.
package dmb

import (
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procAssignProcessToJobObject     = kernel32.NewProc("AssignProcessToJobObject")
	procCloseHandle                  = kernel32.NewProc("CloseHandle")
	procCreateFile                   = kernel32.NewProc("CreateFileW")
	procCreateJobObject              = kernel32.NewProc("CreateJobObjectW")
	procCreateProcess                = kernel32.NewProc("CreateProcessW")
	procDeviceIoControl              = kernel32.NewProc("DeviceIoControl")
	procGetDiskFreeSpaceEx           = kernel32.NewProc("GetDiskFreeSpaceExW")
	procGetDriveType                 = kernel32.NewProc("GetDriveTypeW")
	procGetExitCodeProcess           = kernel32.NewProc("GetExitCodeProcess")
	procGetFileAttributes            = kernel32.NewProc("GetFileAttributesW")
	procGetFileInformationByHandle   = kernel32.NewProc("GetFileInformationByHandle")
	procGetFileInformationByHandleEx = kernel32.NewProc("GetFileInformationByHandleEx")
	procGetHandleInformation         = kernel32.NewProc("GetHandleInformation")
	procGetProcessTimes              = kernel32.NewProc("GetProcessTimes")
	procGetStdHandle                 = kernel32.NewProc("GetStdHandle")
	procGetSystemTimes               = kernel32.NewProc("GetSystemTimes")
	procGetVolumeInformation         = kernel32.NewProc("GetVolumeInformationW")
	procGetVolumePathName            = kernel32.NewProc("GetVolumePathNameW")
	procGlobalMemoryStatusEx         = kernel32.NewProc("GlobalMemoryStatusEx")
	procOpenProcess                  = kernel32.NewProc("OpenProcess")
	procQueryInformationJobObject    = kernel32.NewProc("QueryInformationJobObject")
	procResumeThread                 = kernel32.NewProc("ResumeThread")
	procSetHandleInformation         = kernel32.NewProc("SetHandleInformation")
	procSetInformationJobObject      = kernel32.NewProc("SetInformationJobObject")
	procTerminateProcess             = kernel32.NewProc("TerminateProcess")
	procWaitForSingleObject          = kernel32.NewProc("WaitForSingleObject")
)

// at is the address of the first item, as a C pointer parameter takes it.
func at[T any](items []T) unsafe.Pointer { return unsafe.Pointer(unsafe.SliceData(items)) }

// handleOf keeps a handle as an int. INVALID_HANDLE_VALUE becomes math.MaxInt, which callers test for.
func handleOf(r uintptr) int {
	if r == ^uintptr(0) {
		return math.MaxInt
	}
	return int(r)
}

func BenchHostNullFile(name []uint16, access, share uint32, attrs []int, mode, flags uint32, template int) int {
	r, _, _ := procCreateFile.Call(uintptr(at(name)), uintptr(access), uintptr(share), uintptr(at(attrs)), uintptr(mode), uintptr(flags), uintptr(template))
	return handleOf(r)
}

func BenchHostJob(sa, name int) int {
	r, _, _ := procCreateJobObject.Call(uintptr(sa), uintptr(name))
	return int(r)
}

func BenchHostStart(app int, cmd *[]uint16, sa, ta int, inherit int32, flags uint32, env, dir int, startup []int, info *[]int) int32 {
	r, _, _ := procCreateProcess.Call(uintptr(app), uintptr(at(*cmd)), uintptr(sa), uintptr(ta), uintptr(inherit), uintptr(flags), uintptr(env), uintptr(dir), uintptr(at(startup)), uintptr(at(*info)))
	return int32(r)
}

func BenchHostAssign(job, proc int) int32 {
	r, _, _ := procAssignProcessToJobObject.Call(uintptr(job), uintptr(proc))
	return int32(r)
}

func BenchHostResume(thread int) uint32 {
	r, _, _ := procResumeThread.Call(uintptr(thread))
	return uint32(r)
}

func BenchHostWait(handle int, timeout uint32) uint32 {
	r, _, _ := procWaitForSingleObject.Call(uintptr(handle), uintptr(timeout))
	return uint32(r)
}

func BenchHostExitCode(handle int, code *[]uint32) int32 {
	r, _, _ := procGetExitCodeProcess.Call(uintptr(handle), uintptr(at(*code)))
	return int32(r)
}

func BenchHostStop(handle int, code uint32) int32 {
	r, _, _ := procTerminateProcess.Call(uintptr(handle), uintptr(code))
	return int32(r)
}

func BenchHostQuery(job int, class uint32, data *[]int, size uint32, used int) int32 {
	r, _, _ := procQueryInformationJobObject.Call(uintptr(job), uintptr(class), uintptr(at(*data)), uintptr(size), uintptr(used))
	return int32(r)
}

func CiVolumesDiskFree(path []uint16, available *[]int, total, free int) int32 {
	r, _, _ := procGetDiskFreeSpaceEx.Call(uintptr(at(path)), uintptr(at(*available)), uintptr(total), uintptr(free))
	return int32(r)
}

// CiVolumesCurrentProcess is the pseudo handle that stands for the calling process.
func CiVolumesCurrentProcess() int { return -1 }

func CiVolumesCreateJob(sa, name int) int { return BenchHostJob(sa, name) }

func CiVolumesJobLimits(job int, kind uint32, data []int, size uint32) int32 {
	r, _, _ := procSetInformationJobObject.Call(uintptr(job), uintptr(kind), uintptr(at(data)), uintptr(size))
	return int32(r)
}

func CiVolumesAssignJob(job, process int) int32 { return BenchHostAssign(job, process) }

func CiVolumesIoctl(fd int, code uint32, input int, n uint32, out *[]byte, size uint32, written *[]uint32, overlapped int) int32 {
	r, _, _ := procDeviceIoControl.Call(uintptr(fd), uintptr(code), uintptr(input), uintptr(n), uintptr(at(*out)), uintptr(size), uintptr(at(*written)), uintptr(overlapped))
	return int32(r)
}

func CiVolumesAttributes(path []uint16) uint32 {
	r, _, _ := procGetFileAttributes.Call(uintptr(at(path)))
	return uint32(r)
}

func CiVolumesRoot(path []uint16, buffer *[]uint16, n uint32) int32 {
	r, _, _ := procGetVolumePathName.Call(uintptr(at(path)), uintptr(at(*buffer)), uintptr(n))
	return int32(r)
}

func CiVolumesDriveType(root []uint16) uint32 {
	r, _, _ := procGetDriveType.Call(uintptr(at(root)))
	return uint32(r)
}

func CiVolumesInfo(root []uint16, name int, n uint32, serial, longest, flags int, fs *[]uint16, size uint32) int32 {
	r, _, _ := procGetVolumeInformation.Call(uintptr(at(root)), uintptr(name), uintptr(n), uintptr(serial), uintptr(longest), uintptr(flags), uintptr(at(*fs)), uintptr(size))
	return int32(r)
}

func CiVolumesOpen(path []uint16, access, share uint32, sa int, disposition, flags uint32, template int) int {
	r, _, _ := procCreateFile.Call(uintptr(at(path)), uintptr(access), uintptr(share), uintptr(sa), uintptr(disposition), uintptr(flags), uintptr(template))
	return handleOf(r)
}

func CiVolumesBasic(fd int, class uint32, buf *[]int, size uint32) int32 {
	r, _, _ := procGetFileInformationByHandleEx.Call(uintptr(fd), uintptr(class), uintptr(at(*buf)), uintptr(size))
	return int32(r)
}

func CiVolumesID(fd int, buf *[]uint32) int32 {
	r, _, _ := procGetFileInformationByHandle.Call(uintptr(fd), uintptr(at(*buf)))
	return int32(r)
}

func CiVolumesClose(fd int) int32 {
	r, _, _ := procCloseHandle.Call(uintptr(fd))
	return int32(r)
}

func CiMemoryWindows(status *[]int) int32 {
	r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(at(*status)))
	return int32(r)
}

func LoadCpuWindows(idle, kernel, user *[]int) int32 {
	r, _, _ := procGetSystemTimes.Call(uintptr(at(*idle)), uintptr(at(*kernel)), uintptr(at(*user)))
	return int32(r)
}

func WorldHostOpen(access uint32, inherit int32, pid uint32) int {
	r, _, _ := procOpenProcess.Call(uintptr(access), uintptr(inherit), uintptr(pid))
	return int(r)
}

func WorldHostWait(handle int, timeout uint32) uint32 { return BenchHostWait(handle, timeout) }

func WorldHostTimes(handle int, created, exited, kernel, user *[]uint32) int32 {
	r, _, _ := procGetProcessTimes.Call(uintptr(handle), uintptr(at(*created)), uintptr(at(*exited)), uintptr(at(*kernel)), uintptr(at(*user)))
	return int32(r)
}

func WorldHostExitCode(handle int, code *[]uint32) int32 { return BenchHostExitCode(handle, code) }

func WorldHostClose(handle int) int32 { return CiVolumesClose(handle) }

func WorldHostFile(name []uint16, access, share uint32, attrs []int, mode, flags uint32, template int) int {
	return BenchHostNullFile(name, access, share, attrs, mode, flags, template)
}

func WorldHostStart(app int, cmd *[]uint16, sa, ta int, inherit int32, flags uint32, env int, dir []uint16, startup []int, info *[]int) int32 {
	r, _, _ := procCreateProcess.Call(uintptr(app), uintptr(at(*cmd)), uintptr(sa), uintptr(ta), uintptr(inherit), uintptr(flags), uintptr(env), uintptr(at(dir)), uintptr(at(startup)), uintptr(at(*info)))
	return int32(r)
}

func WorldHostStdHandle(which uint32) int {
	r, _, _ := procGetStdHandle.Call(uintptr(which))
	return handleOf(r)
}

func WorldHostHandleFlags(handle int, flags *[]uint32) int32 {
	r, _, _ := procGetHandleInformation.Call(uintptr(handle), uintptr(at(*flags)))
	return int32(r)
}

func WorldHostSetFlags(handle int, mask, flags uint32) int32 {
	r, _, _ := procSetHandleInformation.Call(uintptr(handle), uintptr(mask), uintptr(flags))
	return int32(r)
}

// The calls below exist only on Linux and macOS. Nothing reaches them on Windows.

func BenchHostWait4(_ int32, _ *[]int32, _ int32, _ *[]int) int32 { return -1 }

func CiMemoryMach() uint32 { return 0 }

func CiMemoryPage(_ uint32, _ *[]int) int32 { return -1 }

func CiMemoryStats(_ uint32, _ int32, _, _ *[]uint32) int32 { return -1 }

func CiVolumesLimitResource(_ int32, _ []int) int32 { return -1 }

func CiVolumesStatfs(_ string, _ *[]int) int32 { return -1 }

func CiVolumesStatvfs(_ string, _ *[]int) int32 { return -1 }

func LeaseHostClose(_ int32) int32 { return -1 }

func LeaseHostFlags(_, _, _ int32) int32 { return -1 }

func LeaseHostPipe(_ *[]int32) int32 { return -1 }

func LeaseHostPoll(_ *[]int32, _ int, _ int32) int32 { return -1 }

func LeaseHostSignal(_, _ int32) int32 { return -1 }

func LeaseHostSubreaper(_ int32, _ int) int32 { return -1 }

func LeaseHostWait(_ int32, _ *[]int32, _ int32) int32 { return -1 }

func LoadCpuMach() uint32 { return 0 }

func LoadCpuStats(_ uint32, _ int32, _, _ *[]uint32) int32 { return -1 }

// The calls below are made only on Linux and macOS.

func WorldHostBsdInfo(_, _ int32, _ int, _ *[]uint32, _ int32) int32 { return -1 }

func WorldHostKillpg(_, _ int32) int32 { return -1 }

func WorldHostWait4(_ int32, _ *[]int32, _ int32, _ *[]int) int32 { return -1 }
