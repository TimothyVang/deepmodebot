package sys

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/term"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Host holds every service of the machine. Tests replace the ones they need.
type Host struct {
	Fs      Fs
	Env     *Env
	Process Process
	Clock   Clock
	Random  Random
	Stdio   Stdio
	Net     *Net
	DNS     DNS
	Signals Signals
	Tasks   rt.Tasks
}

// Live is the real machine.
func Live() Host {
	return Host{Fs: SystemFs(), Env: SystemEnv(), Process: SystemProcess(), Clock: LiveClock(), Random: LiveRandom(),
		Stdio: LiveStdio(), Net: LiveNet(), DNS: LiveDNS(), Signals: LiveSignals(), Tasks: rt.PoolTasks()}
}

// EnvEntryBytes is one variable of an environment.
type EnvEntryBytes struct{ Key, Value []byte }

// EnvMap is a copy of an environment as it was at one moment.
type EnvMap struct{ entries []string }

// Env is the environment and the arguments of a program.
type Env struct {
	mu      sync.Mutex
	system  bool
	entries []string
	args    []string
	program *[]byte
}

func SystemEnv() *Env {
	program := []byte(os.Args[0])
	return &Env{system: true, args: os.Args[1:], program: &program}
}

// NewEnv is an empty environment for a test.
func NewEnv() *Env { return &Env{} }

// EnvOf answers from a snapshot.
func EnvOf(m EnvMap) *Env { return &Env{entries: m.entries} }

func (e *Env) all() []string {
	if e.system {
		return os.Environ()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.entries...)
}

func (e *Env) Snapshot() EnvMap { return EnvMap{e.all()} }

func (e *Env) Args() []string { return e.args }

// Program is the name the program was started under, nil in a test.
func (e *Env) Program() *[]byte { return e.program }

// Var is the value of a variable, nil when it is not set or not valid text.
func (e *Env) Var(name string) *string {
	if name == "" || strings.ContainsAny(name, "=\x00") {
		return nil
	}
	if e.system {
		if value, ok := os.LookupEnv(name); ok && utf8.ValidString(value) {
			return &value
		}
		return nil
	}
	for _, entry := range e.all() {
		if key, value, _ := strings.Cut(entry, "="); key == name && utf8.ValidString(value) {
			return &value
		}
	}
	return nil
}

// Entries lists the variables. Windows keeps the folder of each drive under names that start with "=",
// which are left out.
func (e *Env) Entries() []EnvEntryBytes {
	var out []EnvEntryBytes
	for _, entry := range e.all() {
		if key, value, ok := strings.Cut(entry, "="); ok && key != "" {
			out = append(out, EnvEntryBytes{[]byte(key), []byte(value)})
		}
	}
	return out
}

// Set changes a variable of a test environment.
func (e *Env) Set(name, value string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, entry := range e.entries {
		if strings.HasPrefix(entry, name+"=") {
			e.entries[i] = name + "=" + value
			return
		}
	}
	e.entries = append(e.entries, name+"="+value)
}

func (e *Env) SetBytes(name string, value []byte) error {
	if i := bytes.IndexByte(value, 0); i >= 0 {
		return rt.Malformed{At: i}
	}
	e.Set(name, string(value))
	return nil
}

// Clock tells the time. Now counts nanoseconds from some fixed moment and never goes back.
type Clock interface {
	Now() int
	Wall() rt.Timestamp
	Sleep(time.Duration)
}

type liveClock struct{ start time.Time }

// LiveClock starts an hour in, so that "now minus a few minutes" stays positive.
func LiveClock() Clock { return liveClock{time.Now().Add(-time.Hour)} }

func (c liveClock) Now() int            { return int(time.Since(c.start)) }
func (liveClock) Wall() rt.Timestamp    { return rt.Timestamp{Ns: time.Now().UnixNano()} }
func (liveClock) Sleep(d time.Duration) { time.Sleep(d) }

type fixedClock struct{}

// FixedClock stands still at the start of 1970, and its sleeps return at once.
func FixedClock() Clock { return fixedClock{} }

