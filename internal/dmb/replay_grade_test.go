package dmb

import (
	"testing"
)

func Test_ReplayGrade_ReplayDigestsNormalizeTAPDurationsWithoutMaskingOtherValues(t *testing.T) {
	a := `ok 1 - win
  duration_ms: 0.25
  ...
# duration_ms 123.5
`
	b := "ok 1 - win\n  duration_ms: 44\n  ...\n# duration_ms 3"
	if replayHashOutput(a) != replayHashOutput(b) {
		t.Fatal("assert failed: replayHashOutput(a) != replayHashOutput(b)")
	}
	if replayHashOutput("duration_ms: 1 sec") == replayHashOutput("duration_ms: 2 sec") {
		t.Fatal("assert failed: replayHashOutput(\"duration_ms: 1 sec\") == replayHashOutput(\"duration_ms: 2 sec\")")
	}
	if replayHashOutput("test duration_ms: 1") == replayHashOutput("test duration_ms: 2") {
		t.Fatal("assert failed: replayHashOutput(\"test duration_ms: 1\") == replayHashOutput(\"test duration_ms: 2\")")
	}
}
