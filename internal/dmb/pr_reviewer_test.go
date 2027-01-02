package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrReviewer_SealedReviewValidatesCompletedIdentityContentAndToolRestrictions(t *testing.T) {
	raw := `{"type":"message_end","message":{"role":"assistant","provider":"local","model":"example","credentialId":"id","stopReason":"stop","content":[{"type":"text","text":"{\"findings\":[]}"}]}}`
	valid, err := prReviewEvents(raw, "local/example", []string{"id"})
	if err != nil {
		t.Fatal(err)
	}
	v, _ := valid.Get("findings")
	if !v.IsList() {
		t.Fatal("assert failed: !v.IsList()")
	}
	for _, invalid := range []string{rt.Replace(raw, "local", "other"), rt.Replace(raw, "stop\"", "length\""), rt.Replace(raw, "findings", "other"), rt.Replace(raw, "[]", "[{}]"), raw + "\n{\"type\":\"tool_start\"}", rt.Replace(raw, "\"text\"", "\"toolCall\"")} {
		if rt.Try(prReviewEvents(invalid, "local/example", []string{"id"})).Err == nil {
			t.Fatal("assert failed: rt.Try(prReviewEvents(invalid, \"local/example\", []string{\"id\"})).Err == nil")
		}
	}
}
