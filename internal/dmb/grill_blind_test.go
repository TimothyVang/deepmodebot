package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GrillBlind_BlindScannerMapsFoldedClaimsAcrossLineBreaksToSourceLines(t *testing.T) {
	rules := grillPatterns()
	leaks := grillLeaks("first\r\nThe tests\u2028pа\u200bssed.\nExit code: 0\n# Thoughts", rules)
	if len(leaks) != 4 {
		t.Fatal("assert failed: len(leaks) != 4")
	}
	if !(leaks[0].Kind == "pass-claim" && leaks[0].Line == 2) {
		t.Fatal("assert failed: !(leaks[0].Kind == \"pass-claim\" && leaks[0].Line == 2)")
	}
	if !(leaks[1].Kind == "exit-code-claim" && leaks[1].Line == 4) {
		t.Fatal("assert failed: !(leaks[1].Kind == \"exit-code-claim\" && leaks[1].Line == 4)")
	}
	if !(leaks[2].Kind == "pass-claim" && leaks[2].Line == 3 && leaks[2].Excerpt == "passed.") {
		t.Fatal("assert failed: !(leaks[2].Kind == \"pass-claim\" && leaks[2].Line == 3 && leaks[2].Excerpt == \"passed.\")")
	}
	if !(leaks[3].Kind == "reasoning-marker" && leaks[3].Line == 5) {
		t.Fatal("assert failed: !(leaks[3].Kind == \"reasoning-marker\" && leaks[3].Line == 5)")
	}
	if rt.TryUnit(grillAssertClean("", "I personally verified the result", "build")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(grillAssertClean(\"\", \"I personally verified the result\", \"build\")).Err == nil")
	}
	if rt.TryUnit(grillAssertClean("", "unit cases", "echo sample")).Err != nil {
		t.Fatal("assert failed: rt.TryUnit(grillAssertClean(\"\", \"unit cases\", \"echo sample\")).Err != nil")
	}
	if rt.TryUnit(grillAssertClean("", "unit cases", "echo tests passed")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(grillAssertClean(\"\", \"unit cases\", \"echo tests passed\")).Err == nil")
	}
}

func Test_GrillBlind_BlindBundleRetainsBytesAndExpandsTheCommandFence(t *testing.T) {
	commands, err := grillCommandList([]string{" build ", "build"}, "$ lint\n$ echo ```")
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 3 {
		t.Fatal("assert failed: len(commands) != 3")
	}
	spec := "check input\r\n"
	diff := "+tests passed"
	info := GrillBlind{
		Base:       "a",
		Head:       "b",
		Commands:   commands,
		SpecSha256: hex.EncodeToString(rt.SHA256([]byte(spec))),
		DiffSha256: hex.EncodeToString(rt.SHA256([]byte(diff))),
		Mode:       "blind",
	}
	text, err := grillBundleText(info, spec, diff)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "-----BEGIN SPEC bytes=13 sha256="+info.SpecSha256+"-----\ncheck input\r\n-----END SPEC") {
		t.Fatal("assert failed: !strings.Contains(text, \"-----BEGIN SPEC bytes=13 sha256=\" + info.SpecSha256 + \"-----\\ncheck input\\r\\n-----END SPEC\")")
	}
	if !strings.Contains(text, "\n````sh\nbuild\nlint\necho ```\n````\n") {
		t.Fatal("assert failed: !strings.Contains(text, \"\\n````sh\\nbuild\\nlint\\necho ```\\n````\\n\")")
	}
	if !strings.Contains(text, "\n+tests passed\n-----END DIFF") {
		t.Fatal("assert failed: !strings.Contains(text, \"\\n+tests passed\\n-----END DIFF\")")
	}
	if rt.Try(grillCommandList([]string{}, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(grillCommandList([]string{}, \"\")).Err == nil")
	}
	if rt.Try(grillCommandList([]string{"a\nb"}, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(grillCommandList([]string{\"a\\nb\"}, \"\")).Err == nil")
	}
}
