package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_YtParseTests_OfflineWatchPageMergesRendererAndPlayerFieldsAndDerivesDescriptionChapters(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	html := `<script>var ytInitialData = {"contents":{"twoColumnWatchNextResults":{"results":{"results":{"contents":[
            {"videoPrimaryInfoRenderer":{"title":{"runs":[{"text":"Code "},{"text":"Review"}]},"dateText":{"simpleText":"Oct 11, 2026"},"viewCount":{"videoViewCountRenderer":{"viewCount":{"simpleText":"1,234 views"}}},"likeCountIfLikedNumber":10}},
            {"videoSecondaryInfoRenderer":{"attributedDescription":{"content":"0:00 Intro\n1:30 Architecture\nRepo: https://github.com/a/b"}}}
        ]}}}}}; window["ytInitialPlayerResponse"] = {"videoDetails":{"title":"fallback","author":"Test } \"Owner\"","lengthSeconds":"105"},"captions":{"playerCaptionsTracklistRenderer":{"captionTracks":[{}]}}};</script>`
	parsed, err := ytWatchHTML(h, "abcdefghijk", html)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(parsed, "title", "") != "Code Review" {
		t.Fatal("assert failed: boardDisplay(parsed, \"title\", \"\") != \"Code Review\"")
	}
	if boardDisplay(parsed, "channel_name", "") != "Test } \"Owner\"" {
		t.Fatal("assert failed: boardDisplay(parsed, \"channel_name\", \"\") != \"Test } \\\"Owner\\\"\"")
	}
	if boardDisplay(parsed, "date", "") != "Oct 11, 2026" {
		t.Fatal("assert failed: boardDisplay(parsed, \"date\", \"\") != \"Oct 11, 2026\"")
	}
	if boardDisplay(parsed, "views_text", "") != "1,234 views" {
		t.Fatal("assert failed: boardDisplay(parsed, \"views_text\", \"\") != \"1,234 views\"")
	}
	v, ok := parsed.Get("length_seconds")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, cockpitNum(105)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(105))")
	}
	v2, ok2 := parsed.Get("likes")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, cockpitNum(10)) {
		t.Fatal("assert failed: !rt.Equal(v2, cockpitNum(10))")
	}
	if !mcpBool(parsed, "has_captions") {
		t.Fatal("assert failed: !mcpBool(parsed, \"has_captions\")")
	}
	chapters := rulesRows(parsed, "chapters")
	if len(chapters) != 2 {
		t.Fatal("assert failed: len(chapters) != 2")
	}
	v3, ok3 := chapters[1].Get("start_seconds")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3, cockpitNum(90)) {
		t.Fatal("assert failed: !rt.Equal(v3, cockpitNum(90))")
	}
	if !rt.Equal(ytPath(parsed, "companion_links/github"), modelList([]string{"https://github.com/a/b"})) {
		t.Fatal("assert failed: !rt.Equal(ytPath(parsed, \"companion_links/github\"), modelList([]string{\"https://github.com/a/b\"}))")
	}
}

func Test_YtParseTests_WatchMetadataSupportsBothMetaOrdersDuplicateMarkersAndExplicitBlockedStates(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	html := `<meta property="og:title" content="A &amp; B"><meta content="0:00 Intro" name="description"><script>var ytInitialData = {"markers":[{"macroMarkersListItemRenderer":{"timeDescription":"1:02","title":"Part"}},{"macroMarkersListItemRenderer":{"timeDescription":"1:02","title":"Part"}}]};</script>`
	row, err := ytWatchHTML(h, "abcdefghijk", html)
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(row, "title", "") == "A & B" && boardDisplay(row, "description", "") == "0:00 Intro") {
		t.Fatal("assert failed: !(boardDisplay(row, \"title\", \"\") == \"A & B\" && boardDisplay(row, \"description\", \"\") == \"0:00 Intro\")")
	}
	chapters := rulesRows(row, "chapters")
	if len(chapters) != 1 {
		t.Fatal("assert failed: len(chapters) != 1")
	}
	v, ok := chapters[0].Get("start_seconds")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, cockpitNum(62)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(62))")
	}
	result := rt.Try(ytWatchHTML(h, "abcdefghijk", "LOGIN_REQUIRED"))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errorValue := result.Err.(YtError)
	if boardDisplay(errorValue.Blocked, "reason", "") != "bot_or_login_wall" {
		t.Fatal("assert failed: boardDisplay(errorValue.Blocked, \"reason\", \"\") != \"bot_or_login_wall\"")
	}
	if rt.Try(ytWatchHTML(h, "abcdefghijk", "<title>alone</title>")).Err == nil {
		t.Fatal("assert failed: rt.Try(ytWatchHTML(h, \"abcdefghijk\", \"<title>alone</title>\")).Err == nil")
	}
}

