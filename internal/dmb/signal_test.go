package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Signal_StudioReceivesInterruptsAndReleasesItsSignalWatcher(t *testing.T) {
	h := &Host{}
	h.Signals = sys.TestSignals()
	{
		func() {
			watch, err := studioSignals(h)
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				studioSignalClose(h, watch)
			}()
			if !h.Signals.Watching(sys.SigInt) {
				t.Fatal("assert failed: !h.Signals.Watching(sys.SigInt)")
			}
			if h.Signals.Watching(sys.SigTerm) != (sys.Target() != sys.Windows) {
				t.Fatal("assert failed: h.Signals.Watching(sys.SigTerm) != (sys.Target() != sys.Windows)")
			}
			h.Signals.Inject(sys.SigInt)
			v, err := h.Signals.Wait(watch, new(1000000))
			if err != nil {
				t.Fatal(err)
			}
			if v == nil {
				t.Fatal("assert failed: v == nil")
			}
			v2, err := h.Signals.TryRecv(watch)
			if err != nil {
				t.Fatal(err)
			}
			if v2 != nil {
				t.Fatal("assert failed: (v2 != nil)")
			}
		}()
	}
	if h.Signals.OpenCount() != 0 {
		t.Fatal("assert failed: h.Signals.OpenCount() != 0")
	}
}

func Test_Signal_OnlyAWatchedForegroundRunConsumesCancellation(t *testing.T) {
	h := &Host{}
	h.Signals = sys.TestSignals()
	h.Stdio = sys.NullStdio()
	var watches []*sys.Watcher
	defer func() {
		rt.Each(watches, func(watch *sys.Watcher) { studioSignalClose(h, watch) })
	}()
	if err := runInterrupted(h, watches, "worker"); err != nil {
		t.Fatal(err)
	}
	v, err := studioSignals(h)
	if err != nil {
		t.Fatal(err)
	}
	watches = append(watches, v)
	if err := runInterrupted(h, watches, "foreground"); err != nil {
		t.Fatal(err)
	}
	h.Signals.Inject(sys.SigInt)
	interrupted := rt.TryUnit(runInterrupted(h, watches, "foreground"))
	if interrupted.Err == nil {
		t.Fatal("assert failed: interrupted.Err == nil")
	}
	if err := runInterrupted(h, watches, "foreground"); err != nil {
		t.Fatal(err)
	}
}
