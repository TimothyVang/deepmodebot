package sys

import (
	"errors"
	"io/fs"
	"syscall"
)

// Error numbers of the C runtime on Windows. They are what an Errno or an OtherKind carries here.
const (
	eperm        = 1
	enoent       = 2
	eintr        = 4
	eio          = 5
	ebadf        = 9
	eagain       = 11
	enomem       = 12
	eacces       = 13
	ebusy        = 16
	eexist       = 17
	exdev        = 18
	enotdir      = 20
	eisdir       = 21
	einval       = 22
	enfile       = 23
	emfile       = 24
	enospc       = 28
	epipe        = 32
	enametoolong = 38
	enosys       = 40
	enotempty    = 41
	eaddrinuse   = 100
	eaddrnotavl  = 101
	econnaborted = 106
	econnrefused = 107
	econnreset   = 108
	ehostunreach = 110
	eloop        = 114
	enetunreach  = 118
	enotconn     = 126
	enotsup      = 129
	etimedout    = 138
)

var winErrors = map[syscall.Errno]int32{
	1: einval, 87: einval, 122: einval, 158: einval, 234: einval,
	2: enoent, 3: enoent, 15: enoent, 18: enoent, 53: enoent, 67: enoent, 123: enoent, 161: enoent, 203: enoent,
	4: emfile,
	5: eacces, 16: eacces, 19: eacces, 32: eacces, 33: eacces, 82: eacces, 1314: eacces,
	6: ebadf,
	8: enomem, 14: enomem, 84: enomem, 1130: enomem, 1450: enomem, 1451: enomem, 1452: enomem, 1453: enomem,
	1454: enomem, 1455: enomem, 1816: enomem,
	17: exdev,
	21: eagain, 997: eagain,
	36: enfile, 113: enfile,
	39: enospc, 112: enospc, 1295: enospc,
	50: enotsup,
	80: eexist, 183: eexist,
	109: epipe, 232: epipe, 233: epipe,
	111: enametoolong, 206: enametoolong,
	120: enosys,
	145: enotempty,
	170: ebusy,
	267: enotdir,
	995: eintr,
	258: etimedout, 1460: etimedout,
	1921: eloop,

	10004: eintr, 10009: ebadf, 10013: eacces, 10022: einval, 10024: emfile, 10035: eagain, 10048: eaddrinuse,
	10049: eaddrnotavl, 10051: enetunreach, 10053: econnaborted, 10054: econnreset, 10057: enotconn, 10058: epipe,
	10060: etimedout, 10061: econnrefused, 10065: ehostunreach,
}

// errnoOf is the C error number behind err.
func errnoOf(err error) int32 {
	var code syscall.Errno
	if errors.As(err, &code) {
		if code >= syscall.APPLICATION_ERROR {
			switch code {
			case syscall.ENOENT:
				return enoent
			case syscall.EEXIST:
				return eexist
			case syscall.ENOTDIR:
				return enotdir
			case syscall.EISDIR:
				return eisdir
			case syscall.EINVAL:
				return einval
			case syscall.EWINDOWS, syscall.ENOSYS:
				return enosys
			}
			return eio
		}
		if n, ok := winErrors[code]; ok {
			return n
		}
		return eio
	}
	switch {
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
