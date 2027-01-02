package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ResearchSocial_XLinksKeepOnlyRealPostAddresses(t *testing.T) {
	links := rhXLinks("see https://x.com/sample_user/status/21?s=20 http://www.twitter.com/A_b/status/7/photo/1 https://x.com/sample_user https://x.com.evil.test/a/status/9 https://x.com/a/status/9z")
	if !rt.Equal(links, []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "sample_user", B: "21"}, rt.Tuple2[string, string]{A: "A_b", B: "7"}}) {
		t.Fatal("assert failed: !rt.Equal(links, []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: \"sample_user\", B: \"21\"}, rt.Tuple2[string, string]{A: \"A_b\", B: \"7\"}})")
	}
}

func Test_ResearchSocial_XPostsAreConfirmedByIdAndAuthor(t *testing.T) {
	raw, err := jsonx.Parse(`{"code":200,"tweet":{"id":"21","text":"First\nline","created_timestamp":1793300102,"likes":5,"replies":2,"author":{"screen_name":"Sample_User"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	hit, err := rhParseX(raw, "sample_user", "21")
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(hit, "published", "") == "2026-10-29" && boardDisplay(hit, "summary", "") == "First line") {
		t.Fatal("assert failed: !(boardDisplay(hit, \"published\", \"\") == \"2026-10-29\" && boardDisplay(hit, \"summary\", \"\") == \"First line\")")
	}
	if !(boardDisplay(hit, "evidence_hint", "") == "docs-only" && boardDisplay(hit, "extra", "") == "likes=5 replies=2") {
		t.Fatal("assert failed: !(boardDisplay(hit, \"evidence_hint\", \"\") == \"docs-only\" && boardDisplay(hit, \"extra\", \"\") == \"likes=5 replies=2\")")
	}
	other, err := rhParseX(raw, "someone", "21")
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(other, "evidence_hint", "") == "unverified" && strings.Contains(boardDisplay(other, "extra", ""), "author differs")) {
		t.Fatal("assert failed: !(boardDisplay(other, \"evidence_hint\", \"\") == \"unverified\" && strings.Contains(boardDisplay(other, \"extra\", \"\"), \"author differs\"))")
	}
	if rt.Try(rhParseX(raw, "sample_user", "22")).Err == nil {
		t.Fatal("assert failed: rt.Try(rhParseX(raw, \"sample_user\", \"22\")).Err == nil")
	}
	v, err := jsonx.Parse(`{"code":404,"tweet":null}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(rhParseX(v, "sample_user", "21")).Err == nil {
		t.Fatal("assert failed: rt.Try(rhParseX(v, \"sample_user\", \"21\")).Err == nil")
	}
}
