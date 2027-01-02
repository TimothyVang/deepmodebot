package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ChartDiagnostics_StatechartSANYAndTLCDiagnosticContext(t *testing.T) {
	if !rt.Equal(chartDiagnostic("sany-errors", "ignored\n*** Errors\nline 3\n").AsString(), new("*** Errors\nline 3")) {
		t.Fatal("assert failed: !rt.Equal(chartDiagnostic(\"sany-errors\", \"ignored\\n*** Errors\\nline 3\\n\").AsString(), new(\"*** Errors\\nline 3\"))")
	}
	if value := chartDiagnostic("sany-errors", "ok"); !value.IsNull() {
		t.Fatal("assert failed: !value.IsNull()")
	}
	raw := `noise
@!@!@STARTMSG 1000:1 @!@!@
bad input
@!@!@ENDMSG 1000 @!@!@
other
`
	if !rt.Equal(chartDiagnostic("stop", raw).AsString(), new("Error: bad input")) {
		t.Fatal("assert failed: !rt.Equal(chartDiagnostic(\"stop\", raw).AsString(), new(\"Error: bad input\"))")
	}
	if !rt.Equal(chartDiagnostic("tail", raw).AsString(), new("noise\nError: bad input\nother")) {
		t.Fatal("assert failed: !rt.Equal(chartDiagnostic(\"tail\", raw).AsString(), new(\"noise\\nError: bad input\\nother\"))")
	}
}
