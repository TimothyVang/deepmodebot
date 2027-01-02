package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactTkWidgets_TkEntryDataRemainsSeparateFromTheWidgetCommandStream(t *testing.T) {
	text := "}[literal] $sample"
	command := tkCommands([]jsonx.Value{cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr("add")}, rt.Tuple2[string, jsonx.Value]{A: "text", B: cockpitStr(text)}})})
	if strings.Contains(command, text) {
		t.Fatal("assert failed: strings.Contains(command, text)")
	}
	if !strings.Contains(command, rt.Base64Encode([]byte(text), rt.Base64Standard)) {
		t.Fatal("assert failed: !strings.Contains(command, rt.Base64Encode([]byte(text), rt.Base64Standard))")
	}
	if !strings.Contains(command, "wm withdraw .") {
		t.Fatal("assert failed: !strings.Contains(command, \"wm withdraw .\")")
	}
}
