package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_YtEnrich_YtEnrichChannelArgumentHandlingAcceptsHandlesAndPreservesSuppliedURLs(t *testing.T) {
	opts := ytEnrichArgs([]string{"--out", "first", "--out", "second", "channel-tabs", "--tab", "ShOrTs", "@a.b"})
	if !(opts.Out == "second" && opts.Tab == "shorts") {
		t.Fatal("assert failed: !(opts.Out == \"second\" && opts.Tab == \"shorts\")")
	}
	v, err := ytEnrichChannel(opts.Target, opts.Tab)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v, "") != "https://www.youtube.com/@a.b/shorts" {
		t.Fatal("assert failed: rt.Or(v, \"\") != \"https://www.youtube.com/@a.b/shorts\"")
	}
	v2, err := ytEnrichChannel("UC-example", "streams")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v2, "") != "https://www.youtube.com/channel/UC-example/streams" {
		t.Fatal("assert failed: rt.Or(v2, \"\") != \"https://www.youtube.com/channel/UC-example/streams\"")
	}
	v3, err := ytEnrichChannel("https://www.youtube.com/@a", "videos")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Or(v3, "") != "https://www.youtube.com/@a" {
		t.Fatal("assert failed: rt.Or(v3, \"\") != \"https://www.youtube.com/@a\"")
	}
	v4, err := ytEnrichChannel("@", "videos")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != nil {
		t.Fatal("assert failed: v4 != nil")
	}
	if rt.Try(ytEnrichChannel("@channel", "other")).Err == nil {
		t.Fatal("assert failed: rt.Try(ytEnrichChannel(\"@channel\", \"other\")).Err == nil")
	}
}

func Test_YtEnrich_YtEnrichBuildsALocalGeminiPlanWithoutSendingThePrompt(t *testing.T) {
	opts := ytEnrichArgs([]string{"gemini", "--model", "test", "abcdefghijk", "--dry-run", "--prompt", "List chapters"})
	plan, err := ytEnrichGemini(opts)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(plan, "state", "") == "dry_run" && boardDisplay(plan, "model", "") == "test") {
		t.Fatal("assert failed: !(boardDisplay(plan, \"state\", \"\") == \"dry_run\" && boardDisplay(plan, \"model\", \"\") == \"test\")")
	}
	if boardDisplay(plan, "video_url", "") != "https://www.youtube.com/watch?v=abcdefghijk" {
		t.Fatal("assert failed: boardDisplay(plan, \"video_url\", \"\") != \"https://www.youtube.com/watch?v=abcdefghijk\"")
	}
	if boardDisplay(plan, "prompt", "") != "List chapters" {
		t.Fatal("assert failed: boardDisplay(plan, \"prompt\", \"\") != \"List chapters\"")
	}
	if rt.Try(ytEnrichGemini(ytEnrichArgs([]string{"gemini", "invalid"}))).Err == nil {
		t.Fatal("assert failed: rt.Try(ytEnrichGemini(ytEnrichArgs([]string{\"gemini\", \"invalid\"}))).Err == nil")
	}
}

func Test_YtEnrich_YtEnrichSeparatesGlobalOutputFromRenderDirectoriesAndLinkInputs(t *testing.T) {
	opts := ytEnrichArgs([]string{"--out", "report.json", "render", "--diagrams-dir", "diagrams", "--items", "items.json", "--transcripts-dir", "captions", "--out-dir", "notes"})
	if !(opts.Out == "report.json" && opts.Items == "items.json" && opts.OutDir == "notes") {
		t.Fatal("assert failed: !(opts.Out == \"report.json\" && opts.Items == \"items.json\" && opts.OutDir == \"notes\")")
	}
	if !(opts.Diagrams == "diagrams" && opts.Transcripts == "captions") {
		t.Fatal("assert failed: !(opts.Diagrams == \"diagrams\" && opts.Transcripts == \"captions\")")
	}
	if !ytEnrichArgs([]string{"--out", "result"}).Missing {
		t.Fatal("assert failed: !ytEnrichArgs([]string{\"--out\", \"result\"}).Missing")
	}
	links := ytEnrichArgs([]string{"links", "--out", "file"})
	if !(links.Out == "" && len(links.Args) == 2) {
		t.Fatal("assert failed: !(links.Out == \"\" && len(links.Args) == 2)")
	}
}
