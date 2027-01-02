package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_YtLinksTime_VideoMetadataPreservesChapterOrderDistinctTitlesAndOriginalTimestamps(t *testing.T) {
	chapters := ytChapters("hello\n0:00 Intro\n• 01:30 — Second\r\n- 1:02:03|Hour\n0:00 Intro\n0:00 Alternative\nnot 0:01 text")
	expected, err := jsonx.Parse(`[{"time":"0:00","start_seconds":0,"title":"Intro"},{"time":"01:30","start_seconds":90,"title":"Second"},{"time":"1:02:03","start_seconds":3723,"title":"Hour"},{"time":"0:00","start_seconds":0,"title":"Alternative"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(chapters, expected) {
		t.Fatal("assert failed: !evalJSONEqual(chapters, expected)")
	}
	if !(rt.Equal(ytTimestamp("3:99"), new(279)) && ytTimestamp("12") == nil) {
		t.Fatal("assert failed: !(rt.Equal(ytTimestamp(\"3:99\"), new(279)) && ytTimestamp(\"12\") == nil)")
	}
	if !(ytMmss(3723) == "1:02:03" && ytMmss(63) == "1:03") {
		t.Fatal("assert failed: !(ytMmss(3723) == \"1:02:03\" && ytMmss(63) == \"1:03\")")
	}
	thumbs := ytThumbnails("L1OBRtfPS34")
	if !(len(ompKeys(thumbs)) == 6 && boardDisplay(thumbs, "keyframe_3", "") == "https://i.ytimg.com/vi/L1OBRtfPS34/hq3.jpg") {
		t.Fatal("assert failed: !(len(ompKeys(thumbs)) == 6 && boardDisplay(thumbs, \"keyframe_3\", \"\") == \"https://i.ytimg.com/vi/L1OBRtfPS34/hq3.jpg\")")
	}
}
