package rt

import (
	"runtime"
	"sync"
	"sync/atomic"
	"time"
)

// Tasks is how many pieces of work may run at once. With 1 they run in order, which tests rely on.
type Tasks int

// PoolTasks runs as many pieces at once as the machine has processors.
func PoolTasks() Tasks { return Tasks(runtime.GOMAXPROCS(0)) }

func (t Tasks) Width() int { return int(t) }

// ParMap applies f to every item and keeps the order of the items.
func ParMap[T, U any](t Tasks, items []T, f func(T) U) []U {
	return ForN(t, len(items), t.Width(), func(i int) U { return f(items[i]) })
}

// ForN calls f with 0 to n-1, at most limit calls at once, and returns the results in that order.
func ForN[U any](t Tasks, n, limit int, f func(int) U) []U {
	out := make([]U, n)
	if t <= 1 || limit <= 1 || n <= 1 {
		for i := range n {
			out[i] = f(i)
		}
		return out
	}
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, limit) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				out[i] = f(i)
			}
		})
	}
	wg.Wait()
	return out
}

// Each calls f with every item in order.
func Each[T any](items []T, f func(T)) {
	for _, item := range items {
		f(item)
	}
}

// Timeout says that work did not end before its deadline.
type Timeout struct{}

func (Timeout) Error() string { return "timed out" }

// Task is work that runs beside its caller.
type Task[T any] struct{ done chan T }

// Fork starts f beside the caller.
func Fork[T any](f func() T) *Task[T] {
	t := &Task[T]{done: make(chan T, 1)}
	go func() { t.done <- f() }()
	return t
}

// Join waits for the work and returns its result.
func (t *Task[T]) Join() T { return <-t.done }

// Start runs f beside the caller and returns a task that ends with it.
func Start(f func()) *Task[struct{}] {
	return Fork(func() struct{} { f(); return struct{}{} })
}

// WithTimeout runs f and returns its results, or a Timeout when limit passes first. Work that is
// late goes on until its own limits stop it, and its results are dropped.
func WithTimeout[T any](limit time.Duration, f func() (T, error)) (T, error) {
	var zero T
	if limit <= 0 {
		return zero, Timeout{}
	}
	type result struct {
		value T
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, err := f()
		done <- result{v, err}
	}()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timer.C:
		return zero, Timeout{}
	}
}

// ParMap2 is ParMap for an f with two results.
func ParMap2[T, A, B any](tasks Tasks, items []T, f func(T) (A, B)) []Tuple2[A, B] {
	return ParMap(tasks, items, func(item T) Tuple2[A, B] {
		a, b := f(item)
		return Tuple2[A, B]{a, b}
	})
}
