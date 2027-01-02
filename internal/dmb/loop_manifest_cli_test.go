package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LoopManifestCLI_LoopManifestEditsValidateBeforeCommittingAndPreserveColonsInCheckCommands(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	path := "/repo/spec.json"
	init, err := loopManifestArgs([]string{"init", path, "--product", "App", "--slice", "a:First:test:one"})
	if err != nil {
		t.Fatal(err)
	}
	data, err := loopManifestSave(h, path, init)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(rulesRows(data, "slices")[0], "check", "") != "test:one" {
		t.Fatal("assert failed: boardDisplay(rulesRows(data, \"slices\")[0], \"check\", \"\") != \"test:one\"")
	}
	if rt.Try(loopManifestSave(h, path, init)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopManifestSave(h, path, init)).Err == nil")
	}
	add, err := loopManifestArgs([]string{"add", path, "--id", "b", "--title", "Two", "--check", "check", "--sprint", "2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loopManifestSave(h, path, add); err != nil {
		t.Fatal(err)
	}
	saved, err := dagRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(loopManifestSave(h, path, add)).Err == nil {
		t.Fatal("assert failed: rt.Try(loopManifestSave(h, path, add)).Err == nil")
	}
	v, err := dagRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if v != saved {
		t.Fatal("assert failed: v != saved")
	}
	update, err := loopManifestArgs([]string{"update", path, "--id", " b ", "--title", "Second", "--sprint", "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	v2, err := loopManifestSave(h, path, update)
	if err != nil {
		t.Fatal(err)
	}
	rows := rulesRows(v2, "slices")
	if !(len(rows) == 2 && boardDisplay(rows[1], "title", "") == "Second") {
		t.Fatal("assert failed: !(len(rows) == 2 && boardDisplay(rows[1], \"title\", \"\") == \"Second\")")
	}
	if loopManifestSprint(rows[1]) != 2 {
		t.Fatal("assert failed: loopManifestSprint(rows[1]) != 2")
	}
	if rt.Try(loopManifestArgs([]string{path, "--sprint", "0"})).Err == nil {
		t.Fatal("assert failed: rt.Try(loopManifestArgs([]string{path, \"--sprint\", \"0\"})).Err == nil")
	}
}
