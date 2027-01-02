package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Main_TheComparatorDetectsExitStdoutAndStderrMismatchesSeparately(t *testing.T) {
	ok := Ran{Status: 0, Out: "ok", Err: ""}
	if err := same("identical", ok, ok); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(same("exit", Ran{Status: 1, Out: "ok", Err: ""}, ok)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(same(\"exit\", Ran{Status: 1, Out: \"ok\", Err: \"\"}, ok)).Err == nil")
	}
	if rt.TryUnit(same("stdout", Ran{Status: 0, Out: "bad", Err: ""}, ok)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(same(\"stdout\", Ran{Status: 0, Out: \"bad\", Err: \"\"}, ok)).Err == nil")
	}
	if rt.TryUnit(same("stderr", Ran{Status: 0, Out: "ok", Err: "bad"}, ok)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(same(\"stderr\", Ran{Status: 0, Out: \"ok\", Err: \"bad\"}, ok)).Err == nil")
	}
}
