package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeEventsImpact_ImpactConfidenceRequiresASingleFinalMarkerAndNormalizesDecimalDigits(t *testing.T) {
	if !rt.Equal(impactConfidence("reply\u2028DMB_CONFIDENCE=0.٥０\n"), new(float64(0.5))) {
		t.Fatal("assert failed: !rt.Equal(impactConfidence(\"reply\\u2028DMB_CONFIDENCE=0.٥０\\n\"), new(float64(0.5)))")
	}
	if !rt.Equal(impactConfidence("DMB_CONFIDENCE=1.00"), new(float64(1.0))) {
		t.Fatal("assert failed: !rt.Equal(impactConfidence(\"DMB_CONFIDENCE=1.00\"), new(float64(1.0)))")
	}
	for _, value := range []string{"0.", "1.01", "0.3e0", "0.2\nother", "1\nDMB_CONFIDENCE=1"} {
		if impactConfidence("DMB_CONFIDENCE="+value) != nil {
			t.Fatal("assert failed: impactConfidence(\"DMB_CONFIDENCE=\" + value) != nil")
		}
	}
}

func Test_OutcomeEventsImpact_ImpactTraceReportsUsageAndConfidenceAlongsideTheReply(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/run"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/run/events.jsonl", `{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"DMB_CONFIDENCE=0.5"}],"usage":{"totalTokens":6}}}`); err != nil {
		t.Fatal(err)
	}
	packet, err := impactTrace(h, "/repo", []string{"run"})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := packet.At(5)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v, dlReal(0.5)) {
		t.Fatal("assert failed: !rt.Equal(v, dlReal(0.5))")
	}
	v2, ok2 := packet.At(4)
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := v2.Get("tokens")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3, cockpitNum(6)) {
		t.Fatal("assert failed: !rt.Equal(v3, cockpitNum(6))")
	}
}
