package sys

import (
	"math"
	"slices"
	"sync"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// memFs is a volume held in memory, for tests. Every call is safe from several goroutines.
type memFs struct {
	mu    sync.Mutex
	tree  *memTree
	open  []*File
	clock int64
}

// NewMemFs is an empty file system in memory.
func NewMemFs() Fs { return Fs{&memFs{tree: newMemTree()}} }

func (m *memFs) lock() func() {
	m.mu.Lock()
	return m.mu.Unlock
}

func (m *memFs) statOf(n *memNode) Stat {
	return Stat{Kind: n.kind, Len: len(n.data) + len(n.target), Modified: rt.Timestamp{Ns: n.modified}, Inode: n.id, Nlink: m.tree.names(n)}
}

func (m *memFs) Read(path string) ([]byte, error) {
	defer m.lock()()
	n, err := m.tree.file(path)
	if err != nil {
		return nil, err
	}
	return slices.Clone(n.data), nil
}

func (m *memFs) Write(path string, data []byte) error {
	defer m.lock()()
	return m.tree.write(path, data)
}

func (m *memFs) Stat(path string) (Stat, error) {
	defer m.lock()()
	n, _, err := m.tree.stat(path)
	if err != nil {
		return Stat{}, err
	}
	return m.statOf(n), nil
}

func (m *memFs) StatFollow(path string) (Stat, error) {
	defer m.lock()()
	p, err := m.tree.walk(path, follow)
	if err != nil {
		return Stat{}, err
	}
	n, _, err := m.tree.stat(p)
	if err != nil {
		return Stat{}, err
	}
	return m.statOf(n), nil
}

func (m *memFs) Exists(path string) (bool, error) {
	defer m.lock()()
	return m.tree.exists(path)
}

func (m *memFs) List(dir string) ([]DirEntry, error) {
	defer m.lock()()
	return m.tree.list(dir)
}

func (m *memFs) CreateDirMode(path string, _ uint32) error {
	defer m.lock()()
	return m.tree.createDir(path)
}

func (m *memFs) MakeDirAll(path string) error {
	defer m.lock()()
	return m.tree.makeDirAll(path)
}

func (m *memFs) Remove(path string) error {
	defer m.lock()()
	return m.tree.remove(path)
}

func (m *memFs) RemoveTree(path string) error {
	defer m.lock()()
	return m.tree.removeTree(path)
}

func (m *memFs) Rename(from, to string) error {
	defer m.lock()()
	for _, p := range []string{from, to} {
		if err := checkPath(p); err != nil {
			return err
		}
		if dotLeaf(p) {
			return IoError{Invalid, p}
		}
	}
	f, err := m.tree.walk(from, keepLink)
	if err != nil {
		return err
	}
	t, err := m.tree.walk(to, keepLink)
	if err != nil {
		return err
	}
	if n := m.tree.nodes[f]; f != t && n != nil && n.kind != KindDir && n == m.tree.nodes[t] {
		return nil
	}
	return m.tree.rename(from, to)
}

func (m *memFs) Link(from, to string) error {
	defer m.lock()()
	return m.tree.link(from, to)
}

func (m *memFs) Symlink(target, link string) error {
	defer m.lock()()
	return m.tree.symlink(target, link)
}

func (m *memFs) ReadLink(path string) (string, error) {
	defer m.lock()()
	return m.tree.readLink(path)
}

func (m *memFs) Resolve(path string) (string, error) {
	defer m.lock()()
	return m.tree.resolve(path)
}

func (m *memFs) SetTimes(path string, _, modified FileTime) error {
	defer m.lock()()
	p, err := m.tree.walk(path, follow)
	if err != nil {
		return err
	}
	n := m.tree.nodes[p]
	if n == nil || n.kind == KindSymlink {
		return IoError{NotFound, path}
	}
	switch {
	case modified.now:
		if m.clock < math.MaxInt64 {
			m.clock++
		}
		n.modified = m.clock
	case modified.set != nil:
		n.modified = modified.set.Ns
	}
	return nil
}

func (m *memFs) CopyFileWith(from, to string, options CopyOptions) (int, error) {
	defer m.lock()()
	for _, p := range []string{from, to} {
		if err := checkPath(p); err != nil {
			return 0, err
		}
		if trailingSlash(p) {
			n, _, err := m.tree.stat(p)
			if err != nil {
				return 0, err
			}
			return 0, IoError{notAFile(n.kind, NotDir), p}
		}
	}
	src, _, err := m.tree.stat(from)
	if err != nil {
		return 0, err
	}
	if src.kind != KindFile {
		return 0, IoError{notAFile(src.kind, Invalid), from}
	}
	dst, _, err := m.tree.stat(to)
	if e, ok := err.(IoError); ok && e.Kind != NotFound {
		return 0, err
	}
	if err == nil {
		switch {
		case options.Overwrite == FailIfExists:
			return 0, IoError{Exists, to}
		case dst.kind != KindFile:
			return 0, IoError{notAFile(dst.kind, Invalid), to}
		}
	}
	a, err := m.tree.resolve(from)
	if err != nil {
		return 0, err
	}
	b, err := m.tree.resolve(to)
	if err != nil {
		return 0, err
	}
	if src == dst || a == b {
		return 0, IoError{Invalid, to}
	}
	return len(src.data), m.tree.write(to, src.data)
}

func notAFile(kind FileKind, other IoKind) IoKind {
	if kind == KindDir {
		return IsDir
	}
	return other
}

func (m *memFs) OpenMode(path string, how OpenHow, _ uint32) (*File, error) {
	defer m.lock()()
	n, p, err := m.tree.open(path, how)
	if err != nil {
		return nil, err
	}
	f := &File{path: p, node: n, how: how}
	m.open = append(m.open, f)
	return f, nil
}

func (m *memFs) held(f *File) error {
	if !slices.Contains(m.open, f) {
		return IoError{Invalid, f.path}
	}
	return nil
}

func (m *memFs) Close(f *File) error {
	defer m.lock()()
	if err := m.held(f); err != nil {
		return err
	}
	m.open = slices.DeleteFunc(m.open, func(o *File) bool { return o == f })
	return nil
}

func (m *memFs) ReadSomeMax(f *File, into *[]byte, limit int) (int, error) {
	defer m.lock()()
	if err := m.held(f); err != nil {
		return 0, err
	}
	if f.node.kind == KindDir {
		return 0, IoError{IsDir, f.path}
	}
	if !f.how.reads() {
		return 0, IoError{Invalid, f.path}
	}
	rest := f.node.data[min(f.pos, len(f.node.data)):]
	rest = rest[:min(limit, len(rest))]
	*into = append(*into, rest...)
	f.pos += len(rest)
	return len(rest), nil
}

func (m *memFs) WriteAll(f *File, data []byte) error {
	defer m.lock()()
	if err := m.held(f); err != nil {
		return err
	}
	if f.node.kind == KindDir {
		return IoError{IsDir, f.path}
	}
	if !f.how.writes() {
		return IoError{Invalid, f.path}
	}
	if len(data) == 0 {
		return nil
	}
	at := f.pos
	if f.how == OpenAppend {
		at = len(f.node.data)
	}
	end := at + len(data)
	if end > len(f.node.data) {
		f.node.data = append(f.node.data, make([]byte, end-len(f.node.data))...)
	}
	copy(f.node.data[at:], data)
	f.pos = end
	return nil
}

func (m *memFs) Sync(f *File, _ SyncMode) error {
	defer m.lock()()
	return m.held(f)
}

func (m *memFs) StatFd(f *File) (Stat, error) {
	defer m.lock()()
	if err := m.held(f); err != nil {
		return Stat{}, err
	}
	return m.statOf(f.node), nil
}

// Lock never waits: nobody else could release the lock of a test, so a clash fails at once.
func (m *memFs) Lock(f *File, mode LockMode) error {
	defer m.lock()()
	if err := m.held(f); err != nil {
		return err
	}
	want := memFree
	switch mode {
	case LockShared, TryLockShared:
		want = memShared
	case LockExclusive, TryLockExclusive:
		want = memExclusive
	}
	for _, o := range m.open {
		if want != memFree && o != f && o.node == f.node && (o.locked == memExclusive || o.locked == memShared && want == memExclusive) {
			return IoError{WouldBlock, f.path}
		}
	}
	f.locked = want
	return nil
}

func (m *memFs) TempSeed(string) (int32, int) { return 0, 0 }

// WriteAtomic is Write: nobody sees a file of a memFs half written.
func (m *memFs) WriteAtomic(path string, data []byte) error { return m.Write(path, data) }

// memLock is the lock an open File holds on its node.
type memLock int

const (
	memFree memLock = iota
	memShared
	memExclusive
)

func (m *memFs) ReadAt(f *File, at, limit int, into *[]byte) (int, error) {
	defer m.lock()()
	if err := m.held(f); err != nil {
		return 0, err
	}
	if f.node.kind == KindDir {
		return 0, IoError{IsDir, f.path}
	}
	if !f.how.reads() {
		return 0, IoError{Invalid, f.path}
	}
	rest := f.node.data[min(at, len(f.node.data)):]
	rest = rest[:min(limit, len(rest))]
	*into = append(*into, rest...)
	return len(rest), nil
}
