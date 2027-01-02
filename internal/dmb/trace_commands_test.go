package dmb

import (
	"strings"
	"testing"
)

func Test_TraceCommands_TraceCommandsNormalizePythonLaunchersPrefixesPathSeparatorsAndQuoting(t *testing.T) {
	found := traceMatchCommand("python tests/test_x.py", "py -3 tests\\test_x.py")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.Terminal && !found.Masked) {
		t.Fatal("assert failed: !(found.Terminal && !found.Masked)")
	}
	found2 := traceMatchCommand("python 'tests/a b.py'", `cd project && time sudo env A=value "C:\bin\Python3.12.EXE" -I -B ".\tests\a b.py" -v`)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Terminal && !found2.Masked) {
		t.Fatal("assert failed: !(found2.Terminal && !found2.Masked)")
	}
	if found3 := traceMatchCommand("cargo test", "cd project cargo test # ignored || true"); !(found3 != nil && found3.Terminal) {
		t.Fatal("assert failed: !(found3 != nil && found3.Terminal)")
	}
	if traceMatchCommand("cargo test", "cargo te\\\nst") == nil {
		t.Fatal("assert failed: traceMatchCommand(\"cargo test\", \"cargo te\\\\\\nst\") == nil")
	}
	if traceMatchCommand("echo test", "echo test") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"echo test\", \"echo test\") != nil")
	}
	if traceMatchCommand("cargo test", "echo 'cargo test'") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"cargo test\", \"echo 'cargo test'\") != nil")
	}
	if traceMatchCommand("cargo test", "cargo test 'unterminated") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"cargo test\", \"cargo test 'unterminated\") != nil")
	}
	if traceMatchCommand("cargo test", "cargo TEST") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"cargo test\", \"cargo TEST\") != nil")
	}
	if traceMatchCommand("", "cargo test") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"\", \"cargo test\") != nil")
	}
}

func Test_TraceCommands_TraceCommandsPreserveCommandBoundariesAndClassifyMaskingTailsIndependentlyOfTerminalStatus(t *testing.T) {
	for _, command := range []string{"pytest || true", "pytest | tee log | head", "pytest; exit 0", "pytest\nprintf done", "pytest || type log"} {
		found := traceMatchCommand("pytest", command)
		if found == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		if !(found.Masked && found.Terminal) {
			t.Fatal("assert failed: !(found.Masked && found.Terminal)")
		}
	}
	found := traceMatchCommand("pytest", "pytest && cargo test || true")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!found.Terminal && found.Masked) {
		t.Fatal("assert failed: !(!found.Terminal && found.Masked)")
	}
	for _, command2 := range []string{"pytest; cat output", "pytest && echo done", "pytest || exit 1", "pytest | grep success"} {
		found2 := traceMatchCommand("pytest", command2)
		if found2 == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		if !(!found2.Masked && !found2.Terminal) {
			t.Fatal("assert failed: !(!found2.Masked && !found2.Terminal)")
		}
	}
	found2 := traceMatchCommand("task 'a || b ; c # d'", "task \"a || b ; c # d\" # ignored")
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Terminal && !found2.Masked) {
		t.Fatal("assert failed: !(found2.Terminal && !found2.Masked)")
	}
	if found3 := traceMatchCommand("run item#1", "run item#1"); !(found3 != nil && found3.Terminal) {
		t.Fatal("assert failed: !(found3 != nil && found3.Terminal)")
	}
	if found4 := traceMatchCommand("check && test", "test && check"); !(found4 != nil && !found4.Terminal) {
		t.Fatal("assert failed: !(found4 != nil && !found4.Terminal)")
	}
	if traceMatchCommand("check && test", "check") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"check && test\", \"check\") != nil")
	}
	if traceMatchCommand("test", "check & test") != nil {
		t.Fatal("assert failed: traceMatchCommand(\"test\", \"check & test\") != nil")
	}
}

func Test_TraceCommands_TraceCommandsRejectExtraNarrowingFlagsAbsentFromTheClaim(t *testing.T) {
	for _, flag := range []string{"--help", "-h", "--version", "-V", "--no-run", "--collect-only", "--co", "--list", "-k", "-kunit", "--deselect=slow", "--skip", "--skip=one"} {
		if traceMatchCommand("pytest", "pytest "+flag) != nil {
			t.Fatal("assert failed: traceMatchCommand(\"pytest\", \"pytest \" + flag) != nil")
		}
	}
	if traceMatchCommand("pytest -kfoo", "pytest -kfoo -k bar") == nil {
		t.Fatal("assert failed: traceMatchCommand(\"pytest -kfoo\", \"pytest -kfoo -k bar\") == nil")
	}
	if traceMatchCommand("pytest --skip=a", "pytest --skip=a --skip=b") == nil {
		t.Fatal("assert failed: traceMatchCommand(\"pytest --skip=a\", \"pytest --skip=a --skip=b\") == nil")
	}
	if traceMatchCommand("pytest", "pytest --skipped -v") == nil {
		t.Fatal("assert failed: traceMatchCommand(\"pytest\", \"pytest --skipped -v\") == nil")
	}
}

func Test_TraceCommands_TraceCommandsClipUnicodeAndHashStableOutputAfterReplacingVolatileFields(t *testing.T) {
	var prefixValue strings.Builder
	for range 197 {
		prefixValue.WriteString("界")
	}
	if workerClip(prefixValue.String()+"abc") != prefixValue.String()+"abc" {
		t.Fatal("assert failed: workerClip(prefixValue.String() + \"abc\") != prefixValue.String() + \"abc\"")
	}
	if workerClip(prefixValue.String()+"abcd") != prefixValue.String()+"..." {
		t.Fatal("assert failed: workerClip(prefixValue.String() + \"abcd\") != prefixValue.String() + \"...\"")
	}
	if workerNorm(" a\t b\nc ") != "a b c" {
		t.Fatal("assert failed: workerNorm(\" a\\t b\\nc \") != \"a b c\"")
	}
	if workerDigest("abc") != "ba7816bf8f01cfea" {
		t.Fatal("assert failed: workerDigest(\"abc\") != \"ba7816bf8f01cfea\"")
	}
	if workerDigest("\x1b[31mfailed\x1b[0m 2026-01-01T00:00:00Z 0xff in 15ms") != workerDigest("failed 2026-02-03 03:04:05.123+0200 0xFF11 in 5 seconds") {
		t.Fatal("assert failed: workerDigest(\"\\x1b[31mfailed\\x1b[0m 2026-01-01T00:00:00Z 0xff in 15ms\") != workerDigest(\"failed 2026-02-03 03:04:05.123+0200 0xFF11 in 5 seconds\")")
	}
	if workerDigest("failed 1") == workerDigest("failed 2") {
		t.Fatal("assert failed: workerDigest(\"failed 1\") == workerDigest(\"failed 2\")")
	}
}
