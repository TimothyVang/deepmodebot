package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ChartPublish_StatechartPublicationRejectsExistingContentAndNestedFilenames(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/draft"); err != nil {
		t.Fatal(err)
	}
	if err := chartWriteFiles(h, "/draft", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "report.md", B: cockpitStr("OK")}})); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText("/draft/report.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != "OK\n" {
		t.Fatal("assert failed: v != \"OK\\n\"")
	}
	if rt.Try(chartDestination(h, "/draft")).Err == nil {
		t.Fatal("assert failed: rt.Try(chartDestination(h, \"/draft\")).Err == nil")
	}
	if rt.TryUnit(chartWriteFiles(h, "/draft", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tlc-../../bad.out", B: cockpitStr("bad")}}))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(chartWriteFiles(h, \"/draft\", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: \"tlc-../../bad.out\", B: cockpitStr(\"bad\")}}))).Err == nil")
	}
	if rt.TryUnit(chartWriteFiles(h, "/draft", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "report.md", B: cockpitStr("replace")}}))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(chartWriteFiles(h, \"/draft\", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: \"report.md\", B: cockpitStr(\"replace\")}}))).Err == nil")
	}
	v2, err := h.Fs.ReadText("/draft/report.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "OK\n" {
		t.Fatal("assert failed: v2 != \"OK\\n\"")
	}
}
