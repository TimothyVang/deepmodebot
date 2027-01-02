package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_AgyCheck_AntigravityDiagnosticsValidateNestedHooksBeforeConsideringLegacyHooks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var errorsValue []string
	if err := h.Fs.MakeDirAll("/plugin/hooks"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/plugin/hooks.json", "{}"); err != nil {
		t.Fatal(err)
	}
	if !agyCheckHooks(h, "/plugin", &errorsValue) {
		t.Fatal("assert failed: !agyCheckHooks(h, \"/plugin\", &errorsValue)")
	}
	if err := h.Fs.WriteText("/plugin/hooks/hooks.json", "[]"); err != nil {
		t.Fatal(err)
	}
	if agyCheckHooks(h, "/plugin", &errorsValue) {
		t.Fatal("assert failed: agyCheckHooks(h, \"/plugin\", &errorsValue)")
	}
	if len(errorsValue) != 1 {
		t.Fatal("assert failed: len(errorsValue) != 1")
	}
}