func Test_YtParseTests_WatchDescriptionIdentity(t *testing.T) {
	h := &Host{Host: sys.Host{Clock: sys.FixedClock()}}
	shown := `<script>var ytInitialData = {"contents":{"twoColumnWatchNextResults":{"results":{"results":{"contents":[{"videoSecondaryInfoRenderer":{"attributedDescription":{"content":"github.com/a/lo..."}}}]}}}}};`
	for _, tc := range []struct {
		player, description, source string
	}{
		{`{"videoId":"abcdefghijk","shortDescription":"https://github.com/a/long"}`, "https://github.com/a/long", "matched-player"},
		{`{"videoId":"abcdefghijk","shortDescription":""}`, "", "matched-player"},
		{`{}`, "github.com/a/lo...", "displayed-partial"},
	} {
		row, err := ytWatchHTML(h, "abcdefghijk", shown+` window["ytInitialPlayerResponse"] = {"videoDetails":`+tc.player+`};</script>`)
		if err != nil || boardDisplay(row, "description", "missing") != tc.description ||
			boardDisplay(row, "description_source", "") != tc.source || mcpBool(row, "description_complete") != (tc.source == "matched-player") {
			t.Fatalf("%s: %v, %v", tc.player, row, err)
		}
	}
	if _, err := ytWatchHTML(h, "abcdefghijk", shown+` window["ytInitialPlayerResponse"] = {"videoDetails":{"videoId":"zzzzzzzzzzz"}};</script>`); err == nil {
		t.Fatal("accepted another video's player")
	}
}

func Test_YtParseTests_ChannelParserDeduplicatesLockupAndVideoRenderersAndWithholdsWrongTabItems(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	html := `var ytInitialData={"metadata":{"channelMetadataRenderer":{"externalId":"UCfixture","title":"Demo"}},"contents":{"twoColumnBrowseResultsRenderer":{"tabs":[{"tabRenderer":{"selected":true,"title":"Videos","content":[
            {"lockupViewModel":{"contentId":"abcdefghijk","metadata":{"lockupMetadataViewModel":{"title":{"content":"Demo"}}},"row":{"thumbnailBadgeViewModel":{"text":"45:18"}}}},
            {"videoRenderer":{"videoId":"abcdefghijk"}},{"videoRenderer":{"videoId":"invalid"}}
        ]}}]}}};`
	row, err := ytChannelHTML(h, html, "videos", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !(mcpBool(row, "tab_verified") && boardDisplay(row, "channel_id", "") == "UCfixture") {
		t.Fatal("assert failed: !(mcpBool(row, \"tab_verified\") && boardDisplay(row, \"channel_id\", \"\") == \"UCfixture\")")
	}
	items := rulesRows(row, "items")
	if !(len(items) == 1 && boardDisplay(items[0], "duration_text", "") == "45:18") {
		t.Fatal("assert failed: !(len(items) == 1 && boardDisplay(items[0], \"duration_text\", \"\") == \"45:18\")")
	}
	wrong, err := ytChannelHTML(h, html, "shorts", "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !(!mcpBool(wrong, "tab_verified") && len(rulesRows(wrong, "items")) == 0) {
		t.Fatal("assert failed: !(!mcpBool(wrong, \"tab_verified\") && len(rulesRows(wrong, \"items\")) == 0)")
	}
	v, ok := wrong.Get("unverified_fallback_count")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, cockpitNum(1)) {
		t.Fatal("assert failed: !rt.Equal(v, cockpitNum(1))")
	}
}

func Test_YtParseTests_OfflineAtomParserTakesTheFirstFieldPerEntryAndIgnoresMissingIDs(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	feed := ytAtom(h, "<feed><entry>\n<yt:videoId>abcdefghijk</yt:videoId><title>A &amp; B</title><title>C</title>\n<media:description>notes</media:description></entry><entry><title>skip</title></entry></feed>")
	rows := rulesRows(feed, "items")
	if !(len(rows) == 1 && boardDisplay(rows[0], "title", "") == "A & B") {
		t.Fatal("assert failed: !(len(rows) == 1 && boardDisplay(rows[0], \"title\", \"\") == \"A & B\")")
	}
	if boardDisplay(rows[0], "description", "") != "notes" {
		t.Fatal("assert failed: boardDisplay(rows[0], \"description\", \"\") != \"notes\"")
	}
	v, ok := rows[0].Get("updated")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
}
