package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Ingest_SessionPromptsFollowKeyOrderAndSkipNonTextOrShortFields(t *testing.T) {
	if ingestPrompt(`{"prompt":"tiny","text":[],"content":" valid prompt ","user_input":"later"}`) != "valid prompt" {
		t.Fatal("assert failed: ingestPrompt(`{\"prompt\":\"tiny\",\"text\":[],\"content\":\" valid prompt \",\"user_input\":\"later\"}`) != \"valid prompt\"")
	}
	if ingestPrompt("invalid") != "" {
		t.Fatal("assert failed: ingestPrompt(\"invalid\") != \"\"")
	}
}

func Test_Ingest_IngestionCountsUnterminatedLinesStopsAt5001AndOnlySearchesTheFirst40Events(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var text strings.Builder
	for range 40 {
		text.WriteString("\n")
	}
	text.WriteString(`{"text":"too late"}`)
	if err := h.Fs.WriteText("/events", text.String()); err != nil {
		t.Fatal(err)
	}
	count, prompt := ingestSummary(h, "/events")
	if !(count == 41 && prompt == "") {
		t.Fatal("assert failed: !(count == 41 && prompt == \"\")")
	}
	for range 5002 {
		text.WriteString("\n")
	}
	if err := h.Fs.WriteText("/events", text.String()); err != nil {
		t.Fatal(err)
	}
	limit, _ := ingestSummary(h, "/events")
	if limit != 5001 {
		t.Fatal("assert failed: limit != 5001")
	}
}

func Test_Ingest_IngestionTruncatesAtAUTF8BoundaryEvenAcrossReads(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	var prefixValue strings.Builder
	for range 219 {
		prefixValue.WriteString("a")
	}
	var spaces strings.Builder
	for range 65522 {
		spaces.WriteString(" ")
	}
	if err := h.Fs.WriteText("/events", `{"prompt":"`+spaces.String()+prefixValue.String()+"🙂\"}\n"); err != nil {
		t.Fatal(err)
	}
	count, prompt := ingestSummary(h, "/events")
	if !(count == 1 && prompt == prefixValue.String()+"...") {
		t.Fatal("assert failed: !(count == 1 && prompt == prefixValue.String() + \"...\")")
	}
}
