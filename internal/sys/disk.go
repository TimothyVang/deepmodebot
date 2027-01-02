package sys

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// diskFs is the file system of the computer.
type diskFs struct{}

func SystemFs() Fs { return Fs{diskFs{}} }

func (d diskFs) Read(path string) ([]byte, error) {
	f, err := d.OpenMode(path, OpenRead, 0)
	if err != nil {
		return nil, err
	}
	defer d.Close(f)
	st, err := f.disk.Stat()
	if err != nil {
		return nil, ioError(err, path)
	}
	if st.IsDir() {
		return nil, IoError{IsDir, path}
	}
	data := make([]byte, 0, st.Size()+1)
	for {
		if len(data) == cap(data) {
			data = append(data, 0)[:len(data)]
		}
		n, err := f.disk.Read(data[len(data):cap(data)])
		data = data[:len(data)+n]
		if err == io.EOF {
			return data, nil
		}
		if err != nil {
			return nil, ioError(err, path)
		}
	}
}

func (d diskFs) Write(path string, data []byte) error { return d.WriteAtomic(path, data) }

// WriteAtomic writes a file beside path and renames it over path, so a reader sees all of the old or all
// of the new content.
func (d diskFs) WriteAtomic(path string, data []byte) error {
	if err := checkPath(path); err != nil {
		return err
	}
	target := path
	mode := uint32(0o644)
	if st, err := d.Stat(path); err == nil {
		if st.Kind == KindDir {
			return IoError{IsDir, path}
		}
		if st.Kind == KindFile {
			mode = uint32(st.Mode & 0o777)
		}
	}
	pid, seed := d.TempSeed(path)
	for try := range 16 {
		staged := target + "." + strconv.Itoa(int(pid)) + "." + strconv.FormatUint(uint64(seed)+uint64(try), 16) + ".tmp"
		f, err := d.OpenMode(staged, OpenCreateNew, mode)
		if e, ok := err.(IoError); ok {
			if e.Kind == Exists {
				continue
			}
			return IoError{e.Kind, path}
		}
		_, err = f.disk.Write(data)
		if err == nil {
			err = f.disk.Sync()
		}
		if closing := f.disk.Close(); err == nil {
			err = closing
		}
		forget(f)
		if err == nil {
			err = renameDisk(staged, target)
		}
		if err != nil {
			os.Remove(staged)
		}
		return ioFailure(err, path)
	}
	return IoError{Exists, path}
}

func (diskFs) Stat(path string) (Stat, error) {
	if err := checkPath(path); err != nil {
		return Stat{}, err
	}
	return statDisk(path, trailingSlash(path))
}

func (diskFs) StatFollow(path string) (Stat, error) {
	if err := checkPath(path); err != nil {
		return Stat{}, err
	}
	return statDisk(path, true)
}

func (d diskFs) Exists(path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	return existsDisk(path)
}

func (diskFs) List(dir string) ([]DirEntry, error) {
	if err := checkPath(dir); err != nil {
		return nil, err
	}
	st, err := statDisk(dir, true)
	if err != nil {
		return nil, err
	}
	if st.Kind != KindDir {
		return nil, IoError{NotDir, dir}
	}
	f, err := os.Open(dir)
	if err != nil {
		return nil, ioError(err, dir)
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return nil, ioError(err, dir)
	}
	out := make([]DirEntry, 0, len(entries))
	for _, e := range entries {
		kind := KindOther
		switch t := e.Type(); {
		case t.IsRegular():
			kind = KindFile
		case t.IsDir():
			kind = KindDir
		case t&os.ModeSymlink != 0 || isJunction(dir, e):
			kind = KindSymlink
		}
		out = append(out, DirEntry{Name: rt.Lossy([]byte(e.Name())), Kind: kind, Hidden: hiddenEntry(e)})
	}
	return out, nil
}

func (diskFs) CreateDirMode(path string, mode uint32) error {
	if err := checkPath(path); err != nil {
		return err
	}
	return ioFailure(os.Mkdir(path, os.FileMode(mode)), path)
}

