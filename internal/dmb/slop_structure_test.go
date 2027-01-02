package dmb

import (
	"testing"
)

func Test_SlopStructure_SlopDistinguishesTestHelpersFromEmptyTargetsAndIgnoresQuotedDefinitions(t *testing.T) {
	if !(slopTestFile("tests/helper.py") && !slopTestTarget("tests/helper.py", "py")) {
		t.Fatal("assert failed: !(slopTestFile(\"tests/helper.py\") && !slopTestTarget(\"tests/helper.py\", \"py\"))")
	}
	if !(!slopTestTarget("tests/common/mod.rs", "rs") && slopTestTarget("tests/common/main.rs", "rs")) {
		t.Fatal("assert failed: !(!slopTestTarget(\"tests/common/mod.rs\", \"rs\") && slopTestTarget(\"tests/common/main.rs\", \"rs\"))")
	}
	if slopTestScan("test_foo.py", "py", "", []SlopLine{}, false, true).Findings[0].Rule != "empty-test-file" {
		t.Fatal("assert failed: slopTestScan(\"test_foo.py\", \"py\", \"\", []SlopLine{}, false, true).Findings[0].Rule != \"empty-test-file\"")
	}
	if slopFixture("test_fake.py", "py", `# def test_fake():
text = """
class TestFake:
    def test_fake(self): ...
"""`).Findings[0].Rule != "empty-test-file" {
		t.Fatal("assert failed: slopFixture(\"test_fake.py\", \"py\", `# def test_fake():\ntext = \"\"\"\nclass TestFake:\n    def test_fake(self): ...\n\"\"\"`).Findings[0].Rule != \"empty-test-file\"")
	}
	if slopFixture("fake.spec.ts", "ts", "/* it('fake', () => {}); */\nconst x = `test('f', () => {});`;").Findings[0].Rule != "empty-test-file" {
		t.Fatal("assert failed: slopFixture(\"fake.spec.ts\", \"ts\", \"/* it('fake', () => {}); */\\nconst x = `test('f', () => {});`;\").Findings[0].Rule != \"empty-test-file\"")
	}
	if slopFixture("tests/fake.rs", "rs", "/* /* */ #[test] fn fake() {} */\nconst RAW: &str = r##\"#[test] fn fake() {}\"##;").Findings[0].Rule != "empty-test-file" {
		t.Fatal("assert failed: slopFixture(\"tests/fake.rs\", \"rs\", \"/* /* */ #[test] fn fake() {} */\\nconst RAW: &str = r##\\\"#[test] fn fake() {}\\\"##;\").Findings[0].Rule != \"empty-test-file\"")
	}
	if len(slopFixture("real.test.mjs", "mjs", "test('parses', checks);").Findings) != 0 {
		t.Fatal("assert failed: len(slopFixture(\"real.test.mjs\", \"mjs\", \"test('parses', checks);\").Findings) != 0")
	}
	if len(slopFixture("test_real.py", "py", "class Contract(unittest.TestCase):\n    def testRoundTrip(self):\n        self.assertEqual(x,y)").Findings) != 0 {
		t.Fatal("assert failed: len(slopFixture(\"test_real.py\", \"py\", \"class Contract(unittest.TestCase):\\n    def testRoundTrip(self):\\n        self.assertEqual(x,y)\").Findings) != 0")
	}
}

func Test_SlopStructure_SlopValidatesTouchedAssertionsAndCountsEachAddedLineOfCodeOnce(t *testing.T) {
	js := slopFixture("a.test.js", "js", "// header\nit('a', () => {});\ntest('b', () => expect(true).toBe(true));")
	if !(js.Production == 2 && len(js.Findings) == 2) {
		t.Fatal("assert failed: !(js.Production == 2 && len(js.Findings) == 2)")
	}
	if !(js.Findings[0].Rule == "test-theater-empty" && js.Findings[1].Rule == "test-theater-tautology") {
		t.Fatal("assert failed: !(js.Findings[0].Rule == \"test-theater-empty\" && js.Findings[1].Rule == \"test-theater-tautology\")")
	}
	goValue := slopFixture("a_test.go", "go", "func TestA(t *testing.T) { t.Fatalf(\"bad\") }\nfunc TestB(t *testing.T) { run() }")
	if !(len(goValue.Findings) == 1 && goValue.Findings[0].Line == 2 && goValue.Findings[0].Rule == "test-theater-no-assert") {
		t.Fatal("assert failed: !(len(goValue.Findings) == 1 && goValue.Findings[0].Line == 2 && goValue.Findings[0].Rule == \"test-theater-no-assert\")")
	}
	rs := slopFixture("lib.rs", "rs", "#[cfg(test)] mod tests {\n#[test] #[should_panic] fn a() { run() }\n#[tokio::test] async fn b() { assert!(true) }\n}")
	if !(rs.TestTouched && len(rs.Findings) == 1 && rs.Findings[0].Rule == "test-theater-tautology") {
		t.Fatal("assert failed: !(rs.TestTouched && len(rs.Findings) == 1 && rs.Findings[0].Rule == \"test-theater-tautology\")")
	}
	old := slopTestScan("lib.rs", "rs", "#[cfg(test)] mod tests { #[test] fn a() {} }\nfn run() {}", []SlopLine{SlopLine{Number: 2, Text: "fn run() {}"}}, true, false)
	if !(!old.TestTouched && old.Production == 1 && len(old.Findings) == 0) {
		t.Fatal("assert failed: !(!old.TestTouched && old.Production == 1 && len(old.Findings) == 0)")
	}
}

func Test_SlopStructure_PythonStructuralChecksAccountForMultilineCallsAndPlaceholders(t *testing.T) {
	py := slopFixture("test_a.py", "py", `def test_empty():
    pass
async def test_checks():
    assert len(data) >= 0
def test_none():
    run()`)
	if !(len(py.Findings) == 3 && py.Findings[0].Rule == "test-theater-empty") {
		t.Fatal("assert failed: !(len(py.Findings) == 3 && py.Findings[0].Rule == \"test-theater-empty\")")
	}
	if !(py.Findings[1].Rule == "test-theater-tautology" && py.Findings[2].Rule == "test-theater-no-assert") {
		t.Fatal("assert failed: !(py.Findings[1].Rule == \"test-theater-tautology\" && py.Findings[2].Rule == \"test-theater-no-assert\")")
	}
	source := slopFixture("main.py", "py", "# subprocess.run(args)\nsubprocess.run(\n  arg, timeout=5)\nsubprocess.run(arg)")
	if !(source.Production == 3 && len(source.Findings) == 1 && source.Findings[0].Line == 4) {
		t.Fatal("assert failed: !(source.Production == 3 && len(source.Findings) == 1 && source.Findings[0].Line == 4)")
	}
}
