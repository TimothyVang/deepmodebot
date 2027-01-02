package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_F2pSupport_F2pCommandWordsPreserveQuotedWhitespaceEmptyArgumentsAndShellLiterals(t *testing.T) {
	words, err := f2pCommandWords(" 'custom runner' \"test path\" '' {files} && echo")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(words) == 6 && words[0] == "custom runner" && words[1] == "test path") {
		t.Fatal("assert failed: !(len(words) == 6 && words[0] == \"custom runner\" && words[1] == \"test path\")")
	}
	if !(words[2] == "" && words[3] == "{files}" && words[4] == "&&") {
		t.Fatal("assert failed: !(words[2] == \"\" && words[3] == \"{files}\" && words[4] == \"&&\")")
	}
	if rt.Try(f2pCommandWords("unterminated '")).Err == nil {
		t.Fatal("assert failed: rt.Try(f2pCommandWords(\"unterminated '\")).Err == nil")
	}
	if rt.Try(f2pCommandWords("  ")).Err == nil {
		t.Fatal("assert failed: rt.Try(f2pCommandWords(\"  \")).Err == nil")
	}
}

func Test_F2pSupport_F2pGitPathsAndTestDetectionExcludeScratch(t *testing.T) {
	paths := f2pGitPaths(rulesBytes("z\x00a b\x00z\x00"))
	if !(len(paths) == 2 && paths[0] == "a b" && paths[1] == "z") {
		t.Fatal("assert failed: !(len(paths) == 2 && paths[0] == \"a b\" && paths[1] == \"z\")")
	}
	if !(f2pIsTest("pkg/__tests__/abc") && f2pIsTest("test_a.py") && f2pIsTest("unit.test.jsx")) {
		t.Fatal("assert failed: !(f2pIsTest(\"pkg/__tests__/abc\") && f2pIsTest(\"test_a.py\") && f2pIsTest(\"unit.test.jsx\"))")
	}
	if !(!f2pIsTest(".ScRaTcH/tests/x.rs") && !f2pIsTest("src/main.rs")) {
		t.Fatal("assert failed: !(!f2pIsTest(\".ScRaTcH/tests/x.rs\") && !f2pIsTest(\"src/main.rs\"))")
	}
}

func Test_F2pSupport_F2pPathChecksRejectLinksTraversalAndDriveFragments(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/tests"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside", "/repo/link"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tests/test_file.py", "abc"); err != nil {
		t.Fatal(err)
	}
	v, err := f2pReadTest(h, "/repo", "tests/test_file.py")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := rt.Text(v)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "abc" {
		t.Fatal("assert failed: v2 != \"abc\"")
	}
	for _, invalid := range []string{"link/test.py", "tests/../file", "tests//file", "C:/other", "test\\file", "/file", "./file"} {
		if rt.Try(f2pPathAt(h, "/repo", invalid)).Err == nil {
			t.Fatal("assert failed: rt.Try(f2pPathAt(h, \"/repo\", invalid)).Err == nil")
		}
	}
}

func Test_F2pSupport_F2pTemporaryWorkspacesDoNotShareCleanup(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	first, err := f2pTemp(h, "/repo/.scratch/tmp", "arena-")
	if err != nil {
		t.Fatal(err)
	}
	second, err := f2pTemp(h, "/repo/.scratch/tmp", "arena-")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("assert failed: first == second")
	}
	if err := h.Fs.WriteText(nativeJoin(first, "file"), "x"); err != nil {
		t.Fatal(err)
	}
	f2pCleanup(h, first)
	v, err := h.Fs.Exists(first)
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	v2, err := h.Fs.Exists(second)
	if err != nil {
		t.Fatal(err)
	}
	if !v2 {
		t.Fatal("assert failed: !v2")
	}
	f2pCleanup(h, second)
}

