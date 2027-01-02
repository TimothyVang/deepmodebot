package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QualityAck_QualityAcknowledgmentMatchesFullPathsAndDeduplicatesBlockingOutliers(t *testing.T) {
	a := cqFunction("src/a.rs", "visit", 2, 5, 1, 4, CqMeasure{Cognitive: 25, Cyclomatic: 1, Npath: 1})
	b := cqFunction("other.rs", "visit", 7, 9, 0, 3, CqMeasure{Nesting: 4, Cyclomatic: 1, Npath: 1})
	one := cqCompare([]CqFunction{}, []CqFunction{a})
	v, err := cqAckTarget("visit", one)
	if err != nil {
		t.Fatal(err)
	}
	if v.Key != "src/a.rs::visit" {
		t.Fatal("assert failed: v.Key != \"src/a.rs::visit\"")
	}
	diff := cqCompare([]CqFunction{}, []CqFunction{a, b})
	v2, err := cqAckTarget(" src\\a.rs::visit ", diff)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Line != 2 {
		t.Fatal("assert failed: v2.Line != 2")
	}
	result := rt.Try(cqAckTarget("visit", diff))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	ambiguous := result.Err.(DbError)
	if !(strings.Contains(ambiguous.Message, "ambiguous --fn") && strings.Contains(ambiguous.Message, "src/a.rs::visit, other.rs::visit")) {
		t.Fatal("assert failed: !(strings.Contains(ambiguous.Message, \"ambiguous --fn\") && strings.Contains(ambiguous.Message, \"src/a.rs::visit, other.rs::visit\"))")
	}
	result2 := rt.Try(cqAckTarget("missing", diff))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	absent := result2.Err.(DbError)
	if !strings.HasSuffix(absent.Message, "(current candidates: other.rs::visit, src/a.rs::visit)") {
		t.Fatal("assert failed: !strings.HasSuffix(absent.Message, \"(current candidates: other.rs::visit, src/a.rs::visit)\")")
	}
}

func Test_QualityAck_QualityAcknowledgmentRejectsTrivialPassThroughsEvenWhenAlsoOutliers(t *testing.T) {
	wrapper := cqFunction("file.ts", "forward", 1, 1, 1, 1, CqMeasure{TrivialWrapper: true, Cognitive: 30, Cyclomatic: 1, Npath: 1})
	diff := cqCompare([]CqFunction{}, []CqFunction{wrapper})
	result := rt.Try(cqAckTarget("forward", diff))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(DbError)
	if !strings.Contains(errValue.Message, "cannot be acknowledged") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"cannot be acknowledged\")")
	}
	result2 := rt.Try(cqAckTarget("none", cqCompare([]CqFunction{}, []CqFunction{})))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	missing := result2.Err.(DbError)
	if !strings.HasSuffix(missing.Message, "(no regressions or outliers in current diff)") {
		t.Fatal("assert failed: !strings.HasSuffix(missing.Message, \"(no regressions or outliers in current diff)\")")
	}
}

func Test_QualityAck_QualityAcknowledgmentWritesAVerifiableRecordAndResetsATamperedLedger(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	root := "/repo"
	if err := h.Fs.MakeDirAll(root); err != nil {
		t.Fatal(err)
	}
	target := cqAckFunction(cqFunction("a.rs", "scan", 2, 9, 1, 8, CqMeasure{Cognitive: 20, Cyclomatic: 1, Npath: 1}))
	reason, err := cqValidateReason("Keep nested transitions atomic during recovery")
	if err != nil {
		t.Fatal(err)
	}
	first, err := cqSaveAck(h, root, target, reason)
	if err != nil {
		t.Fatal(err)
	}
	saved, tampered := cqAcks(h, root)
	if !(!tampered && saved.Len() == 1) {
		t.Fatal("assert failed: !(!tampered && saved.Len() == 1)")
	}
	v, ok := saved.Get("a.rs::scan")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.AckSha256 != first.AckSha256 {
		t.Fatal("assert failed: v.AckSha256 != first.AckSha256")
	}
	v2, err := cqAckOutput(first, true)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := jsonx.Parse(v2)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok2 := payload.Get("ok")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v3.AsBool(), new(true))")
	}
	v4, err := cqAckOutput(first, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v4, "Acknowledged a.rs::scan (metrics=cognitive:20,") {
		t.Fatal("assert failed: !strings.HasPrefix(v4, \"Acknowledged a.rs::scan (metrics=cognitive:20,\")")
	}
	v5, err := cqStateDir(h, root, false)
	if err != nil {
		t.Fatal(err)
	}
	path := nativeJoin(v5, "acks.json")
	original, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(path, rt.Replace(original, "nested", "forged")); err != nil {
		t.Fatal(err)
	}
	_, invalid := cqAcks(h, root)
	if !invalid {
		t.Fatal("assert failed: !invalid")
	}
	other := cqAckFunction(cqFunction("b.rs", "scan", 5, 10, 2, 6, CqMeasure{Nesting: 5, Cyclomatic: 1, Npath: 1}))
	if _, err := cqSaveAck(h, root, other, reason); err != nil {
		t.Fatal(err)
	}
	updated, bad := cqAcks(h, root)
	if !(!bad && updated.Len() == 1 && updated.Has("b.rs::scan")) {
		t.Fatal("assert failed: !(!bad && updated.Len() == 1 && updated.Has(\"b.rs::scan\"))")
	}
}
