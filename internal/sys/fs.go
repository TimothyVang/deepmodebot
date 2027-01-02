package sys

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// volume is what a file system must provide. diskFs is the real one, memFs the one tests use.
type volume interface {
	Read(path string) ([]byte, error)
	Write(path string, data []byte) error
	WriteAtomic(path string, data []byte) error
	// Stat describes path itself, StatFollow what a link at its end points to.
	Stat(path string) (Stat, error)
	StatFollow(path string) (Stat, error)
	StatFd(f *File) (Stat, error)
	Exists(path string) (bool, error)
	List(dir string) ([]DirEntry, error)
	CreateDirMode(path string, mode uint32) error
	MakeDirAll(path string) error
	Remove(path string) error
	RemoveTree(path string) error
	Rename(from, to string) error
	Link(from, to string) error
	Symlink(target, link string) error
	ReadLink(path string) (string, error)
	Resolve(path string) (string, error)
	SetTimes(path string, accessed, modified FileTime) error
	CopyFileWith(from, to string, options CopyOptions) (int, error)
	OpenMode(path string, how OpenHow, mode uint32) (*File, error)
	Close(f *File) error
	ReadSomeMax(f *File, into *[]byte, limit int) (int, error)
	// ReadAt appends up to limit bytes from offset at and leaves the position of f alone. Fewer means the end.
	ReadAt(f *File, at, limit int, into *[]byte) (int, error)
	WriteAll(f *File, data []byte) error
	Sync(f *File, mode SyncMode) error
	Lock(f *File, mode LockMode) error
	TempSeed(leaf string) (int32, int)
}

// Fs is a file system. Every error it returns is an IoError, or a Malformed for text that is not UTF-8.
type Fs struct{ volume }

const readSpare = 4096

func (fs Fs) Lstat(path string) (Stat, error) { return fs.Stat(path) }

func (fs Fs) ReadText(path string) (string, error) {
	data, err := fs.Read(path)
	if err != nil {
		return "", err
	}
	return rt.Text(data)
}

func (fs Fs) WriteText(path, text string) error { return fs.Write(path, []byte(text)) }

func (fs Fs) CreateDir(path string) error { return fs.CreateDirMode(path, 0o777) }

func (fs Fs) CopyFile(from, to string) (int, error) { return fs.CopyFileWith(from, to, CopyOptions{}) }

func (fs Fs) Open(path string, how OpenHow) (*File, error) { return fs.OpenMode(path, how, 0o644) }

func (fs Fs) ReadSome(f *File, into *[]byte) (int, error) { return fs.ReadSomeMax(f, into, readSpare) }

// ReadRegularBounded reads a regular file of at most limit bytes. A longer one fails with Invalid.
func (fs Fs) ReadRegularBounded(path string, limit int) ([]byte, error) {
	return fs.readBounded(path, OpenReadNonBlock, limit)
}

// ReadRegularBoundedNofollow is ReadRegularBounded that refuses a link at the end of path.
func (fs Fs) ReadRegularBoundedNofollow(path string, limit int) ([]byte, error) {
	return fs.readBounded(path, OpenReadNonBlockNoFollow, limit)
}

func (fs Fs) readBounded(path string, how OpenHow, limit int) ([]byte, error) {
	f, err := fs.Open(path, how)
	if err != nil {
		return nil, err
	}
	defer fs.Close(f)
	st, err := fs.StatFd(f)
	if err != nil {
		return nil, err
	}
	if st.Kind != KindFile || st.Len > limit {
		return nil, IoError{Invalid, path}
	}
	var data []byte
	for {
		n, err := fs.ReadSomeMax(f, &data, max(readSpare, st.Len-len(data)+1))
		if err != nil {
			return nil, err
		}
		if len(data) > limit {
			return nil, IoError{Invalid, path}
		}
		if n == 0 {
			return data, nil
		}
	}
}

// Size gives the length of an open file in bytes.
func (fs Fs) Size(f *File) (int, error) {
	st, err := fs.StatFd(f)
	return st.Len, err
}
