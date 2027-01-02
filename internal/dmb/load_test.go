package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Load_LoadForgetsCommandsThatEndedAndKeepsLivingOnes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	dir := "/load"
	held, err := loadEnter(h, dir, 32, loadNormal, 99, "build")
	if err != nil {
		t.Fatal(err)
	}
	{
		func() {
			defer func() {
				loadRelease(h, held)
			}()
			if held.Entry.Cores != 28 {
				t.Fatal("assert failed: held.Entry.Cores != 28")
			}
			if err := h.Fs.Write(nativeJoin(dir, "dead.lock"), []byte{}); err != nil {
				t.Fatal(err)
			}
			if err := h.Fs.Write(nativeJoin(dir, "dead.json"), []byte{}); err != nil {
				t.Fatal(err)
			}
			list, err := loadEntries(h, dir)
			if err != nil {
				t.Fatal(err)
			}
			if !(len(list) == 1 && list[0].Who == "build" && !list[0].Running) {
				t.Fatal("assert failed: !(len(list) == 1 && list[0].Who == \"build\" && !list[0].Running)")
			}
			v, err := h.Fs.Exists(nativeJoin(dir, "dead.json"))
			if err != nil {
				t.Fatal(err)
			}
			if v {
				t.Fatal("assert failed: v")
			}
			v2, err := loadTryStart(h, &held, 32, 1.0)
			if err != nil {
				t.Fatal(err)
			}
			if !v2 {
				t.Fatal("assert failed: !v2")
			}
			second, err := loadEnter(h, dir, 32, loadAlone, 1, "measure")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				loadRelease(h, second)
			}()
			if second.Entry.Cores != 32 {
				t.Fatal("assert failed: second.Entry.Cores != 32")
			}
			v3, err := loadTryStart(h, &second, 32, 0.0)
			if err != nil {
				t.Fatal(err)
			}
			if v3 {
				t.Fatal("assert failed: v3")
			}
		}()
	}
	v, err := loadEntries(h, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
}
