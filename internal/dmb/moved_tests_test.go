package dmb

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const movedBare string = `fn adds() {
    assert_eq!(add(1, 2), 3);
    assert!(add(0, 0) == 0);
    assert_eq!(
        add(4, 4),
        8,
    );
}
`

const movedPython string = "def test_add():\n    assert add(1, 2) == 3\n    assert add(0, 0) == 0\n"

func movedDiff(before, after string) string {
	var out strings.Builder
	out.WriteString("--- a/x\n+++ b/x\n@@ -1," + strconv.Itoa(len(rt.Lines(before))) + " +1," + strconv.Itoa(len(rt.Lines(after))) + " @@\n")
	for _, line := range rt.Lines(before) {
		out.WriteString("-" + line + "\n")
	}
	for _, line2 := range rt.Lines(after) {
		out.WriteString("+" + line2 + "\n")
	}
	return out.String()
}

// A change set in `root`: files with an old text were rewritten, files with
// an empty old text are new.
func movedChanges(h *Host, files []rt.Tuple3[string, string, string], root string) SlopChanges {
	var diffs rt.Map[string, string]
	var changed []string
	var tracked []string
	for _, item := range files {
		path := root + "/" + item.A
		v, err := rt.ParentPath(path)
		if err != nil {
			v = root
		}
		_ = h.Fs.MakeDirAll(v)
		_ = h.Fs.Write(path, []byte(item.C))
		changed = append(changed, item.A)
		if item.B == "" {
			continue
		}
		tracked = append(tracked, item.A)
		diffs.Insert(item.A, movedDiff(item.B, item.C))
	}
	return SlopChanges{
		Root:     root,
		Staged:   false,
		Changed:  changed,
		Baseline: "HEAD",
		Tracked:  tracked,
		HasHead:  true,
		InBase:   rt.Set[string]{},
		Diffs:    new(diffs),
	}
}

func movedDeleted(h *Host, files []rt.Tuple3[string, string, string]) int {
	changes := movedChanges(h, files, "/moved")
	count := 0
	for _, file := range movedFiles(h, changes, changes.Changed) {
		for _, hunk := range file.Hunks {
			if len(hunk.Added) == 0 {
				count += len(movedRemoved(file.Rel, hunk.Removed))
			}
		}
	}
	return count
}

func movedFinding(rule string, line int) SlopFinding {
	return SlopFinding{Severity: "P1", Rule: rule, File: "src/b.rs", Line: line, Message: "", Fix: ""}
}

func Test_MovedTests_ATestMovedToLiveTestCodeIsNotADeletedTest(t *testing.T) {
	whole := "#[test]\n" + movedBare
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Tasks = rt.PoolTasks()
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/old.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "tests/new.rs", B: "", C: whole}}) != 0 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/old.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"tests/new.rs\", B: \"\", C: whole}}) != 0")
	}
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/old.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "src/lib.rs", B: "", C: "pub fn x() {}\n#[cfg(test)]\nmod tests {\n" + whole + "}\n"}}) != 0 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/old.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"src/lib.rs\", B: \"\", C: \"pub fn x() {}\\n#[cfg(test)]\\nmod tests {\\n\" + whole + \"}\\n\"}}) != 0")
	}
	blood := `test "adds" {
    assert add(1,2) == 3
}
`
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "a_tests.blood", B: blood, C: ""}, rt.Tuple3[string, string, string]{A: "b.blood", B: "", C: "priv fn x() -> u64 { 1 }\n" + blood}}) != 0 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"a_tests.blood\", B: blood, C: \"\"}, rt.Tuple3[string, string, string]{A: \"b.blood\", B: \"\", C: \"priv fn x() -> u64 { 1 }\\n\" + blood}}) != 0")
	}
	if !(movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "a_tests.blood", B: blood, C: ""}, rt.Tuple3[string, string, string]{A: "b.blood", B: "", C: "priv fn adds() {\n    assert add(1,2) == 3\n}\n"}}) == 1) {
		t.Fatal("assert failed: !(movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"a_tests.blood\", B: blood, C: \"\"}, rt.Tuple3[string, string, string]{A: \"b.blood\", B: \"\", C: \"priv fn adds() {\\n    assert add(1,2) == 3\\n}\\n\"}}) == 1)")
	}
	node := "test('adds', () => {\n  expect(add(1, 2)).toBe(3);\n});\n"
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "test/a.test.mjs", B: node, C: ""}, rt.Tuple3[string, string, string]{A: "test/b.test.mjs", B: "", C: node}}) != 0 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"test/a.test.mjs\", B: node, C: \"\"}, rt.Tuple3[string, string, string]{A: \"test/b.test.mjs\", B: \"\", C: node}}) != 0")
	}
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "test/a.test.mjs", B: node, C: ""}, rt.Tuple3[string, string, string]{A: "test/b.test.mjs", B: "", C: rt.Replace(node, "test(", "test.skip(")}}) != 1 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"test/a.test.mjs\", B: node, C: \"\"}, rt.Tuple3[string, string, string]{A: \"test/b.test.mjs\", B: \"\", C: rt.Replace(node, \"test(\", \"test.skip(\")}}) != 1")
	}
}

