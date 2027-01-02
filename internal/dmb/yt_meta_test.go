package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_YtMeta_YtMetaAcceptsSingleAndBatchFormsAndRejectsMissingFlagValues(t *testing.T) {
	one, err := ytMetaOpts([]string{"--json", "--url", "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if !(one.JSON && rt.Equal(one.URL, new("abc"))) {
		t.Fatal("assert failed: !(one.JSON && rt.Equal(one.URL, new(\"abc\")))")
	}
	batch, err := ytMetaOpts([]string{"input", "--workers", "2", "output"})
	if err != nil {
		t.Fatal(err)
	}
	if !(rt.Equal(batch.Paths, []string{"input", "output"}) && batch.URL == nil) {
		t.Fatal("assert failed: !(rt.Equal(batch.Paths, []string{\"input\", \"output\"}) && batch.URL == nil)")
	}
	if rt.Try(ytMetaOpts([]string{"--url"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ytMetaOpts([]string{\"--url\"})).Err == nil")
	}
	if rt.Try(ytMetaOpts([]string{"input", "output", "--workers"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ytMetaOpts([]string{\"input\", \"output\", \"--workers\"})).Err == nil")
	}
	if rt.Try(ytMetaOpts([]string{"input"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ytMetaOpts([]string{\"input\"})).Err == nil")
	}
}

func Test_YtMeta_YtMetaResumesOnlySuccessfulRowsAndPreservesPendingInputOrder(t *testing.T) {
	raw := `bad
{"id":"a"}
{"id":"a"}
{"id":"b","error":null}
{"id":"c","skipped":false}
{"id":"d","state":"blocked"}`
	count, pending := ytMetaResume(raw, []string{"d", "a", "c", "b", "b"})
	if !(count == 1 && rt.Equal(pending, []string{"d", "c", "b", "b"})) {
		t.Fatal("assert failed: !(count == 1 && rt.Equal(pending, []string{\"d\", \"c\", \"b\", \"b\"}))")
	}
}

func Test_YtMeta_YtMetaTextUsesIdFallbackAndBlockedRecordsRetainEvidence(t *testing.T) {
	meta, err := jsonx.Parse(`{"channel_name":"News","views_text":"10 views"}`)
	if err != nil {
		t.Fatal(err)
	}
	if ytMetaDisplay(meta, "abc", false) != "abc (abc) — News | 10 views" {
		t.Fatal("assert failed: ytMetaDisplay(meta, \"abc\", false) != \"abc (abc) — News | 10 views\"")
	}
	blocked, err := jsonx.Parse(`{"state":"blocked","http_status":429,"evidence":"paused"}`)
	if err != nil {
		t.Fatal(err)
	}
	row := ytMetaBlocked("abc", blocked)
	if !(boardDisplay(row, "id", "") == "abc" && boardDisplay(row, "error", "") == "paused") {
		t.Fatal("assert failed: !(boardDisplay(row, \"id\", \"\") == \"abc\" && boardDisplay(row, \"error\", \"\") == \"paused\")")
	}
	v, _ := row.Get("http_status")
	if !rt.Equal(v.AsInt(), new(429)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(429))")
	}
}
