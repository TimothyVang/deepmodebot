package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GapScan_GapScanPythonProtocolsExemptOnlyTheirOwnMethods(t *testing.T) {
	src := `from typing import Protocol

def oneliner(): pass

def tuple_swallow():
    try:
        work()
    except (ValueError, Exception):
        pass

class SubProto(Protocol):
    def proto_method(self) -> int:
        ...

    class NestedConcrete:
        def concrete_stub(self):
            pass
`
	var out []GapFinding
	gapPython("src/tricky.py", rt.Lines(src), &out)
	if len(out) != 3 {
		t.Fatal("assert failed: len(out) != 3")
	}
	if !(out[0].Line == 3 && strings.Contains(out[0].Message, "oneliner")) {
		t.Fatal("assert failed: !(out[0].Line == 3 && strings.Contains(out[0].Message, \"oneliner\"))")
	}
	if !(out[1].Line == 8 && out[1].Rule == "swallowed-exception") {
		t.Fatal("assert failed: !(out[1].Line == 8 && out[1].Rule == \"swallowed-exception\")")
	}
	if !(out[2].Line == 16 && strings.Contains(out[2].Message, "concrete_stub")) {
		t.Fatal("assert failed: !(out[2].Line == 16 && strings.Contains(out[2].Message, \"concrete_stub\"))")
	}
}

func Test_GapScan_GapScanPythonHeadersCommentsAndDocstrings(t *testing.T) {
	src := `async def run(
    name: str = 'a:#b'
):
    """description"""
    raise NotImplementedError()
@abstractmethod
def api(): pass
except: pass # swallowed
def foo(): 'a;b'; ...
`
	var out []GapFinding
	gapPython("src/mod.py", rt.Lines(src), &out)
	if len(out) != 3 {
		t.Fatal("assert failed: len(out) != 3")
	}
	if !(out[0].Line == 1 && strings.Contains(out[0].Message, "NotImplementedError")) {
		t.Fatal("assert failed: !(out[0].Line == 1 && strings.Contains(out[0].Message, \"NotImplementedError\"))")
	}
	if !(out[1].Line == 8 && strings.Contains(out[1].Message, "Bare")) {
		t.Fatal("assert failed: !(out[1].Line == 8 && strings.Contains(out[1].Message, \"Bare\"))")
	}
	if !(out[2].Line == 9 && strings.Contains(out[2].Message, "foo")) {
		t.Fatal("assert failed: !(out[2].Line == 9 && strings.Contains(out[2].Message, \"foo\"))")
	}
}

