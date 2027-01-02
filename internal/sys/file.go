package sys

import (
	"net"
	"os"
	"sync"
)

// File is an open file or socket. Exactly one of disk, node, conn and listener is set.
type File struct {
	path   string
	how    OpenHow
	number int32

	disk *os.File

	node   *memNode
	pos    int
	locked memLock

	conn     net.Conn
	listener *net.TCPListener
	polling  bool
	// writing reports the end of a write that SendFrom handed over.
	writing chan error
}

// openFiles finds a File again by the number that stood for it in a record.
var openFiles = struct {
	sync.Mutex
	byNumber map[int32]*File
	next     int32
}{byNumber: map[int32]*File{}, next: 3}

func register(f *File) *File {
	openFiles.Lock()
	defer openFiles.Unlock()
	f.number = openFiles.next
	openFiles.next++
	openFiles.byNumber[f.number] = f
	return f
}

// forget drops f from the open files and reports whether it was there.
func forget(f *File) bool {
	openFiles.Lock()
	defer openFiles.Unlock()
	if f == nil || openFiles.byNumber[f.number] != f {
		return false
	}
	delete(openFiles.byNumber, f.number)
	return true
}

// Number stands for f where only a number can be kept. It is not the handle of the operating system.
func (f *File) Number() int32 { return f.number }

// FileNumber is the open File that number stands for. Any other number gives a File on which every call fails.
func FileNumber(number int32) *File {
	openFiles.Lock()
	defer openFiles.Unlock()
	if f := openFiles.byNumber[number]; f != nil {
		return f
	}
	return &File{number: number}
}