func (d diskFs) MakeDirAll(path string) error {
	if path == "" {
		return IoError{Invalid, path}
	}
	if err := checkPath(path); err != nil {
		return err
	}
	var missing []string
	for p := filepath.Clean(path); ; {
		st, err := statDisk(p, false)
		if err == nil {
			if st.Kind != KindDir && st.Kind != KindSymlink && st.Mode != 0o20666 {
				return IoError{Exists, path}
			}
			break
		}
		if e, ok := err.(IoError); !ok || e.Kind != NotFound && e.Kind != NotDir {
			return IoError{err.(IoError).Kind, path}
		}
		missing = append(missing, p)
		parent := filepath.Dir(p)
		if parent == p {
			break
		}
		p = parent
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o777); err != nil && !errors.Is(err, os.ErrExist) {
			return ioError(err, path)
		}
	}
	return nil
}

func (diskFs) Remove(path string) error {
	if err := checkPath(path); err != nil {
		return err
	}
	return removeDisk(path)
}

func (d diskFs) RemoveTree(path string) error {
	if err := checkPath(path); err != nil {
		return err
	}
	return ioFailure(os.RemoveAll(path), path)
}

func (diskFs) Rename(from, to string) error {
	for _, p := range []string{from, to} {
		if err := checkPath(p); err != nil {
			return err
		}
	}
	return ioFailure(renameDisk(from, to), from)
}

func (diskFs) Link(from, to string) error {
	for _, p := range []string{from, to} {
		if err := checkPath(p); err != nil {
			return err
		}
	}
	return ioFailure(os.Link(from, to), to)
}

func (diskFs) Symlink(target, link string) error {
	if target == "" {
		return IoError{NotFound, link}
	}
	if err := checkPath(link); err != nil {
		return err
	}
	return ioFailure(symlinkDisk(target, link), link)
}

func (d diskFs) ReadLink(path string) (string, error) {
	st, err := d.Stat(path)
	if err != nil {
		return "", err
	}
	if st.Kind != KindSymlink {
		return "", IoError{Invalid, path}
	}
	target, err := os.Readlink(path)
	return target, ioFailure(err, path)
}

// Resolve follows every link in path. Parts that do not exist are kept as written.
func (d diskFs) Resolve(path string) (string, error) {
	if err := checkPath(path); err != nil {
		return "", err
	}
	base, err := os.Getwd()
	if err != nil {
		return "", ioError(err, path)
	}
	walk := rt.StartResolve(rt.HostFlavor(), base, path)
	missing := false
	for {
		next := walk.Next()
		if next == nil {
			break
		}
		at := *next
		if missing {
			continue
		}
		st, err := statDisk(at, false)
		if err != nil {
			if e := err.(IoError); e.Kind != NotFound && e.Kind != NotDir {
				return "", IoError{e.Kind, path}
			}
			missing = true
			continue
		}
		if st.Kind != KindSymlink {
			continue
		}
		target, err := os.Readlink(at)
		if err != nil {
			return "", ioError(err, path)
		}
		if !walk.Link(target) {
			return "", ErrnoError(eloop, path)
		}
	}
	found := walk.Path()
	if trailingSlash(path) {
		if st, err := statDisk(found, true); err == nil && st.Kind != KindDir {
			return "", IoError{NotDir, path}
		}
	}
	return found, nil
}

func (diskFs) SetTimes(path string, accessed, modified FileTime) error {
	if err := checkPath(path); err != nil {
		return err
	}
	at := func(t FileTime) time.Time {
		switch {
		case t.now:
			return time.Now()
		case t.set != nil:
			return time.Unix(0, t.set.Ns)
		}
		return time.Time{}
	}
	return ioFailure(os.Chtimes(path, at(accessed), at(modified)), path)
}

