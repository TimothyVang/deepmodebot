package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Independent Ed25519 fixtures signed via Node's standard crypto API with a disposable key.
func Test_LedgerReceipt_LedgerVerifiesSignedJobsContractBindingsAndTheLegacyReceiptFormat(t *testing.T) {
	var keys rt.Map[string, string]
	keys.Insert("spark-node", "2e66f2a1f2cf3754733f0b0f92f9ec353d9b24be6dd90d2f6abaa5de7856f652")
	var refs rt.Map[string, string]
	refs.Insert("ref.png", "dada")
	legacy := `{"host":"spark-node","job_id":"job-1","endpoint":null,"studio_runner":"runner","comfy_prompt_ids":[],"model_checkpoints":["model"],"raw_spark_outputs":[{"sha256":"ABCDEF"}],"receipt_ed25519_sig":"1be62f4503cda4f21ad5e9e2e685fc908563b4693b39b22c9a7260234d2d6f398867831ec58a6c4a117a36d26219d31b403f12de6d4468ead64df8b465b9cf04"}`
	current := `{"host":"spark-node","job_id":"job-1","endpoint":null,"studio_runner":"runner","comfy_prompt_ids":[],"model_checkpoints":["model"],"raw_spark_outputs":[{"sha256":"ABCDEF"}],"producer":"spark-node","slug":"demo","input_refs_sha256":{"ref.png":"DADA"},"receipt_ed25519_sig":"6f85e9111e80d24aa92df1e7fe5714a3c496530554d683c79cb453d6d4563b6b8c851e6f04098e606c780c1886ab564d33fa89e19feffade8ce2fcf42952eb02"}`
	job, err := jsonx.Parse(current)
	if err != nil {
		t.Fatal(err)
	}
	v, v2, v3, err := ledgerVerifyReceiptBound(job, "abcdef", []string{"spark-node"}, keys, new("demo"), new(rt.Clone(refs)))
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple3[string, string, string]{A: v, B: v2, C: v3}) != (rt.Tuple3[string, string, string]{A: "spark-node", B: "job-1", C: "ed25519"}) {
		t.Fatal("assert failed: (rt.Tuple3[string, string, string]{A: v, B: v2, C: v3}) != (rt.Tuple3[string, string, string]{A: \"spark-node\", B: \"job-1\", C: \"ed25519\"})")
	}
	v4, err := jsonx.Parse(legacy)
	if err != nil {
		t.Fatal(err)
	}
	v5, v6, v7, err := ledgerVerifyReceipt(v4, "abcdef", []string{}, keys)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple3[string, string, string]{A: v5, B: v6, C: v7}) != (rt.Tuple3[string, string, string]{A: "spark-node", B: "job-1", C: "ed25519"}) {
		t.Fatal("assert failed: (rt.Tuple3[string, string, string]{A: v5, B: v6, C: v7}) != (rt.Tuple3[string, string, string]{A: \"spark-node\", B: \"job-1\", C: \"ed25519\"})")
	}
	if rt.Try3(ledgerVerifyReceiptBound(job, "abcdef", []string{}, keys, new("other"), nil)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerVerifyReceiptBound(job, \"abcdef\", []string{}, keys, new(\"other\"), nil)).Err == nil")
	}
	refs.Insert("ref.png", "0000")
	if rt.Try3(ledgerVerifyReceiptBound(job, "abcdef", []string{}, keys, nil, new(refs))).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerVerifyReceiptBound(job, \"abcdef\", []string{}, keys, nil, new(refs))).Err == nil")
	}
	if rt.Try3(ledgerVerifyReceipt(job, "different", []string{}, keys)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerVerifyReceipt(job, \"different\", []string{}, keys)).Err == nil")
	}
	if rt.Try3(ledgerVerifyReceipt(job, "abcdef", []string{"other"}, keys)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerVerifyReceipt(job, \"abcdef\", []string{\"other\"}, keys)).Err == nil")
	}
	unsigned, err := jsonx.Parse(rt.Replace(legacy, "\"host\":", `"slug":null,"host":`))
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try3(ledgerVerifyReceipt(unsigned, "abcdef", []string{}, keys)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerVerifyReceipt(unsigned, \"abcdef\", []string{}, keys)).Err == nil")
	}
	altered := rt.Replace(current, "job-1", "job-2")
	jobs, err := jsonx.Parse("{\"jobs\":[" + current + "," + altered + "]}")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try3(ledgerVerifyReceipt(jobs, "abcdef", []string{}, keys)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerVerifyReceipt(jobs, \"abcdef\", []string{}, keys)).Err == nil")
	}
}

