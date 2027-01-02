package sys

import (
	"os"
	"os/signal"
	"slices"
	"sync"
	"time"
)

// Signals watches for requests to stop.
type Signals interface {
	Open(signals []Signal) (*Watcher, error)
	// TryRecv is the oldest waiting signal, nil when there is none.
	TryRecv(w *Watcher) (*Signal, error)
	// Wait waits at most timeoutNs, or for ever when it is nil.
	Wait(w *Watcher, timeoutNs *int) (*Signal, error)
	Close(w *Watcher) error
	// The rest is for tests.
	Inject(s Signal)
	Watching(s Signal) bool
	OpenCount() int
}

// Watcher receives the signals it was opened for, each at most once until it is read.
type Watcher struct {
	signals []Signal
	pending chan Signal
	system  chan os.Signal
	mu      sync.Mutex
	queued  []Signal
}

func (w *Watcher) raise(s Signal) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if slices.Contains(w.signals, s) && !slices.Contains(w.queued, s) {
		w.queued = append(w.queued, s)
		w.pending <- s
	}
}

func (w *Watcher) took(s Signal) *Signal {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queued = slices.DeleteFunc(w.queued, func(q Signal) bool { return q == s })
	return &s
}

type signals struct {
	live     bool
	mu       sync.Mutex
	watchers []*Watcher
}

func LiveSignals() Signals { return &signals{live: true} }

// TestSignals receives what the test injects.
func TestSignals() Signals { return &signals{} }

func (s *signals) Open(list []Signal) (*Watcher, error) {
	w := &Watcher{signals: slices.Clone(list), pending: make(chan Signal, len(signalNumbers))}
	if s.live {
		w.system = make(chan os.Signal, len(signalNumbers))
		var numbers []os.Signal
		for _, one := range list {
			n, ok := signalNumbers[one]
			if !ok {
				return nil, IoError{OtherKind(enotsup), "signal unsupported on Windows"}
			}
			numbers = append(numbers, n)
		}
		if len(numbers) > 0 {
			signal.Notify(w.system, numbers...)
		}
		go func() {
			for got := range w.system {
				for one, n := range signalNumbers {
					if n == got {
						w.raise(one)
					}
				}
			}
		}()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchers = append(s.watchers, w)
	return w, nil
}

func (s *signals) open(w *Watcher) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(s.watchers, w) {
		return IoError{Invalid, "signal watcher"}
	}
	return nil
}

func (s *signals) TryRecv(w *Watcher) (*Signal, error) {
	if err := s.open(w); err != nil {
		return nil, err
	}
	select {
	case got := <-w.pending:
		return w.took(got), nil
	default:
		return nil, nil
	}
}

func (s *signals) Wait(w *Watcher, timeoutNs *int) (*Signal, error) {
	if !s.live {
		return s.TryRecv(w)
	}
	if err := s.open(w); err != nil {
		return nil, err
	}
	var limit <-chan time.Time
	if timeoutNs != nil {
		limit = time.After(time.Duration(*timeoutNs))
	}
	select {
	case got := <-w.pending:
		return w.took(got), nil
	case <-limit:
		return nil, nil
	}
}

func (s *signals) Close(w *Watcher) error {
	if err := s.open(w); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchers = slices.DeleteFunc(s.watchers, func(o *Watcher) bool { return o == w })
	if w.system != nil {
		signal.Stop(w.system)
		close(w.system)
	}
	return nil
}

func (s *signals) Inject(one Signal) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.watchers {
		w.raise(one)
	}
}

func (s *signals) Watching(one Signal) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.watchers, func(w *Watcher) bool { return slices.Contains(w.signals, one) })
}

func (s *signals) OpenCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.watchers)
}
