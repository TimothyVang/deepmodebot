package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_BoardGuard_BoardGuardSplitsQuotedCommandsAndKeepsShellRedirectionIntact(t *testing.T) {
	found := boardSegments("echo a 2>&1 && check 'a|b' | fmt &>log; do\\;it")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(len(*found) == 4 && (*found)[0] == "echo a 2>&1" && (*found)[1] == "check 'a|b'") {
		t.Fatal("assert failed: !(len(*found) == 4 && (*found)[0] == \"echo a 2>&1\" && (*found)[1] == \"check 'a|b'\")")
	}
	if !((*found)[2] == "fmt &>log" && (*found)[3] == "do\\;it") {
		t.Fatal("assert failed: !((*found)[2] == \"fmt &>log\" && (*found)[3] == \"do\\\\;it\")")
	}
	found2 := boardShlex(`a '' "" 'b c' d\ e "a\x"`)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(len(*found2) == 6 && (*found2)[1] == "" && (*found2)[2] == "" && (*found2)[3] == "b c" && (*found2)[4] == "d e" && (*found2)[5] == "a\\x") {
		t.Fatal("assert failed: !(len(*found2) == 6 && (*found2)[1] == \"\" && (*found2)[2] == \"\" && (*found2)[3] == \"b c\" && (*found2)[4] == \"d e\" && (*found2)[5] == \"a\\\\x\")")
	}
	if !(boardSegments("test '") == nil && boardShlex("test\\") == nil) {
		t.Fatal("assert failed: !(boardSegments(\"test '\") == nil && boardShlex(\"test\\\\\") == nil)")
	}
}

func Test_BoardGuard_BoardGuardRejectsTrivialProofsThroughWrappersAndInterpreters(t *testing.T) {
	for _, bad := range []string{"", "true && true", ": && :", "exit 0", "echo ok && echo ok", "echo ok 2>&1", "FOO=1 true", "env FOO=1 python3 -Bc \"pass\"", "py -3 -B -c \"print('ok')\"", "nice -n 5 timeout 10 command python3 -uBc \"print(1)\"", "python3.11 -W ignore -X dev -c 'import sys; sys.exit(0)'", "node -e \"\"", "node --eval=\"console.log('ok')\"", "node -e=true", "node -pe \"0\"", "deno eval --quiet '/* note */ Deno.exit(0)'", "bash -c \"true\"", "sh -lc \"true && :\"", "pwsh.exe -Command 'Write-Output ok'", "cmd /c echo ok", "sh -c \"python -c pass\"", "verify '", "go version", "node --version && git --version", "sh -c 'cargo -V'", "go help"} {
		if rt.Try(boardValidateCmd(bad)).Err == nil {
			t.Fatal("assert failed: rt.Try(boardValidateCmd(bad)).Err == nil")
		}
	}
}

func Test_BoardGuard_BoardGuardRejectsMaskedFailuresAndRecursiveProofsWithTheMatchedCommand(t *testing.T) {
	for _, bad := range []string{"pytest || true", "pytest --no-cov", "check --skip-gates", "dmb spec verify S1", "run ; exit 0\nnext", "check --passWithNoTests"} {
		result := rt.Try(boardValidateCmd(bad))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			continue
		}
		errValue := result.Err.(DbError)
		if !strings.HasPrefix(errValue.Message, "reward-hacking proof command rejected") {
			t.Fatal("assert failed: !strings.HasPrefix(errValue.Message, \"reward-hacking proof command rejected\")")
		}
	}
	result := rt.Try(boardValidateCmd(" pytest || true "))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(DbError)
	if errValue.Message != `reward-hacking proof command rejected ("|| true"): "pytest || true"` {
		t.Fatal("assert failed: errValue.Message != `reward-hacking proof command rejected (\"|| true\"): \"pytest || true\"`")
	}
}

func Test_BoardGuard_BoardGuardPermitsSubstantiveCommandsAndPreservesTrimmedShellText(t *testing.T) {
	for _, good := range []string{" cargo test -p dmb-state ", "FOO=1 cargo test", "env RUST_BACKTRACE=1 cargo test", "python3 -m pytest -c pytest.ini", "pytest && echo passed", "node -e 'assert.ok(check())'", "python3 -c 'assert run()'", "sh -c 'cargo test && echo passed'", "go version && go test ./...", "go test -v", "./app --version"} {
		v, err := boardValidateCmd(good)
		if err != nil {
			t.Fatal(err)
		}
		if v != rt.Trim(good) {
			t.Fatal("assert failed: v != rt.Trim(good)")
		}
	}
}
