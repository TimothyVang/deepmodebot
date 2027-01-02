package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkflowCLI_WorkflowSuitePreservesAdditionalMetadataAndRejectsDuplicateScenarioIDs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	path := "/scenarios.json"
	scenario := `{"id":"example","runner":"local","extra":true}`
	if err := h.Fs.WriteText(path, "{\"scenarios\":["+scenario+"]}"); err != nil {
		t.Fatal(err)
	}
	suite, err := wfSuite(h, "/")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := suite.Get("example")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v, "extra") {
		t.Fatal("assert failed: !mcpBool(v, \"extra\")")
	}
	if err := h.Fs.WriteText(path, "{\"scenarios\":["+scenario+","+scenario+"]}"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(wfSuite(h, "/")).Err == nil {
		t.Fatal("assert failed: rt.Try(wfSuite(h, \"/\")).Err == nil")
	}
	if !(wfValidID("2026-a") && !wfValidID("-a") && !wfValidID("../a")) {
		t.Fatal("assert failed: !(wfValidID(\"2026-a\") && !wfValidID(\"-a\") && !wfValidID(\"../a\"))")
	}
}