func (d diskFs) CopyFileWith(from, to string, options CopyOptions) (int, error) {
	src, err := d.StatFollow(from)
	if err != nil {
		return 0, err
	}
	if src.Kind != KindFile {
		return 0, IoError{notAFile(src.Kind, Invalid), from}
	}
	if err := checkPath(to); err != nil {
		return 0, err
	}
	how := OpenTruncate
	if options.Overwrite == FailIfExists {
		how = OpenCreateNew
		if _, err := d.Stat(to); err == nil {
			return 0, IoError{Exists, to}
		}
	} else if dst, err := d.StatFollow(to); err == nil {
		switch {
		case dst.Kind != KindFile:
			return 0, IoError{notAFile(dst.Kind, Invalid), to}
		case dst.Inode == src.Inode && dst.InodeHi == src.InodeHi && dst.Dev == src.Dev:
			return 0, IoError{Invalid, to}
		}
	}
	in, err := d.OpenMode(from, OpenRead, 0)
	if err != nil {
		return 0, err
	}
	defer d.Close(in)
	out, err := d.OpenMode(to, how, uint32(src.Mode&0o777))
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out.disk, in.disk)
	if err == nil {
		err = out.disk.Chmod(os.FileMode(src.Mode & 0o777))
	}
	if closing := out.disk.Close(); err == nil {
		err = closing
	}
	forget(out)
	return int(n), ioFailure(err, to)
}

func (diskFs) OpenMode(path string, how OpenHow, mode uint32) (*File, error) {
	if err := checkPath(path); err != nil {
		return nil, err
	}
	disk, err := openDisk(path, how, uint32(mode))
	if err != nil {
		return nil, err
	}
	return register(&File{path: path, how: how, disk: disk}), nil
}

// onDisk reports a closed or unknown File as Invalid.
func onDisk(f *File) error {
	if f == nil || f.disk == nil {
		return ErrnoError(ebadf, "")
	}
	return nil
}

func (diskFs) Close(f *File) error {
	if err := onDisk(f); err != nil {
		return err
	}
	forget(f)
	return ioFailure(f.disk.Close(), f.path)
}

func (diskFs) ReadSomeMax(f *File, into *[]byte, limit int) (int, error) {
	if err := onDisk(f); err != nil {
		return 0, err
	}
	at := len(*into)
	*into = append(*into, make([]byte, min(limit, 1<<20))...)
	n, err := f.disk.Read((*into)[at:])
	*into = (*into)[:at+max(n, 0)]
	if err == io.EOF {
		err = nil
	}
	return max(n, 0), ioFailure(err, f.path)
}

func (diskFs) WriteAll(f *File, data []byte) error {
	if err := onDisk(f); err != nil {
		return err
	}
	_, err := f.disk.Write(data)
	return ioFailure(err, f.path)
}

func (diskFs) Sync(f *File, _ SyncMode) error {
	if err := onDisk(f); err != nil {
		return err
	}
	return ioFailure(f.disk.Sync(), f.path)
}

func (diskFs) StatFd(f *File) (Stat, error) {
	if err := onDisk(f); err != nil {
		return Stat{}, err
	}
	return statHandle(f.disk, f.path)
}

func (diskFs) Lock(f *File, mode LockMode) error {
	if err := onDisk(f); err != nil {
		return err
	}
	return lockDisk(f.disk, mode, f.path)
}

// TempSeed is this process and a random number, which together make a file name nobody else picks.
func (diskFs) TempSeed(string) (int32, int) {
	var b [8]byte
	rand.Read(b[:])
	return int32(os.Getpid()), int(binary.LittleEndian.Uint64(b[:]) >> 1)
}

// ioFailure is ioError that keeps nil.
func ioFailure(err error, path string) error {
	if err == nil {
		return nil
	}
	return ioError(err, path)
}

func (diskFs) ReadAt(f *File, at, limit int, into *[]byte) (int, error) {
	if err := onDisk(f); err != nil {
		return 0, err
	}
	start := len(*into)
	*into = append(*into, make([]byte, limit)...)
	n, err := f.disk.ReadAt((*into)[start:], int64(at))
	if err == io.EOF {
		err = nil
	}
	if err != nil {
		n = 0
	}
	*into = (*into)[:start+n]
	return n, ioFailure(err, f.path)
}