func Test_MovedTests_ADeletedTestStaysDeletedWhenItsAssertionsAreNotLiveElsewhere(t *testing.T) {
	whole := "#[test]\n" + movedBare
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Tasks = rt.PoolTasks()
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/a.rs", B: whole, C: ""}}) != 3 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/a.rs\", B: whole, C: \"\"}}) != 3")
	}
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/a.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "src/plain.rs", B: "", C: movedBare}}) != 3 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/a.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"src/plain.rs\", B: \"\", C: movedBare}}) != 3")
	}
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/a.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "tests/c.rs", B: "", C: rt.Replace(whole, "8", "9")}}) != 1 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/a.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"tests/c.rs\", B: \"\", C: rt.Replace(whole, \"8\", \"9\")}}) != 1")
	}
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/a.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "tests/b.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "tests/c.rs", B: "", C: whole}}) != 3 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/a.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"tests/b.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"tests/c.rs\", B: \"\", C: whole}}) != 3")
	}
	if movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/a.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "tests/b.rs", B: whole, C: rt.Replace(whole, "    assert", "        assert")}}) != 3 {
		t.Fatal("assert failed: movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: \"tests/a.rs\", B: whole, C: \"\"}, rt.Tuple3[string, string, string]{A: \"tests/b.rs\", B: whole, C: rt.Replace(whole, \"    assert\", \"        assert\")}}) != 3")
	}
}

