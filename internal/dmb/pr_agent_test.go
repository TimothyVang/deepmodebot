package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrAgent_SealedReviewRejectsAmbiguousOptionsAndNonfiniteCostsBeforeDispatch(t *testing.T) {
	for _, pair := range [][]string{[]string{"--timeout", "0"}, []string{"--max-cost", "NaN"}, []string{"--model", "duplicate"}, []string{"--expected-sha256", "abcdef"}} {
		if rt.Try(prAgentOptions([]string{"review-sealed", "--model", "a/b", "--diff", "file", pair[0], pair[1]})).Err == nil {
			t.Fatal("assert failed: rt.Try(prAgentOptions([]string{\"review-sealed\", \"--model\", \"a/b\", \"--diff\", \"file\", pair[0], pair[1]})).Err == nil")
		}
	}
	if rt.Try(prAgentOptions([]string{"preflight", "--model", "a/b", "--diff", "x"})).Err == nil {
		t.Fatal("assert failed: rt.Try(prAgentOptions([]string{\"preflight\", \"--model\", \"a/b\", \"--diff\", \"x\"})).Err == nil")
	}
	if rt.Try(prAgentOptions([]string{"check-oauth", "--agent-dir", "path", "--model", "a/b"})).Err != nil {
		t.Fatal("assert failed: rt.Try(prAgentOptions([]string{\"check-oauth\", \"--agent-dir\", \"path\", \"--model\", \"a/b\"})).Err != nil")
	}
}