func (fixedClock) Now() int            { return 0 }
func (fixedClock) Wall() rt.Timestamp  { return rt.Timestamp{} }
func (fixedClock) Sleep(time.Duration) {}

type Random interface{ Bytes(n int) ([]byte, error) }

type liveRandom struct{}

func LiveRandom() Random { return liveRandom{} }

func (liveRandom) Bytes(n int) ([]byte, error) {
	out := make([]byte, n)
	rand.Read(out)
	return out, nil
}

type fixedRandom struct{}

// FixedRandom gives the same bytes on every call: SplitMix64 from seed 0.
func FixedRandom() Random { return fixedRandom{} }

func (fixedRandom) Bytes(n int) ([]byte, error) {
	var out []byte
	for state := uint64(0); len(out) < n; {
		state += 0x9e3779b97f4a7c15
		z := state
		z = (z ^ z>>30) * 0xbf58476d1ce4e5b9
		z = (z ^ z>>27) * 0x94d049bb133111eb
		out = binary.BigEndian.AppendUint64(out, z^z>>31)
	}
	return out[:n], nil
}

// Stdio is the console of a program.
type Stdio interface {
	// Read adds what one read returns to into, and 0 at the end of the input.
	Read(into *[]byte) (int, error)
	// ReadAll reads to the end and fails when there are more than limit bytes.
	ReadAll(limit int) ([]byte, error)
	Write(data []byte) error
	Eprintln(line string)
	WriteErr(data []byte) error
	IsTTY(fd int32) bool
	// The rest is for tests of a CaptureStdio.
	ClearStdout()
	Feed(text string)
	StdoutText() (string, error)
	StderrText() (string, error)
}

type stdio struct {
	mu       sync.Mutex
	in       io.Reader
	out, err io.Writer
	live     bool
}

func LiveStdio() Stdio { return &stdio{in: os.Stdin, out: os.Stdout, err: os.Stderr, live: true} }

// NullStdio reads nothing and drops what is written.
func NullStdio() Stdio { return &stdio{in: strings.NewReader(""), out: io.Discard, err: io.Discard} }

// CaptureStdio keeps what is written and reads what a test feeds it.
func CaptureStdio() Stdio {
	return &stdio{in: &bytes.Buffer{}, out: &bytes.Buffer{}, err: &bytes.Buffer{}}
}

func (s *stdio) Read(into *[]byte) (int, error) {
	buf := make([]byte, 64<<10)
	n, err := s.in.Read(buf)
	*into = append(*into, buf[:n]...)
	if n == 0 && err != nil && err != io.EOF && !errors.Is(err, os.ErrClosed) {
		return 0, ioError(err, "<stdin>")
	}
	return n, nil
}

func (s *stdio) ReadAll(limit int) ([]byte, error) {
	var data []byte
	for len(data) <= limit {
		n, err := s.Read(&data)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return data, nil
		}
	}
	return nil, IoError{Invalid, "<stdin>"}
}

func (s *stdio) Write(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.out.Write(data); err != nil {
		return ioError(err, "<stdout>")
	}
	return nil
}

func (s *stdio) WriteErr(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.err.Write(data); err != nil {
		return ioError(err, "<stderr>")
	}
	return nil
}

func (s *stdio) Eprintln(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	io.WriteString(s.err, line+"\n")
}

func (s *stdio) IsTTY(fd int32) bool {
	if !s.live || fd < 0 || fd > 2 {
		return false
	}
	return term.IsTerminal(int([]*os.File{os.Stdin, os.Stdout, os.Stderr}[fd].Fd()))
}

func (s *stdio) ClearStdout()                { s.out.(*bytes.Buffer).Reset() }
func (s *stdio) Feed(text string)            { s.in.(*bytes.Buffer).WriteString(text) }
func (s *stdio) StdoutText() (string, error) { return rt.Text(s.out.(*bytes.Buffer).Bytes()) }
func (s *stdio) StderrText() (string, error) { return rt.Text(s.err.(*bytes.Buffer).Bytes()) }