func Test_F2pSupport_F2pSelectsCargoTargetsGoCasesAndNodeTAP(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo/sub"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/sub/Cargo.toml", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/go.mod", ""); err != nil {
		t.Fatal(err)
	}
	src := rulesBytes("func TestB(t *testing.T) {}\nfunc ExampleA() {}\nfunc help() {}")
	v, err := f2pCommandFor(h, "/repo", "sub/tests/suite/main.rs", src, new([]string{"cargo", "test", "--", "filter"}))
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(v.A == "cargo" && strings.Join(v.B, " ") == "cargo test --manifest-path sub/Cargo.toml --test suite --color never -- filter") {
		t.Fatal("assert failed: !(v.A == \"cargo\" && strings.Join(v.B, \" \") == \"cargo test --manifest-path sub/Cargo.toml --test suite --color never -- filter\")")
	}
	v2, err := f2pCommandFor(h, "/repo", "pkg/x_test.go", src, new([]string{"go", "test", "./..."}))
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(v2.A == "go" && v2.C.Len() == 2 && v2.C.Has("ExampleA") && v2.C.Has("TestB")) {
		t.Fatal("assert failed: !(v2.A == \"go\" && v2.C.Len() == 2 && v2.C.Has(\"ExampleA\") && v2.C.Has(\"TestB\"))")
	}
	if strings.Join(v2.B, " ") != "go test -json -count=1 -run ^(ExampleA|TestB)$ ./pkg" {
		t.Fatal("assert failed: strings.Join(v2.B, \" \") != \"go test -json -count=1 -run ^(ExampleA|TestB)$ ./pkg\"")
	}
	v3, err := f2pCommandFor(h, "/repo", "a.test.js", src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if strings.Join(v3.B, " ") != "node --test --test-reporter=tap ./a.test.js" {
		t.Fatal("assert failed: strings.Join(v3.B, \" \") != \"node --test --test-reporter=tap ./a.test.js\"")
	}
	if rt.Try(f2pCommandFor(h, "/repo", "a.test.js", src, new([]string{"node", "{files}"}))).Err == nil {
		t.Fatal("assert failed: rt.Try(f2pCommandFor(h, \"/repo\", \"a.test.js\", src, new([]string{\"node\", \"{files}\"}))).Err == nil")
	}
	if rt.Try(f2pCommandFor(h, "/repo", "a.test.js", src, new([]string{"wrapper", "{files}", "{files}"}))).Err == nil {
		t.Fatal("assert failed: rt.Try(f2pCommandFor(h, \"/repo\", \"a.test.js\", src, new([]string{\"wrapper\", \"{files}\", \"{files}\"}))).Err == nil")
	}
}

func Test_F2pSupport_F2pIdentifiesPythonModuleRunnersAndCustomWrappers(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	src := []byte(nil)
	v, err := f2pCommandFor(h, "/repo", "tests/test_x.py", src, new([]string{"uv", "run", "python", "-m", "pytest", "--", "{files}"}))
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if v.A != "pytest" {
		t.Fatal("assert failed: v.A != \"pytest\"")
	}
	if strings.Join(v.B, " ") != "uv run python -m pytest -vv --color=no -o console_output_style=classic -- ./tests/test_x.py" {
		t.Fatal("assert failed: strings.Join(v.B, \" \") != \"uv run python -m pytest -vv --color=no -o console_output_style=classic -- ./tests/test_x.py\"")
	}
	v2, err := f2pCommandFor(h, "/repo", "tests/test_x.py", src, new([]string{"wrapper", "{files}"}))
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(v2.A == "auto" && v2.B[1] == "./tests/test_x.py") {
		t.Fatal("assert failed: !(v2.A == \"auto\" && v2.B[1] == \"./tests/test_x.py\")")
	}
	if rt.Try(f2pCommandFor(h, "/repo", "tests/test_x.py", src, new([]string{"wrapper"}))).Err == nil {
		t.Fatal("assert failed: rt.Try(f2pCommandFor(h, \"/repo\", \"tests/test_x.py\", src, new([]string{\"wrapper\"}))).Err == nil")
	}
}
