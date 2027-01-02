package dmb

import (
	"strconv"
	"strings"
	"testing"
)

func Test_WorldCopy_TheReadinessAnswerMustBeAGoodOrMovedStatus(t *testing.T) {
	if !(worldGoodStatus([]byte("HTTP/1.1 200")) && worldGoodStatus([]byte("HTTP/1.0 302"))) {
		t.Fatal("assert failed: !(worldGoodStatus([]byte(\"HTTP/1.1 200\")) && worldGoodStatus([]byte(\"HTTP/1.0 302\")))")
	}
	if !(!worldGoodStatus([]byte("HTTP/1.1 503")) && !worldGoodStatus([]byte("HTTP/1.1"))) {
		t.Fatal("assert failed: !(!worldGoodStatus([]byte(\"HTTP/1.1 503\")) && !worldGoodStatus([]byte(\"HTTP/1.1\")))")
	}
}

func Test_WorldCopy_AFailedStartShowsTheEndOfTheLog(t *testing.T) {
	var lines []string
	for i := range 20 {
		lines = append(lines, "line "+strconv.Itoa(i))
	}
	end := worldLogEnd(strings.Join(lines, "\n"))
	if !(strings.HasPrefix(end, "line 5\n") && strings.HasSuffix(end, "line 19")) {
		t.Fatal("assert failed: !(strings.HasPrefix(end, \"line 5\\n\") && strings.HasSuffix(end, \"line 19\"))")
	}
}
