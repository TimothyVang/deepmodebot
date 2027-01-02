// Written by hand, not translated.

package dmb

import "golang.org/x/sys/unix"

// CiVolumesStatfs stores the file system type in word 0.
func CiVolumesStatfs(path string, data *[]int) int32 {
	var s unix.Statfs_t
	if err := unix.Statfs(path, &s); err != nil {
		return -1
	}
	(*data)[0] = int(uint32(s.Type))
	return 0
}

func CiVolumesLimitResource(kind int32, limits []int) int32 {
	return result(unix.Setrlimit(int(kind), &unix.Rlimit{Cur: uint64(limits[0]), Max: uint64(limits[1])}))
}

func LeaseHostSubreaper(command int32, enabled int) int32 {
	return result(unix.Prctl(int(command), uintptr(enabled), 0, 0, 0))
}

// The calls below are made only on macOS.

func CiMemoryMach() uint32                                  { return 0 }
func CiMemoryPage(_ uint32, _ *[]int) int32                 { return -1 }
func CiMemoryStats(_ uint32, _ int32, _, _ *[]uint32) int32 { return -1 }
func LoadCpuMach() uint32                                   { return 0 }
func LoadCpuStats(_ uint32, _ int32, _, _ *[]uint32) int32  { return -1 }

func WorldHostBsdInfo(_, _ int32, _ int, _ *[]uint32, _ int32) int32 { return -1 }