func Test_LedgerReceipt_LedgerRejectsEmptyJobsAndAmbiguousPlaceholderAndUntrustedProducers(t *testing.T) {
	var keys rt.Map[string, string]
	for _, raw := range []string{"{\"jobs\":[]}", "{\"jobs\":[null]}", `{"host":"node","producer":"other"}`, `{"producer":"Mock"}`} {
		data, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try3(ledgerVerifyReceipt(data, "abc", []string{}, keys)).Err == nil {
			t.Fatal("assert failed: rt.Try3(ledgerVerifyReceipt(data, \"abc\", []string{}, keys)).Err == nil")
		}
	}
	producer, err := jsonx.Parse(`{"producer":" node "}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := ledgerReceiptProducer(producer, []string{"node"})
	if err != nil {
		t.Fatal(err)
	}
	if v != "node" {
		t.Fatal("assert failed: v != \"node\"")
	}
	if rt.TryUnit(ledgerReceiptSignature(producer, "node", "job-1", keys)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ledgerReceiptSignature(producer, \"node\", \"job-1\", keys)).Err == nil")
	}
}

func Test_LedgerReceipt_LedgerRequiresEveryLockedInputAndUpdatesOneProvenanceRowPerArtifact(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	db, err := ledgerDB(h, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	var inputs rt.Map[string, string]
	if rt.Try3(ledgerReceiptContract(db, "demo", inputs)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerReceiptContract(db, \"demo\", inputs)).Err == nil")
	}
	if err := execute(db, `INSERT INTO contracts(slug,gates_json,references_json,thresholds_json,required_producers_json,trusted_pubkeys_json,required_artifacts_json,created_at) VALUES ('demo','{}','{"ref":"sha"}','{}','["node"]','{"node":"key"}','[]',0)`); err != nil {
		t.Fatal(err)
	}
	if rt.Try3(ledgerReceiptContract(db, "demo", inputs)).Err == nil {
		t.Fatal("assert failed: rt.Try3(ledgerReceiptContract(db, \"demo\", inputs)).Err == nil")
	}
	inputs.Insert("ref", "sha")
	allowed, keys, refs, err := ledgerReceiptContract(db, "demo", inputs)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(allowed) == 1 && allowed[0] == "node") {
		t.Fatal("assert failed: !(len(allowed) == 1 && allowed[0] == \"node\")")
	}
	v, ok := keys.Get("node")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "key" {
		t.Fatal("assert failed: v != \"key\"")
	}
	v2, ok2 := refs.Get("ref")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "sha" {
		t.Fatal("assert failed: v2 != \"sha\"")
	}
	for _, digest := range []string{"first", "second"} {
		if err := executeBound(db, ledgerUpsertReceipt, []Param{ParamText{"demo"}, ParamText{"artifact"}, ParamText{digest}, ParamInteger{42}, ParamText{"node"}, ParamText{"job-1"}, ParamText{"receipt"}, ParamText{"sha"}, ParamText{"ed25519"}, ParamText{jsonx.Encode(inputs)}, ParamText{"notes"}, ParamReal{1.0}}); err != nil {
			t.Fatal(err)
		}
	}
	v3, err := scalar(db, "SELECT count(*) FROM provenance_receipts")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := scalar(db, "SELECT count(*) FROM provenance_receipts WHERE artifact_sha256='second' AND raw_sha256=artifact_sha256")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 1 {
		t.Fatal("assert failed: v4 != 1")
	}
}
