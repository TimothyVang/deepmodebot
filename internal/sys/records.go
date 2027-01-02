package sys

import (
	"fmt"
	"runtime"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type DirEntry struct {
	Name   string
	Kind   FileKind
	Hidden bool
}

type Stat struct {
	Kind     FileKind
	Len      int
	Modified rt.Timestamp
	Inode    int
	InodeHi  int
	Mode     uint16
	Dev      int
	Changed  rt.Timestamp
	Nlink    int
}

// Command is a program to run. An empty Cwd is the current folder, a nil Env the current environment,
// a zero TimeoutNs no limit. RawWinArgs replaces the quoted Args on Windows.
type Command struct {
	Program    string
	Args       []string
	Cwd        string
	Env        *[]string
	Stdout     Stream
	Stderr     Stream
	TimeoutNs  int
	RawWinArgs *string
}

type SpawnOptions struct {
	Stdin        StdinMode
	Stdout       Stream
	Stderr       Stream
	OwnGroup     bool
	ResetSigpipe bool
	Detached     bool
}

type Output struct {
	Status    Exit
	Stdout    string
	Stderr    string
	TimedOut  bool
	ElapsedMs int
}

type BytesOutput struct {
	Status    Exit
	Stdout    []byte
	Stderr    []byte
	Truncated bool
	TimedOut  bool
	ElapsedMs int
	Spawn     *IoError
}

// Nonzero is a program that ran and did not end with code 0.
type Nonzero struct{ Output Output }

// IoDetachError gives back a child that could not be detached.
type IoDetachError struct {
	Child *Child
	Err   IoError
}

type CopyOptions struct{ Overwrite CopyOverwrite }

type ListenOptions struct {
	NoReuseAddr bool
	ReusePort   bool
	Backlog     int32
	V6Only      *bool
}

type Timespec struct{ Sec, Nsec int64 }

type OS int

const (
	Linux OS = iota
	MacOS
	Windows
	Wasm
)

// Target is the operating system this program was built for.
func Target() OS {
	switch runtime.GOOS {
	case "windows":
		return Windows
	case "darwin":
		return MacOS
	}
	return Linux
}

type Arch int

const (
	X86 Arch = iota
	ARM
)

// HostCPU is the processor this program was built for.
func HostCPU() Arch {
	if runtime.GOARCH == "arm64" {
		return ARM
	}
	return X86
}

// DnsError says which host name could not be resolved and why.
type DnsError struct {
	Kind DnsKind
	Host string
}

type DnsKind int

const (
	DnsInvalidHost DnsKind = iota
	DnsNotFound
	DnsTemporary
	DnsPlatform
)

func (e DnsError) Error() string { return fmt.Sprintf("cannot resolve %s", e.Host) }

// CString checks that s can be passed to C, which ends a string at its first zero byte.
func CString(s string) (string, error) {
	for i := range len(s) {
		if s[i] == 0 {
			return "", rt.Malformed{At: i}
		}
	}
	return s, nil
}
