package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func benchQuote(arg string) string {
	var out strings.Builder
	out.WriteString("\"")
	var slashes strings.Builder
	for c := range rt.Chars(arg) {
		if c == 92 {
			slashes.WriteString("\\")
			continue
		}
		out.WriteString(slashes.String())
		if c == 34 {
			out.WriteString(slashes.String())
			out.WriteString("\\")
		}
		slashes.Reset()
		out.WriteRune(rune(c))
	}
	out.WriteString(slashes.String())
	out.WriteString(slashes.String())
	out.WriteString("\"")
	return out.String()
}

// CREATE_SUSPENDED keeps even short-lived subprocesses inside the accounting job.
// STARTUPINFOW and JOBOBJECT_EXTENDED_LIMIT_INFORMATION use the Win64 layout.
func benchWindows(argv []string) (bool, int) {
	job := BenchHostJob(0, 0)
	if job == 0 {
		return false, 0
	}
	defer func() {
		CiVolumesClose(job)
	}()
	var words []string
	for _, arg := range argv {
		words = append(words, benchQuote(arg))
	}
	line := ciWide(strings.Join(words, " "))
	startup := rt.Filled[int](13, 0)
	startup[0] = 104
	sink := BenchHostNullFile(ciWide("NUL"), 0xc0000000, 3, []int{24, 0, 1}, 3, 0, 0)
	if sink == math.MaxInt {
		return false, 0
	}
	defer func() {
		CiVolumesClose(sink)
	}()
	startup[7] = 256 * 4294967296
	startup[10] = sink
	startup[11] = sink
	startup[12] = sink
	info := rt.Filled[int](3, 0)
	if BenchHostStart(0, &line, 0, 0, 1, 0x08000004, 0, 0, startup, &info) == 0 {
		return false, 0
	}
	defer func() {
		CiVolumesClose(info[1])
		CiVolumesClose(info[0])
	}()
	if BenchHostAssign(job, info[0]) == 0 || BenchHostResume(info[1]) == uint32(math.MaxUint32) {
		BenchHostStop(info[0], 1)
		return false, 0
	}
	if BenchHostWait(info[0], uint32(math.MaxUint32)) != 0 {
		return false, 0
	}
	code := []uint32{1}
	data := rt.Filled[int](18, 0)
	if BenchHostQuery(job, 9, &data, 144, 0) == 0 {
		return false, 0
	}
	return BenchHostExitCode(info[0], &code) != 0 && code[0] == 0, data[17]
}

func benchMeasure(h *Host, argv []string) (bool, int) {
	if sys.Target() == sys.Windows {
		return benchWindows(argv)
	}
	cmd := sys.NewCommand(argv[0])
	cmd.Args = slices.Clone(argv[1:len(argv)])
	opts := sys.SpawnOptions{Stdin: sys.StdinInherit, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: false, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return false, 0
	}
	var pid uint32
	subject := child.Detach()
	if subject.Err == nil {
		pid = subject.Value
	} else {
		errorValue := subject.Err.(sys.IoDetachError)
		errorValue.Child.Abort()
		return false, 0
	}
	if pid == 0 {
		return false, 0
	}
	status := []int32{0}
	usage := rt.Filled[int](32, 0)
	if BenchHostWait4(int32(pid), &status, 0, &usage) < 0 {
		return false, 0
	}
	v3 := status[0] == 0
	v2 := usage[4]
	var v int
	if sys.Target() == sys.MacOS {
		v = 1
	} else {
		v = 1024
	}
	return v3, v2 * v
}
