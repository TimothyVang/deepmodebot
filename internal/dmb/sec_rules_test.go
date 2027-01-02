package dmb

import (
	"strings"
	"testing"
)

func Test_SecRules_CommentMarkersInsideScriptStringsDoNotHideALaterHTMLSink(t *testing.T) {
	src := "const a = \"https://example.com/*\";\nconst b = 'https://example.com/*';\nconst c = `https://example.com/*`;\nconst d = \"escaped \\\" quote https://example.com/*\";\n/* real block comment: el.innerHTML = `<b>${ignored}</b>`; */\nel.innerHTML = `<b>${user}</b>`;\n"
	rows := secScanCode(secRules(), "app.ts", "ts", src)
	if len(rows) != 1 {
		t.Fatal("assert failed: len(rows) != 1")
	}
	if !(rows[0].Rule == "xss-inner-html" && rows[0].Line == 6) {
		t.Fatal("assert failed: !(rows[0].Rule == \"xss-inner-html\" && rows[0].Line == 6)")
	}
}

func Test_SecRules_RustTLSScanIgnoresStringsAndTestModulesButReportsProductionCalls(t *testing.T) {
	src := `
pub fn scanner_rule(low: &str) -> bool {
    let msg = "Production code disables TLS (verify=False / InsecureSkipVerify)";
    let _ = msg;
    low.contains("danger_accept_invalid_certs(true)")
}
pub fn real_bypass() {
    let _ = Client::builder().danger_accept_invalid_certs(true);
}
#[cfg(test)]
mod tests {
    #[test]
    fn fixture() {
        let _ = "requests.get(url, verify=False)";
        let _ = Client::builder().danger_accept_invalid_certs(true);
    }
}
`
	rows := secScanCode(secRules(), "src/scanner.rs", "rs", src)
	if len(rows) != 1 {
		t.Fatal("assert failed: len(rows) != 1")
	}
	if !(rows[0].Rule == "tls-verify-disabled" && rows[0].Line == 8) {
		t.Fatal("assert failed: !(rows[0].Rule == \"tls-verify-disabled\" && rows[0].Line == 8)")
	}
}

func Test_SecRules_LiteralCredentialsAreReportedOutsideComments(t *testing.T) {
	token := "ghp_" + strings.Repeat("a", 36)
	rows := secScanCode(secRules(), "app.go", "go", "// "+token+"\nvar t = \""+token+"\"\n")
	if !(len(rows) == 1 && rows[0].Line == 2 && rows[0].Rule == "hardcoded-secret-literal") {
		t.Fatal("assert failed: !(len(rows) == 1 && rows[0].Line == 2 && rows[0].Rule == \"hardcoded-secret-literal\")")
	}
}
