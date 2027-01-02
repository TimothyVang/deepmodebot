// Package sys is everything the program asks of the machine: files, processes, the clock, the network.
// Each service is an interface with a real layer and a test layer.
package sys

import (
	"fmt"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// IoKind says why a system call failed. OtherKind carries a raw error number.
type IoKind int64

const (
	NotFound IoKind = iota
	Denied
	Exists
	NotDir
	IsDir
	Invalid
	NotEmpty
	TimedOut
	BrokenPipe
	UnexpectedEof
	WouldBlock
	NotPermitted
)

const otherKind IoKind = 1 << 32

var kindMessages = [...]string{
	NotFound:      "No such file or directory",
	Denied:        "Permission denied",
	Exists:        "File exists",
	NotDir:        "Not a directory",
	IsDir:         "Is a directory",
	Invalid:       "Invalid argument",
	NotEmpty:      "Directory not empty",
	TimedOut:      "Operation timed out",
	BrokenPipe:    "Broken pipe",
	UnexpectedEof: "Unexpected end of file",
	WouldBlock:    "Resource temporarily unavailable",
	NotPermitted:  "Operation not permitted",
}

// OtherKind is the kind of an error number that has no name here.
func OtherKind(code int32) IoKind { return otherKind | IoKind(uint32(code)) }

func (k IoKind) IsOther() bool { return k&otherKind != 0 }

// Code is the raw error number of an OtherKind.
func (k IoKind) Code() int32 { return int32(uint32(k)) }

// Message is the text the operating system uses for k.
func (k IoKind) Message() string {
	if k.IsOther() {
		return Errno{k.Code()}.Message()
	}
	return kindMessages[k]
}

// IoError is a failed system call and the path or program it was about.
type IoError struct {
	Kind IoKind
	Path string
}

func (e IoError) Error() string { return e.Path + ": " + e.Kind.Message() }

// Exit is how a process ended. The zero value means nobody knows.
type Exit struct {
	state  exitState
	Number byte
}

type exitState byte

const (
	exitUnknown exitState = iota
	exitCode
	exitSignal
)

func ExitCode(code byte) Exit     { return Exit{exitCode, code} }
func ExitSignal(number byte) Exit { return Exit{exitSignal, number} }

func (e Exit) Exited() bool   { return e.state == exitCode }
func (e Exit) Signaled() bool { return e.state == exitSignal }
func (e Exit) Unknown() bool  { return e.state == exitUnknown }

// Stream is where the output of a process goes. The zero value captures it.
type Stream struct {
	to     streamTo
	path   string
	append bool
}

type streamTo byte

const (
	toCapture streamTo = iota
	toNull
	toInherit
	toStdout
	toFile
)

var (
	Capture     = Stream{}
	Discard     = Stream{to: toNull}
	Inherit     = Stream{to: toInherit}
	MergeStdout = Stream{to: toStdout}
)

// ToFile writes the stream to a file, after what is there or instead of it.
func ToFile(path string, add ...bool) Stream {
	return Stream{to: toFile, path: path, append: len(add) > 0 && add[0]}
}

// StdinMode is where a process reads its input from.
type StdinMode int

const (
	StdinInherit StdinMode = iota
	StdinNull
	StdinPipe
)

type Signal int

const (
	SigInt Signal = iota
	SigTerm
	SigHup
	SigQuit
	SigUsr1
	SigUsr2
)

type FileKind int

const (
	KindFile FileKind = iota
	KindDir
	KindSymlink
	KindOther
)

type CopyOverwrite int

const (
	Replace CopyOverwrite = iota
	FailIfExists
)

type WhichMode int

const (
	BinaryOnly WhichMode = iota
	AllowScripts
)

type LockMode int

const (
	LockShared LockMode = iota
	TryLockShared
	LockExclusive
	TryLockExclusive
	Unlock
)

type SyncMode int

const (
	SyncOrdered SyncMode = iota
	SyncStable
)

// FileTime is a time to give a file. The zero value leaves the time as it is.
type FileTime struct {
	set *rt.Timestamp
	now bool
}

func TimeNow() FileTime                 { return FileTime{now: true} }
func TimeAt(t rt.Timestamp) FileTime    { return FileTime{set: &t} }
func (e Nonzero) Error() string         { return fmt.Sprintf("exit status %d", e.Output.Status.Number) }
func (e IoDetachError) Error() string   { return e.Err.Error() }
func NewCommand(program string) Command { return Command{Program: program} }

// WindowsShell runs raw through cmd.exe exactly as written. Args repeats it for whoever inspects the command.
func WindowsShell(comspec, raw string) Command {
	tail := `/d /s /c "` + raw + `"`
	return Command{Program: comspec, Args: []string{"/d", "/s", "/c", raw}, RawWinArgs: &tail}
}

func hasNUL(s string) bool { return strings.ContainsRune(s, 0) }
