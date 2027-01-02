package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GateGuard_GuardChecksDirectKeysFirstAndDescendsIntoNestedToolArguments(t *testing.T) {
	v, err := jsonx.Parse(`{"input":{"path":"b"},"TargetFile":"a"}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(guardTarget(v), new("a")) {
		t.Fatal("assert failed: !rt.Equal(guardTarget(v), new(\"a\"))")
	}
	v2, err := jsonx.Parse(`{"tool_input":{"arguments":{"Path":"../a"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(guardTarget(v2), new("../a")) {
		t.Fatal("assert failed: !rt.Equal(guardTarget(v2), new(\"../a\"))")
	}
	v3, err := jsonx.Parse(`{"input":{"path":42}}`)
	if err != nil {
		t.Fatal(err)
	}
	if guardTarget(v3) != nil {
		t.Fatal("assert failed: guardTarget(v3) != nil")
	}
}

func Test_GateGuard_WriteGuardResolvesPathsIncludingMissingFilesAndDanglingLinks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/other/new", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	v, err := inside(h, "/repo/new", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	v2, err := inside(h, "/repo/link", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	v3, err := inside(h, "/repo/missing/../../other/file", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
	v4, err := inside(h, "/repo-shadow/file", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
}