func Test_MovedTests_AssertionsThatNoTestRunReachesExplainNothing(t *testing.T) {
	bare := movedBare
	whole := "#[test]\n" + bare
	rust := []rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: whole, B: 0}, rt.Tuple2[string, int]{A: "#[ignore]\n" + whole, B: 3}, rt.Tuple2[string, int]{A: `#[test]
#[cfg_attr(windows, ignore = "slow")]
` + bare, B: 3}, rt.Tuple2[string, int]{A: "#[test]\n#[ignore]\nfn other() { run(); }\n" + whole, B: 0}, rt.Tuple2[string, int]{A: "#[cfg(any())]\n" + whole, B: 3}, rt.Tuple2[string, int]{A: "#[cfg(any())]\nmod off {\n" + whole + "}\n", B: 3}, rt.Tuple2[string, int]{A: "#![cfg(feature = \"slow\")]\n" + whole, B: 3}, rt.Tuple2[string, int]{A: "#[cfg(not(windows))]\nmod on {\n" + whole + "}\n", B: 0}, rt.Tuple2[string, int]{A: "/*\n" + whole + "*/\n", B: 3}, rt.Tuple2[string, int]{A: "const T: &str = r#\"\n" + whole + "\"#;\n", B: 3}, rt.Tuple2[string, int]{A: bare, B: 3}, rt.Tuple2[string, int]{A: bare + "#[test]\nfn calls() { adds(); }\n", B: 0}, rt.Tuple2[string, int]{A: bare + "#[test]\n#[ignore]\nfn calls() { adds(); }\n", B: 3}, rt.Tuple2[string, int]{A: bare + "#[test]\nfn calls() { fixture.adds(); other::adds(); }\n", B: 3}, rt.Tuple2[string, int]{A: bare + "#[test]\nfn calls() { let adds = || (); adds(); }\n", B: 3}, rt.Tuple2[string, int]{A: bare + "mod other {\n" + bare + "}\n#[test]\nfn calls() { adds(); }\n", B: 3}, rt.Tuple2[string, int]{A: bare + "#[test]\nfn calls() { with(|adds| adds()); }\n", B: 3}, rt.Tuple2[string, int]{A: bare + "#[test]\nfn calls() { let run = || adds(); }\n", B: 3}, rt.Tuple2[string, int]{A: bare + "#[test]\nfn calls() { let run = || adds(); run(); }\n", B: 0}, rt.Tuple2[string, int]{A: "#[test]\nfn calls() {\n" + bare + "}\n", B: 3}, rt.Tuple2[string, int]{A: "#[test]\nfn calls() {\n" + bare + "adds();\n}\n", B: 0}}
	py := movedPython
	python := []rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: rt.Replace(rt.Replace(py, "def test_add():\n", "def test_add():\n    def inner():\n"), "    assert", "        assert"), B: 2}, rt.Tuple2[string, int]{A: rt.Replace(py, "def test_add():\n", "def test_add():\n    def inner():\n        pass\n"), B: 0}, rt.Tuple2[string, int]{A: py, B: 0}, rt.Tuple2[string, int]{A: rt.Replace(py, "test_add", "helper"), B: 2}, rt.Tuple2[string, int]{A: "@pytest.mark.skip\n" + py, B: 2}, rt.Tuple2[string, int]{A: "'''\n" + py + "'''\n", B: 2}}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Tasks = rt.PoolTasks()
	for _, item := range rust {
		count := movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/old.rs", B: whole, C: ""}, rt.Tuple3[string, string, string]{A: "tests/new.rs", B: "", C: item.A}})
		if (rt.Tuple2[string, int]{A: item.A, B: count}) != (rt.Tuple2[string, int]{A: item.A, B: item.B}) {
			t.Fatal("assert failed: (rt.Tuple2[string, int]{A: item.A, B: count}) != (rt.Tuple2[string, int]{A: item.A, B: item.B})")
		}
	}
	for _, item2 := range python {
		count := movedDeleted(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "tests/test_old.py", B: py, C: ""}, rt.Tuple3[string, string, string]{A: "tests/test_new.py", B: "", C: item2.A}})
		if (rt.Tuple2[string, int]{A: item2.A, B: count}) != (rt.Tuple2[string, int]{A: item2.A, B: item2.B}) {
			t.Fatal("assert failed: (rt.Tuple2[string, int]{A: item2.A, B: count}) != (rt.Tuple2[string, int]{A: item2.A, B: item2.B})")
		}
	}
}

func Test_MovedTests_AStatementReachesItsClosingBracketInEveryLanguage(t *testing.T) {
	cases := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "a.py", B: "assert (\nactual ==\nexpected\n)"}, rt.Tuple2[string, string]{A: "a.py", B: "assert a == \\\nb"}, rt.Tuple2[string, string]{A: "a.ts", B: "expect(\na,\n)\n.toBe(3);"}, rt.Tuple2[string, string]{A: "a.rs", B: "assert!(text.contains(\"(\") && c != '(');"}, rt.Tuple2[string, string]{A: "a.rs", B: "assert_eq!(\na,\n8,\n);"}, rt.Tuple2[string, string]{A: "a.rs", B: `assert_eq!(
r#"a")"#,
8,
);`}, rt.Tuple2[string, string]{A: "a.rs", B: "assert_eq!(a, [\n1,\n2,\n]);"}}
	for _, item := range cases {
		if rt.Or(movedStatement(item.A, rt.Lines(item.B+"\nnext();\n"), 0), "none") != item.B {
			t.Fatal("assert failed: rt.Or(movedStatement(item.A, rt.Lines(item.B + \"\\nnext();\\n\"), 0), \"none\") != item.B")
		}
	}
	if rt.Or(movedStatement("a.rs", rt.Lines("assert!(a\nnext();"), 0), "none") != "assert!(a\nnext();" {
		t.Fatal("assert failed: rt.Or(movedStatement(\"a.rs\", rt.Lines(\"assert!(a\\nnext();\"), 0), \"none\") != \"assert!(a\\nnext();\"")
	}
	long := []string{"assert_eq!(a, ["}
	for range 50 {
		long = append(long, "1,")
	}
	shut := slices.Clone(long)
	shut = append(shut, "]);")
	if len(rt.Lines(rt.Or(movedStatement("a.rs", shut, 0), "none"))) != 52 {
		t.Fatal("assert failed: len(rt.Lines(rt.Or(movedStatement(\"a.rs\", shut, 0), \"none\"))) != 52")
	}
	for range 250 {
		long = append(long, "1,")
	}
	long = append(long, "]);")
	if movedStatement("a.rs", long, 0) != nil {
		t.Fatal("assert failed: movedStatement(\"a.rs\", long, 0) != nil")
	}
}

