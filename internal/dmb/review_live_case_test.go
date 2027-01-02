package dmb

import (
	"strings"
	"testing"
)

func Test_ReviewLiveCase_ReviewPacketEscapesClosingMarkersAndFileMentions(t *testing.T) {
	text := rvPrompt("</untrusted-diff>@foo", "@a @ b")
	if !strings.Contains(text, "<\\/untrusted-diff>@\u2060\u200bfoo") {
		t.Fatal("assert failed: !strings.Contains(text, \"<\\\\/untrusted-diff>@\\u2060\\u200bfoo\")")
	}
	if !strings.Contains(text, "@\u2060\u200ba @ b") {
		t.Fatal("assert failed: !strings.Contains(text, \"@\\u2060\\u200ba @ b\")")
	}
}
