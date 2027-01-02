//go:build unix

package sys

import (
	"os"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"golang.org/x/sys/unix"
)

func statDisk(path string, follow bool) (Stat, error) {
	var st unix.Stat_t
	stat := unix.Lstat
	if follow {
		stat = unix.Stat
	}
	if err := retry(func() error { return stat(path, &st) }); err != nil {
		return Stat{}, ioError(err, path)
	}
	return statOfUnix(&st), nil
}

func retry(call func() error) error {
	for {
		if err := call(); err != unix.EINTR {
			return err
		}
	}
}

func statHandle(f *os.File, path string) (Stat, error) {
	var st unix.Stat_t
	if err := retry(func() error { return unix.Fstat(int(f.Fd()), &st) }); err != nil {
		return Stat{}, ioError(err, path)
	}
	return statOfUnix(&st), nil
}

func statOfUnix(st *unix.Stat_t) Stat {
	kind := KindOther
	switch uint32(st.Mode) & unix.S_IFMT {
	case unix.S_IFREG:
		kind = KindFile
	case unix.S_IFDIR:
		kind = KindDir
	case unix.S_IFLNK:
		kind = KindSymlink
	}
	return Stat{Kind: kind, Len: int(st.Size), Mode: uint16(st.Mode), Inode: int(st.Ino), Dev: int(st.Dev), Nlink: int(st.Nlink),
		Modified: rt.Timestamp{Ns: st.Mtim.Nano()}, Changed: rt.Timestamp{Ns: st.Ctim.Nano()}}
}

func existsDisk(path string) (bool, error) {
	_, err := statDisk(path, false)
	if e, ok := err.(IoError); ok {
		if e.Kind == NotFound || e.Kind == NotDir {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func openDisk(path string, how OpenHow, mode uint32) (*os.File, error) {
	flags := unix.O_CLOEXEC
	switch {
	case how.reads() && how.writes():
		flags |= unix.O_RDWR
	case how.writes():
		flags |= unix.O_WRONLY
	}
	if how.creates() {
		flags |= unix.O_CREAT
	}
	if how.createsNew() {
		flags |= unix.O_EXCL
	}
	if how.noFollow() {
		flags |= unix.O_NOFOLLOW
	}
	switch how {
	case OpenTruncate, OpenReadWriteCreateTrunc:
		flags |= unix.O_TRUNC
	case OpenAppend:
		flags |= unix.O_APPEND
	case OpenReadNonBlock, OpenReadNonBlockNoFollow:
		flags |= unix.O_NONBLOCK
	}
	var fd int
	err := retry(func() (err error) {
		fd, err = unix.Open(path, flags, mode)
		return err
	})
	if err != nil {
		return nil, ioError(err, path)
	}
	return os.NewFile(uintptr(fd), path), nil
}

func renameDisk(from, to string) error {
	return retry(func() error { return unix.Rename(from, to) })
}

func removeDisk(path string) error { return ioFailure(os.Remove(path), path) }

func lockDisk(f *os.File, mode LockMode, path string) error {
	how := map[LockMode]int{LockShared: unix.LOCK_SH, TryLockShared: unix.LOCK_SH | unix.LOCK_NB,
		LockExclusive: unix.LOCK_EX, TryLockExclusive: unix.LOCK_EX | unix.LOCK_NB, Unlock: unix.LOCK_UN}[mode]
	return ioFailure(retry(func() error { return unix.Flock(int(f.Fd()), how) }), path)
}

func isJunction(string, os.DirEntry) bool { return false }

func hiddenEntry(e os.DirEntry) bool { return strings.HasPrefix(e.Name(), ".") }

func symlinkDisk(target, link string) error { return os.Symlink(target, link) }

// ExeSuffix ends the name of a program file.
const ExeSuffix = ""
