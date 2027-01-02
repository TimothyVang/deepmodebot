package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_YtRender_VideoRenderSelectsTheLatestSuccessfulMetadataAndSortsByDateThenID(t *testing.T) {
	lines := []string{`{"id":"abcdefghijk","title":"old"}`, `{"id":"abcdefghijk","title":"updated","state":"ok","date":"2024-02-29"}`, "malformed", `{"id":"abcdefghijk","state":"error"}`, `{"id":"ABCDEFGHIJK","date_text":"February 29, 2024"}`, `{"id":"ZZZZZZZZZZZ","state":"error","title":"first"}`, `{"id":"ZZZZZZZZZZZ","state":"error","title":null,"date_text":"Feb 29, 2023"}`, `{"id":"0123456789_","published":"2025-12-04T10:20Z"}`}
	items, err := ytRenderItems(strings.Join(lines, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !(len(items) == 4 && items[0].ID == "0123456789_") {
		t.Fatal("assert failed: !(len(items) == 4 && items[0].ID == \"0123456789_\")")
	}
	if !(items[1].ID == "ABCDEFGHIJK" && items[1].Date == "2024-02-29") {
		t.Fatal("assert failed: !(items[1].ID == \"ABCDEFGHIJK\" && items[1].Date == \"2024-02-29\")")
	}
	if !(items[2].Title == "updated" && items[2].State == "ok") {
		t.Fatal("assert failed: !(items[2].Title == \"updated\" && items[2].State == \"ok\")")
	}
	if !(items[3].Title == "ZZZZZZZZZZZ" && items[3].Date == "") {
		t.Fatal("assert failed: !(items[3].Title == \"ZZZZZZZZZZZ\" && items[3].Date == \"\")")
	}
	if ytSlugify("!!") != "video" {
		t.Fatal("assert failed: ytSlugify(\"!!\") != \"video\"")
	}
	if rt.Try(ytRenderItems("[bad")).Err == nil {
		t.Fatal("assert failed: rt.Try(ytRenderItems(\"[bad\")).Err == nil")
	}
}

func Test_YtRender_VideoRenderWritesLinkedNotesAndEscapesBothIndexes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	raw := `{"items":[{"id":"L1OBRtfPS34","state":"ok","title":"Good, \"Quoted\" | Title","date_text":"Oct 11, 2026","views_text":"1,234 views","likes":23,"chapters":[{"start_seconds":62,"title":"Intro"}],"companion_links":{"github":["https://github.com/a/b"]},"description":"A demo"}]}`
	if err := h.Fs.WriteText("/items.json", raw); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/tx"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/tx", "L1OBRtfPS34.json"), `{"items":[{"chapter":"Intro"},{"t":"0:05","x":"Hello world"}]}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(nativeJoin("/img", "L1OBRtfPS34")); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/img", "L1OBRtfPS34/thumbs_manifest.json"), `{"files":[{"file":"demo.jpg","kind":"still"}]}`); err != nil {
		t.Fatal(err)
	}
	result, err := ytRender(h, YtEnrichArgs{
		Items:       "/items.json",
		OutDir:      "/out",
		Transcripts: "/tx",
		Diagrams:    "/img",
		Missing:     true,
		Tab:         "videos",
		Model:       "gemini-2.5-flash",
		Prompt:      "Summarize this video with timestamps.",
	})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := result.Get("rendered_count")
	if !rt.Equal(v.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(1))")
	}
	csv, err := h.Fs.ReadText(boardDisplay(result, "index_csv", ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(csv, `2026-10-11,L1OBRtfPS34,"Good, ""Quoted"" | Title"`) {
		t.Fatal("assert failed: !strings.Contains(csv, `2026-10-11,L1OBRtfPS34,\"Good, \"\"Quoted\"\" | Title\"`)")
	}
	if !strings.Contains(csv, ",1234,23,ok,") {
		t.Fatal("assert failed: !strings.Contains(csv, \",1234,23,ok,\")")
	}
	index, err := h.Fs.ReadText(boardDisplay(result, "index_md", ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(index, "\\| Title") {
		t.Fatal("assert failed: !strings.Contains(index, \"\\\\| Title\")")
	}
	name := "2026-10-11_L1OBRtfPS34_good-quoted-title.md"
	note, err := h.Fs.ReadText(nativeJoin(nativeJoin("/out", "videos"), name))
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(note, "[1:02](") && strings.Contains(note, "&t=62s)")) {
		t.Fatal("assert failed: !(strings.Contains(note, \"[1:02](\") && strings.Contains(note, \"&t=62s)\"))")
	}
	if !(strings.Contains(note, "https://github.com/a/b") && strings.Contains(note, "A demo")) {
		t.Fatal("assert failed: !(strings.Contains(note, \"https://github.com/a/b\") && strings.Contains(note, \"A demo\"))")
	}
	if !(strings.Contains(note, "&t=5s) Hello world") && strings.Contains(note, "demo.jpg")) {
		t.Fatal("assert failed: !(strings.Contains(note, \"&t=5s) Hello world\") && strings.Contains(note, \"demo.jpg\"))")
	}
}

func Test_YtRender_VideoRenderRejectsUnsafeIDsBeforeCreatingOutput(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.WriteText("/items.json", `[{"id":"../abcdefgh"}]`); err != nil {
		t.Fatal(err)
	}
	if rt.Try(ytRender(h, YtEnrichArgs{
		Items:   "/items.json",
		OutDir:  "/out",
		Missing: true,
		Tab:     "videos",
		Model:   "gemini-2.5-flash",
		Prompt:  "Summarize this video with timestamps.",
	})).Err == nil {
		t.Fatal("assert failed: rt.Try(ytRender(h, YtEnrichArgs{\nItems: \"/items.json\",\nOutDir: \"/out\",\nMissing: true,\nTab: \"videos\",\nModel: \"gemini-2.5-flash\",\nPrompt: \"Summarize this video with timestamps.\",\n})).Err == nil")
	}
	if rt.Try(h.Fs.Stat("/out")).Err == nil {
		t.Fatal("assert failed: rt.Try(h.Fs.Stat(\"/out\")).Err == nil")
	}
}
