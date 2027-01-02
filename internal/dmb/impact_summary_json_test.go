package dmb

import (
	"encoding/hex"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactSummaryJSON_ImpactReviewDigestKeepsLegacyUnicodeAndExponentSpelling(t *testing.T) {
	value, err := jsonx.Parse("{\"évidence\":[1e-7,1e16,1e-4,-0.0,1.0]}")
	if err != nil {
		t.Fatal(err)
	}
	expected := "{\"évidence\":[1e-07,1e+16,0.0001,-0.0,1.0]}"
	if impactCanonical(value, false, false) != expected {
		t.Fatal("assert failed: impactCanonical(value, false, false) != expected")
	}
	if reviewScoreDigest(value) != hex.EncodeToString(rt.SHA256([]byte(expected))) {
		t.Fatal("assert failed: reviewScoreDigest(value) != hex.EncodeToString(rt.SHA256([]byte(expected)))")
	}
	if impactCanonical(value, true, false) != `{"\u00e9vidence": [1e-07, 1e+16, 0.0001, -0.0, 1.0]}` {
		t.Fatal("assert failed: impactCanonical(value, true, false) != `{\"\\u00e9vidence\": [1e-07, 1e+16, 0.0001, -0.0, 1.0]}`")
	}
}
