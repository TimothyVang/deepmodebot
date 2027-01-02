package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func studioSignals(h *Host) (*sys.Watcher, error) {
	signals := []sys.Signal{sys.SigInt}
	if sys.Target() != sys.Windows {
		signals = append(signals, sys.SigTerm)
	}
	v, err := h.Signals.Open(signals)
	if err != nil {
		return nil, err
	}
	return v, nil
}

func studioSignalClose(h *Host, watch *sys.Watcher) {
	_ = h.Signals.Close(watch)
}

// Only the foreground CLI owns a watcher. Workers and evals use the database
// cancellation path and must not replace a listener's signal handler.
func runInterrupted(h *Host, watches []*sys.Watcher, id string) error {
	if len(watches) == 0 {
		return nil
	}
	pending, err := h.Signals.TryRecv(watches[0])
	if err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: "signal poll: " + gateMapError(failure.Kind)}
	}
	if pending != nil {
		h.Stdio.Eprintln("[deepmode] interrupt received; cancelling run " + firstChars(id, 8))
		return DbError{Message: "run cancelled by interrupt"}
	}
	return nil
}
