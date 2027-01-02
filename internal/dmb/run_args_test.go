package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RunArgs_RunParserRespectsAliasesRepeatableExtraArgumentsAndPassthrough(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	v, err := parseRunArgs(h, []string{"-h"})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Help {
		t.Fatal("assert failed: !v.Help")
	}
	v2, err := parseRunArgs(h, []string{"--help"})
	if err != nil {
		t.Fatal(err)
	}
	if !v2.Help {
		t.Fatal("assert failed: !v2.Help")
	}
	opts, err := parseRunArgs(h, []string{"-harness= AGY ", "--sandbox", "WORKTREE", "-model", "m", "--root=a=b", "--route", "--force-gates", "--max-attempts", "3", "--extra-arg", "--fast", "--extra-arg=x=y", "--no-stream", "-json", "--dry-run", "--", "--not-a-flag", "fix auth"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Harness == "agy" && opts.SandboxTier == "worktree" && opts.Repo == "a=b" && opts.Model == "m") {
		t.Fatal("assert failed: !(opts.Harness == \"agy\" && opts.SandboxTier == \"worktree\" && opts.Repo == \"a=b\" && opts.Model == \"m\")")
	}
	if !(opts.Route && opts.ForceGates && opts.MaxAttempts == 3) {
		t.Fatal("assert failed: !(opts.Route && opts.ForceGates && opts.MaxAttempts == 3)")
	}
	if !(len(opts.ExtraArgs) == 2 && opts.ExtraArgs[0] == "--fast" && opts.ExtraArgs[1] == "x=y") {
		t.Fatal("assert failed: !(len(opts.ExtraArgs) == 2 && opts.ExtraArgs[0] == \"--fast\" && opts.ExtraArgs[1] == \"x=y\")")
	}
	if !(!opts.Stream && opts.AsJSON && opts.DryRun && opts.Prompt == "--not-a-flag fix auth") {
		t.Fatal("assert failed: !(!opts.Stream && opts.AsJSON && opts.DryRun && opts.Prompt == \"--not-a-flag fix auth\")")
	}
	defaults, err := parseRunArgs(h, []string{"hello"})
	if err != nil {
		t.Fatal(err)
	}
	if !(defaults.Harness == "auto" && defaults.Stream && !defaults.Route && defaults.MaxAttempts == 0) {
		t.Fatal("assert failed: !(defaults.Harness == \"auto\" && defaults.Stream && !defaults.Route && defaults.MaxAttempts == 0)")
	}
}

func Test_RunArgs_RunParserRejectsInvalidOptionsRangesConflictsAndEmptyPrompts(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	if rt.Try(parseRunArgs(h, []string{"--unknown", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--unknown\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--harness", "bogus", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--harness\", \"bogus\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--sandbox", "vm", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--sandbox\", \"vm\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--thread", "abc", "-c", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--thread\", \"abc\", \"-c\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--max-attempts", "0", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--max-attempts\", \"0\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--max-attempts=21", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--max-attempts=21\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--max-attempts=2147483648", "hi"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--max-attempts=2147483648\", \"hi\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--repo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--repo\"})).Err == nil")
	}
	if rt.Try(parseRunArgs(h, []string{"--dry-run"})).Err == nil {
		t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--dry-run\"})).Err == nil")
	}
}

func Test_RunArgs_RunPromptFilePrecedesPositionalTextWithABlankLine(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	{
		h := h.Clone()
		h.Fs = sys.NewMemFs()
		if err := h.Fs.WriteText("task.txt", "  first line\n"); err != nil {
			t.Fatal(err)
		}
		opts, err := parseRunArgs(h, []string{"--prompt-file", "task.txt", "second", "line"})
		if err != nil {
			t.Fatal(err)
		}
		if opts.Prompt != "first line\n\nsecond line" {
			t.Fatal("assert failed: opts.Prompt != \"first line\\n\\nsecond line\"")
		}
		if err := h.Fs.Write("bad.txt", []byte{255}); err != nil {
			t.Fatal(err)
		}
		if rt.Try(parseRunArgs(h, []string{"--prompt-file", "bad.txt"})).Err == nil {
			t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--prompt-file\", \"bad.txt\"})).Err == nil")
		}
		if err := h.Fs.Write("large.txt", rt.Filled[byte](1048577, 65)); err != nil {
			t.Fatal(err)
		}
		if rt.Try(parseRunArgs(h, []string{"--prompt-file", "large.txt"})).Err == nil {
			t.Fatal("assert failed: rt.Try(parseRunArgs(h, []string{\"--prompt-file\", \"large.txt\"})).Err == nil")
		}
	}
}

func Test_RunArgs_RunPromptReportsInvalidAndIncompleteUTF8Offsets(t *testing.T) {
	if promptUTF8Error([]byte{97, 255}) != "invalid utf-8 sequence of 1 bytes from index 1" {
		t.Fatal("assert failed: promptUTF8Error([]byte{97, 255}) != \"invalid utf-8 sequence of 1 bytes from index 1\"")
	}
	if promptUTF8Error([]byte{97, 226, 130, 65}) != "invalid utf-8 sequence of 2 bytes from index 1" {
		t.Fatal("assert failed: promptUTF8Error([]byte{97, 226, 130, 65}) != \"invalid utf-8 sequence of 2 bytes from index 1\"")
	}
	if promptUTF8Error([]byte{97, 226, 130}) != "incomplete utf-8 byte sequence from index 1" {
		t.Fatal("assert failed: promptUTF8Error([]byte{97, 226, 130}) != \"incomplete utf-8 byte sequence from index 1\"")
	}
}