func Test_GapScan_GapScanSourceStubsIgnoreQuotedCodeTeardownAndTestScopes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	h.Stdio = sys.NullStdio()
	if err := h.Fs.MakeDirAll("/repo/tests"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/lib.rs", `let x = "todo!()"; // todo!()
/* todo!() */ unimplemented!()
#[cfg(test)]
todo!()`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/tests/a.ts", "throw new Error('TODO');"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/api.ts", "rm().catch(() => {})\nrun().catch(() => {})\nthrow new Error('TODO');\n// replaces lib.rs."); err != nil {
		t.Fatal(err)
	}
	count, rows := gapScan(h, "/repo")
	if !(count == 3 && len(rows) == 4) {
		t.Fatal("assert failed: !(count == 3 && len(rows) == 4)")
	}
	if !(rows[0].Rule == "swallowed-exception" && rows[0].Line == 2) {
		t.Fatal("assert failed: !(rows[0].Rule == \"swallowed-exception\" && rows[0].Line == 2)")
	}
	if !(rows[1].Rule == "hollow-stub-body" && rows[1].Line == 3) {
		t.Fatal("assert failed: !(rows[1].Rule == \"hollow-stub-body\" && rows[1].Line == 3)")
	}
	if rows[2].Rule != "stale-replaces-claim" {
		t.Fatal("assert failed: rows[2].Rule != \"stale-replaces-claim\"")
	}
	if !(rows[3].File == "lib.rs" && rows[3].Line == 2) {
		t.Fatal("assert failed: !(rows[3].File == \"lib.rs\" && rows[3].Line == 2)")
	}
	v, err := gapScanCLI(h, []string{"scan", "--root", "/repo", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	v2, err := gapScanCLI(h, []string{"scan", "--root", "/repo", "--advisory"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
	v3, err := gapScanCLI(h, []string{"scan", "--unknown"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 2 {
		t.Fatal("assert failed: v3 != 2")
	}
}

func Test_GapScan_GapScanDiscoversGoCLIAliasesAndIgnoresSupersededGateCommands(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo/internal/dmb"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/native/dmb-gate/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/internal/dmb/gate_cli.go", "case \"quality\", \"code-quality\":\nif !standalone && (command == \"spec\" || command == \"spec-rubric\") {}"); err != nil {
		t.Fatal(err)
	}
	if !gapHasCodeFiles(h, "/repo") {
		t.Fatal("assert failed: !gapHasCodeFiles(h, \"/repo\")")
	}
	if err := h.Fs.WriteText("/repo/internal/dmb/net.go", `case "research", "fetch-papers":`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/native/dmb-gate/src/main.rs", "\"legacy\" => run(),"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/README.md", "dmb gate quality|code-quality|spec|spec-rubric|legacy\ndmb net research|fetch-papers|missing"); err != nil {
		t.Fatal(err)
	}
	count, rows := gapScan(h, "/repo")
	if !(count == 4 && len(rows) == 2) {
		t.Fatal("assert failed: !(count == 4 && len(rows) == 2)")
	}
	if !(strings.Contains(rows[0].Message, "legacy") && strings.Contains(rows[0].Fix, "gate_cli.go")) {
		t.Fatal("assert failed: !(strings.Contains(rows[0].Message, \"legacy\") && strings.Contains(rows[0].Fix, \"gate_cli.go\"))")
	}
	if !(strings.Contains(rows[1].Message, "missing") && strings.Contains(rows[1].Fix, "net.go")) {
		t.Fatal("assert failed: !(strings.Contains(rows[1].Message, \"missing\") && strings.Contains(rows[1].Fix, \"net.go\"))")
	}
}

func Test_GapScan_GapScanChecksMarkdownFlagsAndSubcommandsOnlyAgainstKnownDefinitions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo/bin"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/native/dmb-net"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/native/dmb-gate/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/bin/deepmodebot.mjs", "const map = {\n alpha: 1\n};"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/native/dmb-gate/src/main.rs", "\"beta\" => run(),"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/native/dmb-net/main.go", "case \"request\":"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/runner.py", "parser.add_argument('-i', '--input', type=foo())"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/README.md", "dmb-gate alpha|beta|other\ndeepmodebot gate help\ndmb-net request|bad\nrunner.py --input=data --help --wrong && other --ignore"); err != nil {
		t.Fatal(err)
	}
	_, rows := gapScan(h, "/repo")
	if !(len(rows) == 3 && strings.Contains(rows[0].Message, "other") && strings.Contains(rows[1].Message, "bad")) {
		t.Fatal("assert failed: !(len(rows) == 3 && strings.Contains(rows[0].Message, \"other\") && strings.Contains(rows[1].Message, \"bad\"))")
	}
	if !(rows[2].Rule == "doc-script-flag-drift" && strings.Contains(rows[2].Message, "--wrong")) {
		t.Fatal("assert failed: !(rows[2].Rule == \"doc-script-flag-drift\" && strings.Contains(rows[2].Message, \"--wrong\"))")
	}
	if err := h.Fs.WriteText("/repo/bin/runner.py", "p.add_argument('--test')"); err != nil {
		t.Fatal(err)
	}
	_, after := gapScan(h, "/repo")
	if len(after) != 2 {
		t.Fatal("assert failed: len(after) != 2")
	}
}

func Test_GapScan_GapScanCountsConfigOnlyForPluginReposAndDetectsUnwiredAssets(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/config.json", "{}"); err != nil {
		t.Fatal(err)
	}
	before, _ := gapScan(h, "/repo")
	if !(before == 0 && !gapHasCodeFiles(h, "/repo")) {
		t.Fatal("assert failed: !(before == 0 && !gapHasCodeFiles(h, \"/repo\"))")
	}
	if err := h.Fs.MakeDirAll("/repo/plugins/demo/skills/my/scripts"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/plugins/demo/skills/my/scripts/helper.py", "print('hello')"); err != nil {
		t.Fatal(err)
	}
	count, rows := gapScan(h, "/repo")
	if !(count == 2 && gapHasCodeFiles(h, "/repo")) {
		t.Fatal("assert failed: !(count == 2 && gapHasCodeFiles(h, \"/repo\"))")
	}
	if !(len(rows) == 1 && rows[0].Severity == "P2") {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Severity == \"P2\")")
	}
	if err := h.Fs.WriteText("/repo/config.json", "\"helper.py\""); err != nil {
		t.Fatal(err)
	}
	_, after := gapScan(h, "/repo")
	if len(after) != 0 {
		t.Fatal("assert failed: len(after) != 0")
	}
}
