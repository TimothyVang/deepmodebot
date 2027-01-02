package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SimValidate_SIMCanonicalProposalDigestsMatchRustAndPythonVectors(t *testing.T) {
	att, err := jsonx.Parse(`{"cause_key":"  Premature  Completion ","round":3,"sample":" s2 ","domain":"coding","benchmark":"tb4","policy":"gemini","what":"Gate  completion\n on evidence.","files":["./b.md","a\\x.py","b.md"],"predicted":["t2","t1","t1"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if simDigest(att) != "a3dedd7a14c6858ada865b5d27bf812474af97d677dfe5f5cff2bd3f30c11d02" {
		t.Fatal("assert failed: simDigest(att) != \"a3dedd7a14c6858ada865b5d27bf812474af97d677dfe5f5cff2bd3f30c11d02\"")
	}
	other, err := jsonx.Parse(`{"round":3,"sample":" s2 ","domain":"coding","benchmark":null,"policy":"gemini","what":"Gate  completion\n on evidence.","files":["./b.md","a\\x.py","b.md"],"predicted":["t2","t1","t1"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if simDigest(other) != "2da420bda35514955d99baa80dca6edd4648b0be6f2670e69481b3c899447e52" {
		t.Fatal("assert failed: simDigest(other) != \"2da420bda35514955d99baa80dca6edd4648b0be6f2670e69481b3c899447e52\"")
	}
}

func Test_SimValidate_SIMProblemIdsProposalNamesAndScopedPaths(t *testing.T) {
	if !rt.Equal(simProblemNum("P76"), new(76)) {
		t.Fatal("assert failed: !rt.Equal(simProblemNum(\"P76\"), new(76))")
	}
	if !rt.Equal(simProblemNum("P-0a1b2c3d"), new(0)) {
		t.Fatal("assert failed: !rt.Equal(simProblemNum(\"P-0a1b2c3d\"), new(0))")
	}
	for _, bad := range []string{"P0", "P01", "P-0A1B2C3D", "P-0a1b2c3", "P-0a1b2c3d4", "P-", "Q1", "P"} {
		if simProblemNum(bad) != nil {
			t.Fatal("assert failed: simProblemNum(bad) != nil")
		}
	}
	if err := simValidateID("r2-s1.0_a"); err != nil {
		t.Fatal(err)
	}
	for _, bad2 := range []string{"", "-abc", "a..b", "../x", "x\\y", "a/b", "a b"} {
		if rt.TryUnit(simValidateID(bad2)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(simValidateID(bad2)).Err == nil")
		}
	}
	if !(simWildcard("./**/?") && !simWildcard("native/**")) {
		t.Fatal("assert failed: !(simWildcard(\"./**/?\") && !simWildcard(\"native/**\"))")
	}
	if simHashed("  Repeated Failure ") != simHashed("repeated   failure") {
		t.Fatal("assert failed: simHashed(\"  Repeated Failure \") != simHashed(\"repeated   failure\")")
	}
}

func Test_SimValidate_SIMValidatesCarriedProblemsAndFlagsMissingPredictionsAndUnsealedProposals(t *testing.T) {
	carried, err := jsonx.Parse(`{"next_id":1,"aliases":{},"carried_from":{"mode":"problem-only"},"problems":[{"id":"P-0a1b2c3d","name":"recurring failure","attempts":[]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(simValidate(carried)) != 0 {
		t.Fatal("assert failed: len(simValidate(carried)) != 0")
	}
	store, err := jsonx.Parse(`{"next_id":2,"aliases":{},"problems":[{"id":"P1","name":"recurring failure","attempts":[{"split":"test","accepted":true,"what":"change the harness to check outcomes","files":["**"],"passed":1,"total":2,"domain":"coding","policy":"p","predicted":["a"],"fixed":[],"missed":[]}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	findings := simValidate(store)
	if len(findings) != 4 {
		t.Fatal("assert failed: len(findings) != 4")
	}
	if !(findings[0].Rule == "sim-holdout-leakage" && strings.Contains(findings[1].Message, "wildcard-only")) {
		t.Fatal("assert failed: !(findings[0].Rule == \"sim-holdout-leakage\" && strings.Contains(findings[1].Message, \"wildcard-only\"))")
	}
	if !(findings[2].Rule == "sim-prediction-mismatch" && findings[3].Rule == "sim-proposal-digest-invalid") {
		t.Fatal("assert failed: !(findings[2].Rule == \"sim-prediction-mismatch\" && findings[3].Rule == \"sim-proposal-digest-invalid\")")
	}
}

func Test_SimValidate_SIMHistoryPreservesDuplicateAttemptsThroughAliasesAndDetectsBackfillAndDeletion(t *testing.T) {
	base, err := jsonx.Parse(`{"next_id":3,"problems":[{"id":"P1","attempts":[{"x":1,"y":2}]},{"id":"P2","attempts":[{"x":1,"y":2}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	cur, err := jsonx.Parse(`{"next_id":3,"aliases":{"P1":"P2"},"problems":[{"id":"P2","attempts":[{"y":2,"x":1},{"backfilled":true},{"fresh":true}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	issues, added := simCompare(base, cur)
	if !(len(issues) == 2 && strings.Contains(issues[0].Message, "backfilled") && strings.Contains(issues[1].Message, "deleted")) {
		t.Fatal("assert failed: !(len(issues) == 2 && strings.Contains(issues[0].Message, \"backfilled\") && strings.Contains(issues[1].Message, \"deleted\"))")
	}
	if len(added) != 1 {
		t.Fatal("assert failed: len(added) != 1")
	}
	v, ok := added[0].Get("fresh")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(true))")
	}
	v2, err := jsonx.Parse(`{"P1":"P2","P2":"P1"}`)
	if err != nil {
		t.Fatal(err)
	}
	if simAlias(v2, " P1 ") != "P1" {
		t.Fatal("assert failed: simAlias(v2, \" P1 \") != \"P1\"")
	}
}