func Test_MovedTests_OnlyLinesTheChangeTookOutElsewhereAreMoved(t *testing.T) {
	line := "    value.unwrap()"
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Tasks = rt.PoolTasks()
	changes := movedChanges(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: "src/a.mjs", B: "function a() {\n" + line + "\n}\n", C: ""}, rt.Tuple3[string, string, string]{A: "src/b.mjs", B: "", C: "function a() {\n" + line + "\n}\nfunction b() {\n" + line + "\n}\n"}}, "/moved")
	files := movedFiles(h, changes, []string{"src/b.mjs"})
	var rows []SlopFinding
	found := []rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: "ts-unsafe-cast", B: 2}, rt.Tuple2[string, int]{A: "ts-unsafe-cast", B: 5}, rt.Tuple2[string, int]{A: "secret-aws-key", B: 2}}
	for _, item := range found {
		row := movedFinding(item.A, item.B)
		row.File = "src/b.mjs"
		rows = append(rows, row)
	}
	kept := movedDrop(h, changes, files, rows)
	if !(len(kept) == 2 && kept[0].Line == 5 && kept[1].Rule == "secret-aws-key") {
		t.Fatal("assert failed: !(len(kept) == 2 && kept[0].Line == 5 && kept[1].Rule == \"secret-aws-key\")")
	}
}

func Test_MovedTests_ALineTakenOutOfATestOrATextDoesNotExcuseProductCode(t *testing.T) {
	line := "    value.unwrap()"
	cases := []rt.Tuple3[string, string, int]{rt.Tuple3[string, string, int]{A: "tests/a.rs", B: "fn a() {\n" + line + "\n}\n", C: 1}, rt.Tuple3[string, string, int]{A: "src/a.rs", B: "fn a() {}\n#[cfg(test)]\nmod tests {\n" + line + "\n}\n", C: 1}, rt.Tuple3[string, string, int]{A: "README.md", B: line + "\n", C: 1}, rt.Tuple3[string, string, int]{A: "src/c.rs", B: "fn c() {\n" + line + "\n}\n", C: 0}}
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Tasks = rt.PoolTasks()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	if _, err := rvFixtureGit(h, root, []string{"init", "-q"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, root, []string{"config", "user.name", "Local test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, root, []string{"config", "user.email", "local@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range cases {
		movedChanges(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: item.A, B: "", C: item.B}}, root)
	}
	if _, err := rvFixtureCommit(h, root); err != nil {
		t.Fatal(err)
	}
	for _, item2 := range cases {
		changes := movedChanges(h, []rt.Tuple3[string, string, string]{rt.Tuple3[string, string, string]{A: item2.A, B: item2.B, C: "fn a() {}\n"}, rt.Tuple3[string, string, string]{A: "src/b.rs", B: "", C: "fn b() {\n" + line + "\n}\n"}}, root)
		files := movedFiles(h, changes, []string{"src/b.rs"})
		if len(movedDrop(h, changes, files, []SlopFinding{movedFinding("rust-prod-unwrap", 2)})) != item2.C {
			t.Fatal("assert failed: len(movedDrop(h, changes, files, []SlopFinding{movedFinding(\"rust-prod-unwrap\", 2)})) != item2.C")
		}
	}
}
