package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LedgerContract_LedgerContractValidatesMetricFloorsNormalizedKeysAndDuplicateAssignments(t *testing.T) {
	values, err := ledgerThresholds([]string{" Min-IOU=0.8, loss=0,minimum-clip-score=.15 ", "min_iou=.7,min_iou=.8,psnr=10"})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := values.Get("min_iou")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != 0.8 {
		t.Fatal("assert failed: v != 0.8")
	}
	v2, ok2 := values.Get("loss")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != 0.0 {
		t.Fatal("assert failed: v2 != 0.0")
	}
	v3, ok3 := values.Get("minimum_clip_score")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3 != 0.15 {
		t.Fatal("assert failed: v3 != 0.15")
	}
	for _, raw := range []string{"min_iou=0.01", "iou=.49", "gate-min-custom=0", "clip=.149", "score=.049", "psnr=9", "cov-fail-under=49", "min_protrusion=0.01", "foo=NaN", "max_latency=+inf", "x=1e9999", "missing", "min_ssim=not-a-number"} {
		if rt.Try(ledgerThresholds([]string{raw})).Err == nil {
			t.Fatal("assert failed: rt.Try(ledgerThresholds([]string{raw})).Err == nil")
		}
	}
}

func Test_LedgerContract_LedgerContractNormalizesRequiredPathsAndRejectsPlaceholderProducers(t *testing.T) {
	v, err := ledgerRequired([]string{"./out.png,a\\b.png", "out.png,/out.png"}, false)
	if err != nil {
		t.Fatal(err)
	}
	if jsonx.Encode(v) != `["a/b.png","out.png"]` {
		t.Fatal("assert failed: jsonx.Encode(v) != `[\"a/b.png\",\"out.png\"]`")
	}
	v2, err := ledgerRequired([]string{"z,a,z"}, true)
	if err != nil {
		t.Fatal(err)
	}
	if jsonx.Encode(v2) != `["a","z"]` {
		t.Fatal("assert failed: jsonx.Encode(v2) != `[\"a\",\"z\"]`")
	}
	if rt.Try(ledgerRequired([]string{"spark-node,MoCk"}, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(ledgerRequired([]string{\"spark-node,MoCk\"}, true)).Err == nil")
	}
	if rt.Try(ledgerRequired([]string{"blender-primitives"}, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(ledgerRequired([]string{\"blender-primitives\"}, true)).Err == nil")
	}
}

func Test_LedgerContract_LedgerContractPublicKeysPreserveProducerNamesAndValidateExplicitEntries(t *testing.T) {
	keys, err := ledgerPubkeys([]string{"Spark-Node=" + rt.AsciiUpper(ledgerDefaultKey)})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := keys.Get("dgx-spark")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != ledgerDefaultKey {
		t.Fatal("assert failed: v != ledgerDefaultKey")
	}
	v2, ok2 := keys.Get("Spark-Node")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != ledgerDefaultKey {
		t.Fatal("assert failed: v2 != ledgerDefaultKey")
	}
	if rt.Try(ledgerPubkeys([]string{"missing"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ledgerPubkeys([]string{\"missing\"})).Err == nil")
	}
	if rt.Try(ledgerPubkeys([]string{"=" + ledgerDefaultKey})).Err == nil {
		t.Fatal("assert failed: rt.Try(ledgerPubkeys([]string{\"=\" + ledgerDefaultKey})).Err == nil")
	}
	if rt.Try(ledgerPubkeys([]string{"node=bad"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ledgerPubkeys([]string{\"node=bad\"})).Err == nil")
	}
}

func Test_LedgerContract_LedgerContractProtectsDiskAndDatabaseLocksAndSupportsExplicitReplacement(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := ledgerDB(h, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	v2 := rt.Map[string, string]{}
	v3 := rt.Map[string, string]{}
	v, err := ledgerThresholds([]string{"min_iou=.8"})
	if err != nil {
		t.Fatal(err)
	}
	v5 := []string{"worker"}
	v4, err := ledgerPubkeys([]string{})
	if err != nil {
		t.Fatal(err)
	}
	lock := LockedContract{
		Slug:              "sample",
		Goal:              "original",
		VerifyCmd:         "check",
		Gates:             v2,
		References:        v3,
		Thresholds:        v,
		RequiredProducers: v5,
		TrustedPubkeys:    v4,
		RequiredArtifacts: []string{"out.png"},
		LockedAt:          123.0,
	}
	if rt.TryUnit(ledgerStoreContract(db, lock, true, false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ledgerStoreContract(db, lock, true, false)).Err == nil")
	}
	v6, err := scalar(db, "SELECT count(*) FROM contracts")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 0 {
		t.Fatal("assert failed: v6 != 0")
	}
	if err := ledgerStoreContract(db, lock, false, false); err != nil {
		t.Fatal(err)
	}
	lock.Goal = "revised"
	if rt.TryUnit(ledgerStoreContract(db, lock, false, false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ledgerStoreContract(db, lock, false, false)).Err == nil")
	}
	v7, err := scalar(db, "SELECT count(*) FROM contracts WHERE goal_text='original'")
	if err != nil {
		t.Fatal(err)
	}
	if v7 != 1 {
		t.Fatal("assert failed: v7 != 1")
	}
	if err := ledgerStoreContract(db, lock, true, true); err != nil {
		t.Fatal(err)
	}
	stmt, err := prepare(db, "SELECT goal_text,thresholds_json,required_artifacts_json FROM contracts")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v8, err := nextRow(db, stmt)
	if err != nil {
		t.Fatal(err)
	}
	if !v8 {
		t.Fatal("assert failed: !v8")
	}
	if columnText(stmt, 0) != "revised" {
		t.Fatal("assert failed: columnText(stmt, 0) != \"revised\"")
	}
	thresholds, err := jsonx.Decode[rt.Map[string, float64]](columnText(stmt, 1))
	if err != nil {
		t.Fatal(err)
	}
	v9, ok := thresholds.Get("min_iou")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(v9 == 0.8 && columnText(stmt, 2) == "[\"out.png\"]") {
		t.Fatal("assert failed: !(v9 == 0.8 && columnText(stmt, 2) == \"[\\\"out.png\\\"]\")")
	}
	v10, err := nextRow(db, stmt)
	if err != nil {
		t.Fatal(err)
	}
	if v10 {
		t.Fatal("assert failed: v10")
	}
}
