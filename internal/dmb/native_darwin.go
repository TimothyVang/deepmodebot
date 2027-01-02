// Written by hand, not translated.

package dmb

import (
	"sync"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// mach holds the calls of libSystem that golang.org/x/sys does not offer.
var mach = sync.OnceValue(func() (m struct {
	host     func() uint32
	pageSize func(host uint32, size *uint64) int32
	stats    func(host uint32, flavor int32, info, count *uint32) int32
	stats64  func(host uint32, flavor int32, info, count *uint32) int32
}) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	purego.RegisterLibFunc(&m.host, lib, "mach_host_self")
	purego.RegisterLibFunc(&m.pageSize, lib, "host_page_size")
	purego.RegisterLibFunc(&m.stats, lib, "host_statistics")
	purego.RegisterLibFunc(&m.stats64, lib, "host_statistics64")
	return m
})

func CiMemoryMach() uint32 { return mach().host() }

func LoadCpuMach() uint32 { return mach().host() }

func CiMemoryPage(host uint32, size *[]int) int32 {
	var n uint64
	code := mach().pageSize(host, &n)
	(*size)[0] = int(n)
	return code
}

func CiMemoryStats(host uint32, flavor int32, info, count *[]uint32) int32 {
	return mach().stats64(host, flavor, &(*info)[0], &(*count)[0])
}

func LoadCpuStats(host uint32, flavor int32, info, count *[]uint32) int32 {
	return mach().stats(host, flavor, &(*info)[0], &(*count)[0])
}

func CiVolumesLimitResource(kind int32, limits []int) int32 {
	return result(unix.Setrlimit(int(kind), &unix.Rlimit{Cur: uint64(limits[0]), Max: uint64(limits[1])}))
}

// The calls below are made only on Linux.

func CiVolumesStatfs(_ string, _ *[]int) int32 { return -1 }

func LeaseHostSubreaper(_ int32, _ int) int32 { return -1 }

var procPidInfo = sync.OnceValue(func() (call func(pid, flavor int32, arg uint64, info *uint32, size int32) int32) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	purego.RegisterLibFunc(&call, lib, "proc_pidinfo")
	return call
})

func WorldHostBsdInfo(pid, flavor int32, arg int, info *[]uint32, size int32) int32 {
	return procPidInfo()(pid, flavor, uint64(arg), &(*info)[0], size)
}
