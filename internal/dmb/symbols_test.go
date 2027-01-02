package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Symbols_BloodDeclarationsRetainNamesKindsAndSourceLocationsWithoutConstantValues(t *testing.T) {
	text := `namespace demo
pub fn main() -> u8 { 0 }
priv fn helper<T>(arg:T) {}
priv linear struct Record<T> {}
pub enum Kind {}
priv const LIMIT:u64 = 10
priv extern service Host {}
// priv fn hidden() {}
let value = helper(1)`
	rows := intelSymbols("src/main.BLOOD", text+`
/*
priv fn in_comment() {}
*/
let sample = r#"
pub fn example() {}
"#`)
	if len(rows) != 6 {
		t.Fatal("assert failed: len(rows) != 6")
	}
	if !(rows[0].Kind == "function" && rows[0].Name == "main" && rows[0].Line == 2) {
		t.Fatal("assert failed: !(rows[0].Kind == \"function\" && rows[0].Name == \"main\" && rows[0].Line == 2)")
	}
	if !(rows[1].Name == "helper" && rows[1].Signature == "priv fn helper<T>(arg:T)") {
		t.Fatal("assert failed: !(rows[1].Name == \"helper\" && rows[1].Signature == \"priv fn helper<T>(arg:T)\")")
	}
	if !(rows[2].Kind == "struct" && rows[2].Name == "Record") {
		t.Fatal("assert failed: !(rows[2].Kind == \"struct\" && rows[2].Name == \"Record\")")
	}
	if !(rows[3].Kind == "enum" && rows[4].Signature == "priv const LIMIT:u64") {
		t.Fatal("assert failed: !(rows[3].Kind == \"enum\" && rows[4].Signature == \"priv const LIMIT:u64\")")
	}
	if !(rows[5].Name == "Host" && rows[5].Kind == "service") {
		t.Fatal("assert failed: !(rows[5].Name == \"Host\" && rows[5].Kind == \"service\")")
	}
}

func Test_Symbols_WorkspaceCodeExcerptsFavorTaskSymbolsAndRemoveSensitiveSignatures(t *testing.T) {
	rows := codeExcerpts("src/Core.RS", "pub struct App;\nfn secret_key() {}\nfn parse() {}\npub async fn jump() {}", "fix JUMP")
	if len(rows) != 2 {
		t.Fatal("assert failed: len(rows) != 2")
	}
	if !(rows[0].Line == 4 && rows[0].Excerpt == "pub async fn jump()") {
		t.Fatal("assert failed: !(rows[0].Line == 4 && rows[0].Excerpt == \"pub async fn jump()\")")
	}
	if !(rows[1].Symbol == "App" && rows[1].Excerpt == "pub struct App") {
		t.Fatal("assert failed: !(rows[1].Symbol == \"App\" && rows[1].Excerpt == \"pub struct App\")")
	}
	if safeExcerpt("PASSWORD") != nil {
		t.Fatal("assert failed: safeExcerpt(\"PASSWORD\") != nil")
	}
	if !rt.Equal(safeExcerpt("   public data   "), new("public data")) {
		t.Fatal("assert failed: !rt.Equal(safeExcerpt(\"   public data   \"), new(\"public data\"))")
	}
	if intelLang("src\\DOCKERFILE") != "dockerfile" {
		t.Fatal("assert failed: intelLang(\"src\\\\DOCKERFILE\") != \"dockerfile\"")
	}
}

func Test_Symbols_WorkspaceSymbolsPreserveScopesAndIgnoreFencedExamples(t *testing.T) {
	py := intelSymbols("app.py", `class A(B):
    class C:
        async def run(self) -> int:
            pass
def other():`)
	if len(py) != 4 {
		t.Fatal("assert failed: len(py) != 4")
	}
	if py[2].Signature != "async def A.C.run(self) -> int" {
		t.Fatal("assert failed: py[2].Signature != \"async def A.C.run(self) -> int\"")
	}
	if py[3].Name != "other" {
		t.Fatal("assert failed: py[3].Name != \"other\"")
	}
	md := intelSymbols("about.md", `# Title
~~~
# Hidden
~~~
## Visible ##`)
	if !(len(md) == 2 && md[1].Name == "Visible") {
		t.Fatal("assert failed: !(len(md) == 2 && md[1].Name == \"Visible\")")
	}
	if intelSymbols("lib.ts", "export const inc = x => x+1")[0].Name != "inc" {
		t.Fatal("assert failed: intelSymbols(\"lib.ts\", \"export const inc = x => x+1\")[0].Name != \"inc\"")
	}
	if intelSymbols("main.go", "func (a A) Process() {")[0].Kind != "method" {
		t.Fatal("assert failed: intelSymbols(\"main.go\", \"func (a A) Process() {\")[0].Kind != \"method\"")
	}
	if intelSymbols("main.c", "int count(void) {")[0].Name != "count" {
		t.Fatal("assert failed: intelSymbols(\"main.c\", \"int count(void) {\")[0].Name != \"count\"")
	}
}
