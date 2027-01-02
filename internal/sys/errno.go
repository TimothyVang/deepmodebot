package sys

import (
	"errors"
	"fmt"
	"io"
)

var errnoMessages = map[int32]string{
	eperm:        "Operation not permitted",
	enoent:       "No such file or directory",
	eintr:        "Interrupted system call",
	eio:          "Input/output error",
	ebadf:        "Bad file descriptor",
	eagain:       "Resource temporarily unavailable",
	enomem:       "Cannot allocate memory",
	eacces:       "Permission denied",
	ebusy:        "Device or resource busy",
	eexist:       "File exists",
	exdev:        "Invalid cross-device link",
	enotdir:      "Not a directory",
	eisdir:       "Is a directory",
	einval:       "Invalid argument",
	enfile:       "Too many open files in system",
	emfile:       "Too many open files",
	enospc:       "No space left on device",
	epipe:        "Broken pipe",
	enametoolong: "File name too long",
	enosys:       "Function not implemented",
	enotempty:    "Directory not empty",
	eaddrinuse:   "Address already in use",
	eaddrnotavl:  "Cannot assign requested address",
	econnaborted: "Software caused connection abort",
	econnrefused: "Connection refused",
	econnreset:   "Connection reset by peer",
	ehostunreach: "No route to host",
	eloop:        "Too many levels of symbolic links",
	enetunreach:  "Network is unreachable",
	enotconn:     "Transport endpoint is not connected",
	enotsup:      "Operation not supported",
	etimedout:    "Connection timed out",
}

// Errno is a raw C error number of this operating system.
type Errno struct{ Code int32 }

func (e Errno) Error() string { return e.Message() }

// Message is the usual text for the number, the same on every system.
func (e Errno) Message() string {
	if text, ok := errnoMessages[e.Code]; ok {
		return text
	}
	return fmt.Sprintf("Unknown error %d", e.Code)
}

func kindOfCode(code int32) IoKind {
	switch code {
	case enoent:
		return NotFound
	case eacces:
		return Denied
	case eperm:
		return NotPermitted
	case eexist:
		return Exists
	case enotdir:
		return NotDir
	case eisdir:
		return IsDir
	case einval:
		return Invalid
	case enotempty:
		return NotEmpty
	case etimedout:
		return TimedOut
	case epipe:
		return BrokenPipe
	case eagain:
		return WouldBlock
	}
	return OtherKind(code)
}

// ErrnoError is the IoError for a raw error number.
func ErrnoError(code int32, path string) IoError { return IoError{kindOfCode(code), path} }

// ioError turns a failure of the Go library into the IoError for path.
func ioError(err error, path string) IoError {
	if e, ok := errors.AsType[IoError](err); ok {
		return IoError{e.Kind, path}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return IoError{UnexpectedEof, path}
	}
	return ErrnoError(errnoOf(err), path)
}
