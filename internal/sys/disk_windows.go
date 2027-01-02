package sys

import (
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"golang.org/x/sys/windows"
)

// openHandle opens path for its attributes only, which works on folders and on files others have locked.
func openHandle(path string, access uint32, follow bool) (windows.Handle, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	flags := uint32(windows.FILE_FLAG_BACKUP_SEMANTICS)
	if !follow {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	return windows.CreateFile(name, access, shareAll, nil, windows.OPEN_EXISTING, flags, 0)
}

const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func statDisk(path string, follow bool) (Stat, error) {
	h, err := openHandle(path, windows.FILE_READ_ATTRIBUTES, follow)
	if err != nil {
		return Stat{}, slashError(err, path)
	}
	defer windows.CloseHandle(h)
	st, err := statOfHandle(h)
	if err != nil {
		return Stat{}, ioError(err, path)
	}
	if trailingSlash(path) && st.Kind != KindDir {
		return Stat{}, IoError{NotDir, path}
	}
	return st, nil
}

// slashError says NotDir for a path like file.txt/, which Windows calls an invalid name.
func slashError(err error, path string) error {
	if trailingSlash(path) {
		if _, missing := os.Stat(strings.TrimRight(path, `/\`)); missing == nil {
			return IoError{NotDir, path}
		}
	}
	return ioError(err, path)
}

func statHandle(f *os.File, path string) (Stat, error) {
	st, err := statOfHandle(windows.Handle(f.Fd()))
	return st, ioFailure(err, path)
}

// fileBasicInfo is FILE_BASIC_INFO. Its times count 100 ns steps since 1601.
type fileBasicInfo struct {
	created, accessed, written, changed int64
	attributes                          uint32
	_                                   uint32
}

// fileIDInfo is FILE_ID_INFO.
type fileIDInfo struct{ volume, low, high uint64 }

type fileTagInfo struct{ attributes, tag uint32 }

func query[T any](h windows.Handle, class uint32) (T, error) {
	var out T
	err := windows.GetFileInformationByHandleEx(h, class, (*byte)(unsafe.Pointer(&out)), uint32(unsafe.Sizeof(out)))
	return out, err
}

func fromFiletime(t int64) rt.Timestamp {
	const between1601And1970 = 116444736000000000
	return rt.Timestamp{Ns: (t - between1601And1970) * 100}
}

func statOfHandle(h windows.Handle) (Stat, error) {
	kind, err := windows.GetFileType(h)
	if err != nil {
		return Stat{}, err
	}
	if kind != windows.FILE_TYPE_DISK {
		return Stat{Kind: KindOther, Mode: 0o020666}, nil
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return Stat{}, err
	}
	basic, err := query[fileBasicInfo](h, windows.FileBasicInfo)
	if err != nil {
		return Stat{}, err
	}
	st := Stat{
		Kind:     KindFile,
		Mode:     0o100644,
		Len:      int(info.FileSizeHigh)<<32 | int(info.FileSizeLow),
		Inode:    int(info.FileIndexHigh)<<32 | int(info.FileIndexLow),
		Dev:      int(info.VolumeSerialNumber),
		Nlink:    int(info.NumberOfLinks),
		Modified: fromFiletime(basic.written),
		Changed:  fromFiletime(basic.changed),
	}
	// A volume without long file numbers, such as FAT, keeps the short ones.
	if id, err := query[fileIDInfo](h, windows.FileIdInfo); err == nil {
		st.Inode, st.InodeHi, st.Dev = int(id.low), int(id.high), int(id.volume)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0 {
		st.Mode = 0o100444
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		st.Kind, st.Mode, st.Len = KindDir, 0o040755, 0
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		tag, err := query[fileTagInfo](h, windows.FileAttributeTagInfo)
		if err == nil && (tag.tag == windows.IO_REPARSE_TAG_SYMLINK || tag.tag == windows.IO_REPARSE_TAG_MOUNT_POINT) {
			st.Kind, st.Mode, st.Len = KindSymlink, 0o120777, 0
		}
	}
	return st, nil
}

func existsDisk(path string) (bool, error) {
	st, err := statDisk(path, trailingSlash(path))
	if e, ok := err.(IoError); ok {
		if e.Kind == NotFound || e.Kind == NotDir {
			return false, nil
		}
		return false, err
	}
	if st.Kind == KindOther {
		return false, IoError{Invalid, path}
	}
	return true, nil
}

func openDisk(path string, how OpenHow, mode uint32) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, IoError{Invalid, path}
	}
	var access uint32
	if how.reads() {
		access |= windows.GENERIC_READ
	}
	switch {
	case how == OpenAppend:
		access |= windows.FILE_APPEND_DATA | windows.FILE_WRITE_ATTRIBUTES | windows.SYNCHRONIZE
	case how.writes():
		access |= windows.GENERIC_WRITE
	}
	disposition := uint32(windows.OPEN_EXISTING)
	switch {
	case how.createsNew():
		disposition = windows.CREATE_NEW
	case how == OpenTruncate || how == OpenReadWriteCreateTrunc:
		disposition = windows.CREATE_ALWAYS
	case how.creates():
		disposition = windows.OPEN_ALWAYS
	}
	flags := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if mode&0o200 == 0 && how.creates() {
		flags = windows.FILE_ATTRIBUTE_READONLY
	}
	if how.noFollow() || how.createsNew() {
		flags |= windows.FILE_FLAG_OPEN_REPARSE_POINT
	}
	h, err := windows.CreateFile(name, access, shareAll, nil, disposition, flags, 0)
	if err == windows.ERROR_ACCESS_DENIED && disposition == windows.CREATE_ALWAYS {
		// CREATE_ALWAYS refuses a hidden or system file, so open it and cut it short instead.
		if h, err = windows.CreateFile(name, access, shareAll, nil, windows.OPEN_EXISTING, flags, 0); err == nil {
			err = windows.Ftruncate(h, 0)
		}
	}
	if err != nil {
		if !trailingSlash(path) {
			if st, e := statDisk(path, true); e == nil && st.Kind == KindDir {
				return nil, IoError{IsDir, path}
			}
		} else if st, e := statDisk(strings.TrimRight(path, `/\`), true); e == nil && st.Kind == KindDir {
			return nil, IoError{NotFound, path}
		}
		return nil, slashError(err, path)
	}
	if how.noFollow() {
		if st, err := statOfHandle(h); err == nil && st.Kind == KindSymlink {
			windows.CloseHandle(h)
			return nil, ErrnoError(eloop, path)
		}
	}
	return os.NewFile(uintptr(h), path), nil
}

// symlinkDisk refuses, because an ordinary Windows account may not make links.
func symlinkDisk(_, _ string) error { return syscall.ENOSYS }

// renameDisk puts from in the place of to as rename does on Unix: a read-only or open target is replaced,
// and two names of one file stay as they are.
func renameDisk(from, to string) error {
	src, err := statDisk(from, false)
	if err != nil {
		return err
	}
	if src.Kind != KindDir && (trailingSlash(from) || trailingSlash(to)) {
		return IoError{NotDir, from}
	}
	if dst, err := statDisk(to, false); err == nil {
		switch {
		case src.Kind == KindDir && dst.Kind != KindDir:
			return IoError{NotDir, from}
		case src.Kind != KindDir && dst.Kind == KindDir:
			return IoError{IsDir, from}
		case src.Nlink > 1 && src.Inode == dst.Inode && src.InodeHi == dst.InodeHi && src.Dev == dst.Dev:
			return nil
		}
	}
	full, err := syscall.FullPath(strings.TrimRight(to, `/\`))
	if err != nil {
		return err
	}
	name, err := windows.UTF16FromString(full)
	if err != nil {
		return err
	}
	for wait := time.Millisecond; ; wait *= 2 {
		err := renameOnce(from, name)
		if err != windows.ERROR_SHARING_VIOLATION && err != windows.ERROR_ACCESS_DENIED || wait > 32*time.Millisecond {
			return err
		}
		time.Sleep(wait)
	}
}

// renameOnce moves from to the full path name, which ends in a zero.
func renameOnce(from string, name []uint16) error {
	h, err := openHandle(from, windows.DELETE|windows.FILE_READ_ATTRIBUTES, false)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	type header struct {
		flags  uint32
		root   windows.Handle
		length uint32
		name   [1]uint16
	}
	at := int(unsafe.Offsetof(header{}.name))
	// The buffer is made of uint64 so that the handle inside it is aligned.
	buf := make([]uint64, (at+2*len(name)+7)/8+1)
	info := (*header)(unsafe.Pointer(&buf[0]))
	info.length = uint32(2 * (len(name) - 1))
	copy(unsafe.Slice(&info.name[0], len(name)), name)
	info.flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS | windows.FILE_RENAME_IGNORE_READONLY_ATTRIBUTE
	set := func(class uint32) error {
		return windows.SetFileInformationByHandle(h, class, (*byte)(unsafe.Pointer(&buf[0])), uint32(len(buf)*8))
	}
	err = set(windows.FileRenameInfoEx)
	if err == windows.ERROR_INVALID_PARAMETER || err == windows.ERROR_INVALID_FUNCTION || err == windows.ERROR_NOT_SUPPORTED {
		info.flags = 1
		return set(windows.FileRenameInfo)
	}
	return err
}

func removeDisk(path string) error { return ioFailure(os.Remove(path), path) }

func lockDisk(f *os.File, mode LockMode, path string) error {
	h := windows.Handle(f.Fd())
	var at windows.Overlapped
	if mode == Unlock {
		err := windows.UnlockFileEx(h, 0, ^uint32(0), ^uint32(0), &at)
		if err == windows.ERROR_NOT_LOCKED {
			return nil
		}
		return ioFailure(err, path)
	}
	var flags uint32
	if mode == LockExclusive || mode == TryLockExclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	if mode == TryLockShared || mode == TryLockExclusive {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	err := windows.LockFileEx(h, flags, 0, ^uint32(0), ^uint32(0), &at)
	if err == windows.ERROR_LOCK_VIOLATION || err == windows.ERROR_IO_PENDING {
		return IoError{WouldBlock, path}
	}
	return ioFailure(err, path)
}

// isJunction tells a folder that stands for another one, which Go lists as an irregular file.
func isJunction(dir string, e os.DirEntry) bool {
	if e.Type()&os.ModeIrregular == 0 {
		return false
	}
	st, err := statDisk(dir+`\`+e.Name(), false)
	return err == nil && st.Kind == KindSymlink
}

func hiddenEntry(e os.DirEntry) bool {
	if strings.HasPrefix(e.Name(), ".") {
		return true
	}
	info, err := e.Info()
	if err != nil {
		return false
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && data.FileAttributes&windows.FILE_ATTRIBUTE_HIDDEN != 0
}

// ExeSuffix ends the name of a program file.
const ExeSuffix = ".exe"
