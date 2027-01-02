package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactControls_ImpactMaterializationAppliesReferenceOverlaysOnlyToTheCandidate(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	task, err := jsonx.Parse(`{"files":{"src/a":"old","b":"base"},"reference":{"src/a":"new","c":"added"},"oracle":"checks"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"base", "candidate"} {
		path := "/" + kind
		if err := freezeNewDir(h, path); err != nil {
			t.Fatal(err)
		}
		if err := impactMaterialize(h, path, task, kind == "candidate"); err != nil {
			t.Fatal(err)
		}
		if fileExists(h, path+"/oracle/check.mjs") {
			t.Fatal("assert failed: fileExists(h, path + \"/oracle/check.mjs\")")
		}
		if err := impactOracle(h, path, task); err != nil {
			t.Fatal(err)
		}
		var expected string
		if kind == "candidate" {
			expected = "new"
		} else {
			expected = "old"
		}
		v, err := h.Fs.ReadText(path + "/project/src/a")
		if err != nil {
			t.Fatal(err)
		}
		if v != expected {
			t.Fatal("assert failed: v != expected")
		}
		v2, err := h.Fs.ReadText(path + "/project/b")
		if err != nil {
			t.Fatal(err)
		}
		if v2 != "base" {
			t.Fatal("assert failed: v2 != \"base\"")
		}
		v3, err := h.Fs.ReadText(path + "/oracle/check.mjs")
		if err != nil {
			t.Fatal(err)
		}
		if v3 != "checks" {
			t.Fatal("assert failed: v3 != \"checks\"")
		}
		if !(fileExists(h, path+"/project/c") == (kind == "candidate")) {
			t.Fatal("assert failed: !(fileExists(h, path + \"/project/c\") == (kind == \"candidate\"))")
		}
	}
}
