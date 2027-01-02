package rt

import (
	"cmp"
	"container/heap"
	"sync"
)

// ChannelClosed is the failure of receiving from a closed and empty Channel.
type ChannelClosed struct{}

func (ChannelClosed) Error() string { return "channel closed" }

// TryRecvError says why there was nothing to take.
type TryRecvError int

const (
	ChannelEmpty TryRecvError = iota
	ChannelDone
)

func (e TryRecvError) Error() string {
	if e == ChannelDone {
		return "channel closed"
	}
	return "channel empty"
}

// Channel is a queue between goroutines. Unlike a Go channel it can grow without limit and be closed
// while others still send.
type Channel[T any] struct {
	mu     sync.Mutex
	change *sync.Cond
	items  []T
	limit  int
	closed bool
}

// NewChannel makes a queue for at most limit items, or for any number when limit is 0.
func NewChannel[T any](limit int) *Channel[T] {
	c := &Channel[T]{limit: limit}
	c.change = sync.NewCond(&c.mu)
	return c
}

// Send waits for room and queues item. It reports false when the channel is closed.
func (c *Channel[T]) Send(item T) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	for !c.closed && c.limit > 0 && len(c.items) >= c.limit {
		c.change.Wait()
	}
	if c.closed {
		return false
	}
	c.items = append(c.items, item)
	c.change.Broadcast()
	return true
}

// take removes the first item. The caller holds the lock and knows there is one.
func (c *Channel[T]) take() T {
	item := c.items[0]
	var zero T
	c.items[0] = zero
	c.items = c.items[1:]
	c.change.Broadcast()
	return item
}

// Recv waits for the next item. It fails once the channel is closed and empty.
func (c *Channel[T]) Recv() (T, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for len(c.items) == 0 {
		if c.closed {
			var zero T
			return zero, ChannelClosed{}
		}
		c.change.Wait()
	}
	return c.take(), nil
}

// TryRecv takes the next item if there is one now.
func (c *Channel[T]) TryRecv() Result[T, error] {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case len(c.items) > 0:
		return Result[T, error]{Value: c.take()}
	case c.closed:
		return Result[T, error]{Err: ChannelDone}
	}
	return Result[T, error]{Err: ChannelEmpty}
}

// Close refuses new items. Queued ones can still be received.
func (c *Channel[T]) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.change.Broadcast()
}

// Release closes the channel and drops what is queued.
func (c *Channel[T]) Release() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	c.items = nil
	c.change.Broadcast()
}

type heapItems[T cmp.Ordered] []T

func (h heapItems[T]) Len() int           { return len(h) }
func (h heapItems[T]) Less(i, j int) bool { return h[i] > h[j] }
func (h heapItems[T]) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *heapItems[T]) Push(x any)        { *h = append(*h, x.(T)) }
func (h *heapItems[T]) Pop() any {
	last := len(*h) - 1
	x := (*h)[last]
	*h = (*h)[:last]
	return x
}

// Heap gives back its greatest item first.
type Heap[T cmp.Ordered] struct{ items heapItems[T] }

func (h *Heap[T]) Push(x T) { heap.Push(&h.items, x) }

// Pop removes the greatest item, or returns nil when there is none.
func (h *Heap[T]) Pop() *T {
	if len(h.items) == 0 {
		return nil
	}
	return new(heap.Pop(&h.items).(T))
}
