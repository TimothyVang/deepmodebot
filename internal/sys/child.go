package sys

import (
	"os"
	"sync"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Error numbers that the process layer reports itself. They are the same on every system.
const (
	errNotPermitted = 1
	errNoProcess    = 3
	errInvalid      = 22
	errFileTooLarge = 27
)

// quietFor is how long a pipe must stay empty, after its program ended, to count as finished. Only a pipe
// that another program still holds open takes this long.
const quietFor = 50 * time.Millisecond

// Child is a running program. CloseExit, Wait, Abort or Detach ends its use.
type Child struct {
	program  string
	pid      int
	process  *os.Process
	tree     tree
	stdin    *os.File
	stdout   *pump
	stderr   *pump
	deadline time.Time
	// over reports a stream that passed its limit.
	over chan struct{}
	// done is closed once exit is set.
	done chan struct{}
	exit Exit
}

func (c *Child) PID() uint32 { return uint32(c.pid) }

func (c *Child) fail(kind IoKind) error { return IoError{kind, c.program} }

func (c *Child) closePipes() {
	c.CloseStdin()
	c.stdout.close()
	c.stderr.close()
}

// CloseStdin tells the program that no more input comes.
func (c *Child) CloseStdin() {
	if c.stdin != nil {
		c.stdin.Close()
		c.stdin = nil
	}
}

func (c *Child) killTree() {
	if !c.tree.kill() {
		c.process.Kill()
	}
}

// Abort kills the program, and with its own group also everything it started.
func (c *Child) Abort() {
	c.killTree()
	<-c.done
	c.closePipes()
	c.tree.close()
}

// CloseExit closes the input, waits for the end and returns how the program ended.
func (c *Child) CloseExit() (Exit, error) {
	c.CloseStdin()
	return c.Wait()
}

// Wait waits for the end with the input still open.
func (c *Child) Wait() (Exit, error) {
	timer, stop := until(c.deadline)
	defer stop()
	select {
	case <-c.done:
	case <-timer:
		c.Abort()
		return Exit{}, c.fail(TimedOut)
	}
	c.closePipes()
	c.tree.close()
	return c.exit, nil
}

// WaitWithin waits at most ns nanoseconds and returns nil when the program still runs.
func (c *Child) WaitWithin(ns int) (*Exit, error) {
	limit := time.NewTimer(time.Duration(ns))
	defer limit.Stop()
	timer, stop := until(c.deadline)
	defer stop()
	select {
	case <-c.done:
		return new(c.exit), nil
	default:
	}
	select {
	case <-c.done:
		return new(c.exit), nil
	case <-timer:
		return nil, c.fail(TimedOut)
	case <-limit.C:
		return nil, nil
	}
}

func (c *Child) TryWait() (*Exit, error) {
	select {
	case <-c.done:
		return new(c.exit), nil
	default:
		return nil, nil
	}
}

// Detach leaves the program running on its own. The result holds its number, or 0 when it has ended.
func (c *Child) Detach() rt.Result[uint32, error] {
	if err := c.tree.letGo(); err != nil {
		return rt.Result[uint32, error]{Err: IoDetachError{Child: c, Err: ioError(err, c.program)}}
	}
	c.closePipes()
	pid := c.PID()
	select {
	case <-c.done:
		pid = 0
	default:
	}
	return rt.Result[uint32, error]{Value: pid}
}

func (c *Child) ReadStdout(into *[]byte) (int, error) { return c.read(c.stdout, into, c.deadline) }

func (c *Child) ReadStderr(into *[]byte) (int, error) { return c.read(c.stderr, into, c.deadline) }

func (c *Child) ReadStdoutWithin(into *[]byte, ns int) (int, error) {
	return c.read(c.stdout, into, c.within(ns))
}

func (c *Child) ReadStderrWithin(into *[]byte, ns int) (int, error) {
	return c.read(c.stderr, into, c.within(ns))
}

func (c *Child) within(ns int) time.Time {
	at := time.Now().Add(time.Duration(ns))
	if !c.deadline.IsZero() && c.deadline.Before(at) {
		return c.deadline
	}
	return at
}

// read adds what p holds to into, and returns 0 at the end of the stream.
func (c *Child) read(p *pump, into *[]byte, deadline time.Time) (int, error) {
	if p == nil {
		return 0, nil
	}
	timer, stop := until(deadline)
	defer stop()
	for {
		if n, end := p.take(into); n > 0 || end {
			return n, nil
		}
		select {
		case <-p.ready:
		case <-timer:
			if n, end := p.take(into); n > 0 || end {
				return n, nil
			}
			return 0, c.fail(TimedOut)
		}
	}
}

// WriteAll writes data to the input of the program. Its output is read meanwhile, so neither side gets stuck.
func (c *Child) WriteAll(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if c.stdin == nil {
		return c.fail(BrokenPipe)
	}
	c.stdin.SetWriteDeadline(c.deadline)
	if _, err := c.stdin.Write(data); err != nil {
		return ioError(err, c.program)
	}
	return nil
}

// WriteSome writes what fits at once and returns how much that was.
func (c *Child) WriteSome(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	if c.stdin == nil {
		return 0, c.fail(BrokenPipe)
	}
	c.stdin.SetWriteDeadline(c.deadline)
	n, err := writeOnce(c.stdin, data)
	if err != nil {
		return 0, ioError(err, c.program)
	}
	return n, nil
}

// pump reads a pipe all the time, so a program never waits for its reader. A nil pump is a stream that is
// not captured.
type pump struct {
	file  *os.File
	limit int
	over  chan<- struct{}
	// ready holds a token when there is something new to take.
	ready chan struct{}
	// stopped is closed when the reading ended.
	stopped chan struct{}

	mu        sync.Mutex
	data      []byte
	end       bool
	finishing bool
}

func (p *pump) run() {
	if p != nil {
		go p.loop()
	}
}

func (p *pump) loop() {
	defer close(p.stopped)
	chunk := make([]byte, 32<<10)
	kept := 0
	for {
		p.mu.Lock()
		finishing := p.finishing
		p.mu.Unlock()
		if finishing {
			p.file.SetReadDeadline(time.Now().Add(quietFor))
		}
		n, err := p.file.Read(chunk)
		if os.IsTimeout(err) && !finishing {
			// finish broke off the read that was waiting. What is left comes with a time limit.
			err = nil
		}
		kept += n
		over := p.limit > 0 && kept > p.limit
		p.mu.Lock()
		p.data = append(p.data, chunk[:n]...)
		p.end = err != nil || over
		p.mu.Unlock()
		select {
		case p.ready <- struct{}{}:
		default:
		}
		if over {
			p.over <- struct{}{}
			return
		}
		if err != nil {
			return
		}
	}
}

func (p *pump) take(into *[]byte) (n int, end bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n = len(p.data)
	*into = append(*into, p.data...)
	p.data = nil
	return n, p.end
}

// finish returns what is left in the pipe of a program that ended, and closes it.
func (p *pump) finish() []byte {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	p.finishing = true
	p.mu.Unlock()
	p.file.SetReadDeadline(time.Unix(1, 0))
	<-p.stopped
	p.file.Close()
	return p.data
}

func (p *pump) close() {
	if p != nil {
		p.file.Close()
	}
}
