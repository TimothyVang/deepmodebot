package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GateMap_GateMapExtractsLanguageSpecificDeclarationsAndRespectsIndentation(t *testing.T) {
	if gateMapSymbol("py", "async def run():") != "run" {
		t.Fatal("assert failed: gateMapSymbol(\"py\", \"async def run():\") != \"run\"")
	}
	if gateMapSymbol("py", "  def inner():") != "" {
		t.Fatal("assert failed: gateMapSymbol(\"py\", \"  def inner():\") != \"\"")
	}
	if gateMapSymbol("go", "func (s *Server) Serve() {}") != "Serve" {
		t.Fatal("assert failed: gateMapSymbol(\"go\", \"func (s *Server) Serve() {}\") != \"Serve\"")
	}
	if gateMapSymbol("go", "type List[T any] []T") != "List" {
		t.Fatal("assert failed: gateMapSymbol(\"go\", \"type List[T any] []T\") != \"List\"")
	}
	if gateMapSymbol("ts", "  export async function apply<T>() {}") != "apply" {
		t.Fatal("assert failed: gateMapSymbol(\"ts\", \"  export async function apply<T>() {}\") != \"apply\"")
	}
	if gateMapSymbol("js", "export class Client {") != "Client" {
		t.Fatal("assert failed: gateMapSymbol(\"js\", \"export class Client {\") != \"Client\"")
	}
	if gateMapSymbol("rs", " pub async fn serve_req() {}") != "serve_req" {
		t.Fatal("assert failed: gateMapSymbol(\"rs\", \" pub async fn serve_req() {}\") != \"serve_req\"")
	}
	if gateMapSymbol("rs", "async fn helper_task() {}") != "helper_task" {
		t.Fatal("assert failed: gateMapSymbol(\"rs\", \"async fn helper_task() {}\") != \"helper_task\"")
	}
	if gateMapSymbol("rs", "pub struct Thing<T> {") != "Thing" {
		t.Fatal("assert failed: gateMapSymbol(\"rs\", \"pub struct Thing<T> {\") != \"Thing\"")
	}
}

func Test_GateMap_GateMapIndexesBloodSourcesAndPreservesDeclarationOrder(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/main.blood", `pub fn main() {}
priv fn helper() {}
priv struct Task {}
// fn skip()
/*
fn hidden() {}
*/`); err != nil {
		t.Fatal(err)
	}
	report := gateMapReport(h, "/repo", "main")
	if !(report.Files == 1 && report.Symbols == 3) {
		t.Fatal("assert failed: !(report.Files == 1 && report.Symbols == 3)")
	}
	if strings.Join(report.Entries[0].Symbols, ",") != "main,helper,Task" {
		t.Fatal("assert failed: strings.Join(report.Entries[0].Symbols, \",\") != \"main,helper,Task\"")
	}
}

func Test_GateMap_GateMapKeepsStableFileOrderAndCapsSymbolsAndFileSizes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Tasks = rt.Tasks(1)
	h.Stdio = sys.NullStdio()
	if err := h.Fs.MakeDirAll("/repo/target"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/target/temp.rs", "fn skipped() {}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/a/file.PY", "def start():\n    pass\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/a/file.PY", "/repo/link.py"); err != nil {
		t.Fatal(err)
	}
	body := "fn demo() {}\n"
	for range 6 {
		body = body + body
	}
	if err := h.Fs.WriteText("/repo/a.rs", body); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		body = body + body
	}
	if err := h.Fs.WriteText("/repo/b.rs", body); err != nil {
		t.Fatal(err)
	}
	report := gateMapReport(h, "/repo", "main")
	if !(report.Files == 3 && report.Symbols == 33) {
		t.Fatal("assert failed: !(report.Files == 3 && report.Symbols == 33)")
	}
	if !(report.Entries[0].Path == "a/file.PY" && report.Entries[0].Lines == 2) {
		t.Fatal("assert failed: !(report.Entries[0].Path == \"a/file.PY\" && report.Entries[0].Lines == 2)")
	}
	if !(report.Entries[1].Lines == 64 && report.Entries[2].Lines == 0) {
		t.Fatal("assert failed: !(report.Entries[1].Lines == 64 && report.Entries[2].Lines == 0)")
	}
	if !gateMapWrite(h, "/dest/reports/map.json", jsonx.Encode(report)) {
		t.Fatal("assert failed: !gateMapWrite(h, \"/dest/reports/map.json\", jsonx.Encode(report))")
	}
	if gateMapWrite(h, "/repo/a", "cannot overwrite a directory") {
		t.Fatal("assert failed: gateMapWrite(h, \"/repo/a\", \"cannot overwrite a directory\")")
	}
}
