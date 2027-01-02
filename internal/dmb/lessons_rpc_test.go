package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LessonsRpc_TheLessonToolFrameIsOneJSONLineWithASearchableSchema(t *testing.T) {
	raw := lessonsToolsFrame()
	if !(strings.HasSuffix(raw, "\n") && !strings.Contains(raw[:len(raw)-1], "\n")) {
		t.Fatal("assert failed: !(strings.HasSuffix(raw, \"\\n\") && !strings.Contains(raw[:len(raw) - 1], \"\\n\"))")
	}
	frame, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := frame.Get("type")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new("set_host_tools")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"set_host_tools\"))")
	}
	v2, ok2 := frame.Get("tools")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !v2.IsList() {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	items := v2.Items()
	v3, ok3 := items[0].Get("name")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsString(), new("red_team_lessons_search")) {
		t.Fatal("assert failed: !rt.Equal(v3.AsString(), new(\"red_team_lessons_search\"))")
	}
	v4, ok4 := items[0].Get("parameters")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok5 := v4.Get("required")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v5.Encode() != "[\"query\"]" {
		t.Fatal("assert failed: v5.Encode() != \"[\\\"query\\\"]\"")
	}
}
