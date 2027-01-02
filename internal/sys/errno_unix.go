//go:build unix

package sys

import (
	"errors"
	"io/fs"
	"syscall"
)

const (
	eperm        = int32(syscall.EPERM)
	enoent       = int32(syscall.ENOENT)
	eintr        = int32(syscall.EINTR)
	eio          = int32(syscall.EIO)
	ebadf        = int32(syscall.EBADF)
	eagain       = int32(syscall.EAGAIN)
	enomem       = int32(syscall.ENOMEM)
	eacces       = int32(syscall.EACCES)
	ebusy        = int32(syscall.EBUSY)
	eexist       = int32(syscall.EEXIST)
	exdev        = int32(syscall.EXDEV)
	enotdir      = int32(syscall.ENOTDIR)
	eisdir       = int32(syscall.EISDIR)
	einval       = int32(syscall.EINVAL)
	enfile       = int32(syscall.ENFILE)
	emfile       = int32(syscall.EMFILE)
	enospc       = int32(syscall.ENOSPC)
	epipe        = int32(syscall.EPIPE)
	enametoolong = int32(syscall.ENAMETOOLONG)
	enosys       = int32(syscall.ENOSYS)
	enotempty    = int32(syscall.ENOTEMPTY)
	eaddrinuse   = int32(syscall.EADDRINUSE)
	eaddrnotavl  = int32(syscall.EADDRNOTAVAIL)
	econnaborted = int32(syscall.ECONNABORTED)
	econnrefused = int32(syscall.ECONNREFUSED)
	econnreset   = int32(syscall.ECONNRESET)
	ehostunreach = int32(syscall.EHOSTUNREACH)
	eloop        = int32(syscall.ELOOP)
	enetunreach  = int32(syscall.ENETUNREACH)
	enotconn     = int32(syscall.ENOTCONN)
	enotsup      = int32(syscall.ENOTSUP)
	etimedout    = int32(syscall.ETIMEDOUT)
)

// errnoOf is the C error number behind err.
func errnoOf(err error) int32 {
	var code syscall.Errno
	switch {
	case errors.As(err, &code):
		return int32(code)
	case errors.Is(err, fs.ErrNotExist):
		return enoent
	case errors.Is(err, fs.ErrExist):
		return eexist
	case errors.Is(err, fs.ErrPermission):
		return eacces
	case errors.Is(err, fs.ErrClosed):
		return ebadf
	case errors.Is(err, fs.ErrInvalid):
		return einval
	}
	return eio
}
