package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_YtLinks_VideoMetadataReadsBareIDsShortLinksWatchQueryValuesAndPathVariants(t *testing.T) {
	id := "L1OBRtfPS34"
	for _, raw := range []string{id, "https://www.youtube.com/watch?v=" + id + "&t=42s", "https://youtu.be/" + id, "https://www.youtube.com/shorts/" + id, "https://www.youtube.com/live/" + id + "?feature=share", "https://youtube.com/embed/" + id, "https://youtube.com/watch?v=bad&v=%4C1OBRtfPS34"} {
		v, err := ytVideoID(raw)
		if err != nil {
			t.Fatal(err)
		}
		if v != id {
			t.Fatal("assert failed: v != id")
		}
	}
	if rt.Try(ytVideoID("https://example.org/watch?v="+id)).Err == nil {
		t.Fatal("assert failed: rt.Try(ytVideoID(\"https://example.org/watch?v=\" + id)).Err == nil")
	}
	if !(ytValidID("A-B_0123456") && !ytValidID("ABCDEFGHIJ!")) {
		t.Fatal("assert failed: !(ytValidID(\"A-B_0123456\") && !ytValidID(\"ABCDEFGHIJ!\"))")
	}
}

func Test_YtLinks_VideoCompanionLinksDecodeRedirectsPrioritizeExtrasAndDeduplicateCleanedURLs(t *testing.T) {
	body := "Code: https://www.youtube.com/redirect?q=https%3A%2F%2Fgithub.com%2Fowner%2Frepo&v=L1OBRtfPS34 https://github.com/owner/repo. Board: https://www.tldraw.com/f/abc123 Slides: https://speakerdeck.com/foo/bar Paper: https://arxiv.org/abs/2501.00001 Pod: https://podcasts.apple.com/us/podcast/test/id123 Ignore: https://www.youtube.com/watch?v=L1OBRtfPS34"
	links := ytLinks([]string{body}, []string{"https://gitlab.com/team/repo", "https://docs.google.com/document/d/notes", "https://x.com/test"})
	if !rt.Equal(cockpitStrings(links, "github"), []string{"https://gitlab.com/team/repo", "https://github.com/owner/repo"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(links, \"github\"), []string{\"https://gitlab.com/team/repo\", \"https://github.com/owner/repo\"})")
	}
	for _, key := range []string{"canvas", "slides", "paper", "podcast", "docs_or_web", "social"} {
		if len(cockpitStrings(links, key)) != 1 {
			t.Fatal("assert failed: len(cockpitStrings(links, key)) != 1")
		}
	}
	if strings.Contains(links.Encode(), "youtube.com") {
		t.Fatal("assert failed: strings.Contains(links.Encode(), \"youtube.com\")")
	}
	if !rt.Equal(ytCategory("https://example.org/Slides.PDF?download=1"), new("slides")) {
		t.Fatal("assert failed: !rt.Equal(ytCategory(\"https://example.org/Slides.PDF?download=1\"), new(\"slides\"))")
	}
}
