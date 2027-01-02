package dmb

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_PrFrame_PRFramesKeepTheLastThreeTurnsDisplayScoreAndCarryTheNewestCommentForward(t *testing.T) {
	thread, err := jsonx.Parse(`{"label":"PR #9","kind":"pr","state":"merged","title":"Cleanup","url":"local","turns":[{"id":1},{"id":2},{"id":3},{"id":4,"kind":"reviewer","name":"Reviewer","head":"0123456789","time":"2026-01-01T12:30:00Z","lines":["OK"],"after":{"merged":true,"open":1,"peak":2,"votes":["PASS","FAIL",null]}}]}`)
	if err != nil {
		thread = jsonx.Value{}
	}
	threads := []jsonx.Value{thread}
	rows := ptFrameLines(threads, 0, nil, 80, PtModeAscii)
	text := strings.Join(rows, "\n")
	if !(!strings.Contains(text, "TURN 1/4") && strings.Contains(text, "TURN 2/4") && strings.Contains(text, "TURN 4/4")) {
		t.Fatal("assert failed: !(!strings.Contains(text, \"TURN 1/4\") && strings.Contains(text, \"TURN 2/4\") && strings.Contains(text, \"TURN 4/4\"))")
	}
	if !(strings.Contains(text, "VOTE *xo") && strings.Contains(text, "MERGED") && strings.Contains(text, "OPEN ##############..............")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"VOTE *xo\") && strings.Contains(text, \"MERGED\") && strings.Contains(text, \"OPEN ##############..............\"))")
	}
	if !(strings.Contains(text, "@0123456") && strings.Contains(text, "12:30")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"@0123456\") && strings.Contains(text, \"12:30\"))")
	}
	if rows[len(rows)-1] != "arena: newest comment 4 (next: --since 4)" {
		t.Fatal("assert failed: rows[len(rows) - 1] != \"arena: newest comment 4 (next: --since 4)\"")
	}
	empty := ptFrameLines(threads, 4, nil, 80, PtModeMono)
	if !(len(empty) == 2 && empty[0] == "arena: no bot turns since 4") {
		t.Fatal("assert failed: !(len(empty) == 2 && empty[0] == \"arena: no bot turns since 4\")")
	}
	last := ptFrameLines(threads, 3, nil, 60, PtModeMono)
	if !(len(last) == 25 && strings.Contains(last[20], "TURN 4/4")) {
		t.Fatal("assert failed: !(len(last) == 25 && strings.Contains(last[20], \"TURN 4/4\"))")
	}
	for i := 2; i < 23; i++ {
		if utf8.RuneCountInString(last[i]) != 60 {
			t.Fatal("assert failed: utf8.RuneCountInString(last[i]) != 60")
		}
	}
}
