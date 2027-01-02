// Written by hand, not translated.

package dmb

import (
	"os"
	"time"
)

func LoopPidWin() uint32  { return uint32(os.Getpid()) }
func LoopPidPosix() int32 { return int32(os.Getpid()) }

// The calendar calls keep the whole time in the first word of tm.

func HostCalendarWindows(tm *[]int, stamp []int64) int32 {
	(*tm)[0] = int(stamp[0])
	return 0
}

func HostCalendarPosix(stamp []int64, tm *[]int) int {
	(*tm)[0] = int(stamp[0])
	return 1
}

// HostCalendarFormat writes the local day as 2006-01-02 and returns its length, or 0 if it does not fit.
func HostCalendarFormat(out *[]byte, size int, _ []byte, tm []int) int {
	day := time.Unix(int64(tm[0]), 0).Format(time.DateOnly)
	if len(day) >= size {
		return 0
	}
	return copy(*out, day)
}
