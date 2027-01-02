package sys

import (
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"time"
)

const (
	// pollWait bounds a call on a socket in polling mode. Data that is there is returned without waiting.
	pollWait = time.Millisecond
	// sendChunk is the most a polling socket takes over in one call.
	sendChunk = 64 << 10
	// closeWait is how long closing waits for bytes that were taken over.
	closeWait = time.Second
)

// Net opens and uses TCP sockets.
type Net struct{}

func LiveNet() *Net { return &Net{} }

func (*Net) Listen(addr netip.AddrPort, _ ListenOptions) (*File, error) {
	l, err := net.ListenTCP("tcp", net.TCPAddrFromAddrPort(addr))
	if err != nil {
		return nil, ioError(err, addr.String())
	}
	return register(&File{path: addr.String(), listener: l}), nil
}

// Connect opens a connection. Without a timeout it waits as long as the operating system does.
func (*Net) Connect(addr netip.AddrPort, timeout *Timespec) (*File, error) {
	var d net.Dialer
	if timeout != nil {
		d.Timeout = max(time.Duration(timeout.Sec)*time.Second+time.Duration(timeout.Nsec), 1)
	}
	conn, err := d.Dial("tcp", addr.String())
	if err != nil {
		if e, ok := errors.AsType[net.Error](err); ok && e.Timeout() {
			return nil, IoError{TimedOut, addr.String()}
		}
		return nil, ioError(err, addr.String())
	}
	return register(&File{path: addr.String(), conn: conn}), nil
}

// SetNonblocking makes calls on f fail with WouldBlock where they would wait.
func (*Net) SetNonblocking(f *File, on bool) error {
	if f.listener == nil && f.conn == nil {
		return ErrnoError(ebadf, "")
	}
	f.polling = on
	return nil
}

func (f *File) deadline() time.Time {
	if f.polling {
		return time.Now().Add(pollWait)
	}
	return time.Time{}
}

// socketError names no path, and tells a call that ran out of its poll time as WouldBlock.
func socketError(err error) error {
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return IoError{WouldBlock, ""}
	}
	return ioError(err, "")
}

// AcceptNonblocking takes the next connection of a listener. The connection is in polling mode.
func (*Net) AcceptNonblocking(f *File) (*File, error) {
	if f.listener == nil {
		return nil, ErrnoError(ebadf, "")
	}
	if err := f.listener.SetDeadline(f.deadline()); err != nil {
		return nil, socketError(err)
	}
	conn, err := f.listener.Accept()
	if err != nil {
		return nil, socketError(err)
	}
	return register(&File{path: conn.RemoteAddr().String(), conn: conn, polling: true}), nil
}

func (*Net) LocalPort(f *File) (uint16, error) {
	var addr net.Addr
	switch {
	case f.listener != nil:
		addr = f.listener.Addr()
	case f.conn != nil:
		addr = f.conn.LocalAddr()
	default:
		return 0, ErrnoError(ebadf, "")
	}
	return addr.(*net.TCPAddr).AddrPort().Port(), nil
}

// RecvUpto appends at most limit bytes to into. It returns 0 once the other side has finished sending.
func (*Net) RecvUpto(f *File, into *[]byte, limit int) (int, error) {
	if f.conn == nil {
		return 0, ErrnoError(ebadf, "")
	}
	if limit <= 0 {
		return 0, nil
	}
	if err := f.conn.SetReadDeadline(f.deadline()); err != nil {
		return 0, socketError(err)
	}
	buf := make([]byte, min(limit, sendChunk))
	n, err := f.conn.Read(buf)
	*into = append(*into, buf[:n]...)
	if n > 0 || err == nil || errors.Is(err, io.EOF) {
		return n, nil
	}
	return 0, socketError(err)
}

// settle waits until the bytes f took over are written.
func (f *File) settle() error {
	if f.writing == nil {
		return nil
	}
	err := <-f.writing
	f.writing = nil
	return err
}

// Send writes all of data, in polling mode too.
func (*Net) Send(f *File, data []byte) error {
	if f.conn == nil {
		return ErrnoError(ebadf, "")
	}
	if err := f.settle(); err != nil {
		return socketError(err)
	}
	if _, err := f.conn.Write(data); err != nil {
		return socketError(err)
	}
	return nil
}

// SendFrom writes some of data from byte at on and returns how much. In polling mode it hands a copy to
// a writer, because a write that is cut off by a deadline may have sent part of its bytes.
func (n *Net) SendFrom(f *File, data []byte, at int) (int, error) {
	if f.conn == nil {
		return 0, ErrnoError(ebadf, "")
	}
	rest := data[min(at, len(data)):]
	if len(rest) == 0 {
		return 0, nil
	}
	if !f.polling {
		return len(rest), n.Send(f, rest)
	}
	if f.writing != nil {
		select {
		case err := <-f.writing:
			f.writing = nil
			if err != nil {
				return 0, socketError(err)
			}
		case <-time.After(pollWait):
			return 0, IoError{WouldBlock, ""}
		}
	}
	chunk := append([]byte(nil), rest[:min(len(rest), sendChunk)]...)
	done := make(chan error, 1)
	go func() {
		_, err := f.conn.Write(chunk)
		done <- err
	}()
	f.writing = done
	return len(chunk), nil
}

// ShutdownWrite tells the other side that nothing more comes.
func (*Net) ShutdownWrite(f *File) error {
	conn, ok := f.conn.(*net.TCPConn)
	if !ok {
		return ErrnoError(ebadf, "")
	}
	if err := f.settle(); err != nil {
		return socketError(err)
	}
	if err := conn.CloseWrite(); err != nil {
		return socketError(err)
	}
	return nil
}

func (*Net) CloseQuiet(f *File) {
	if !forget(f) {
		return
	}
	if f.listener != nil {
		f.listener.Close()
	}
	if f.conn != nil {
		if f.writing != nil {
			f.conn.SetWriteDeadline(time.Now().Add(closeWait))
			f.settle()
		}
		f.conn.Close()
	}
}
