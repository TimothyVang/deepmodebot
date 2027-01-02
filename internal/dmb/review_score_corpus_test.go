package dmb

import (
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewScoreCorpus_ReviewCorpusRequiresPortableCaseIDsAndDistinctExpectedLabels(t *testing.T) {
	if !(rvPortableID("abc-42_X") && rvPortableID("com0")) {
		t.Fatal("assert failed: !(rvPortableID(\"abc-42_X\") && rvPortableID(\"com0\"))")
	}
	for _, bad := range []string{"Nul", "CoM9", "LPT1", "../bad", "_case", "case.txt", "é"} {
		if rvPortableID(bad) {
			t.Fatal("assert failed: rvPortableID(bad)")
		}
	}
	duplicate, err := jsonx.Parse(`{"cases":[{"id":"one","kind":"bug","expected_bugs":["label"]},{"id":"two","kind":"bug","expected_bugs":["label"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(rvScoringCases(duplicate))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "expected bug labels must be globally unique: two") {
		t.Fatal("assert failed: !(ok && failure.Message == \"expected bug labels must be globally unique: two\")")
	}
	clean, err := jsonx.Parse(`{"cases":[{"id":"one","kind":"clean","expected_bugs":["label"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(rvScoringCases(clean))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "clean control has expected bug labels: one") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"clean control has expected bug labels: one\")")
	}
}

func Test_ReviewScoreCorpus_ReviewCorpusRequiresProjectSeparatedSplitsAndReversiblePatchPairs(t *testing.T) {
	var cases []jsonx.Value
	commit := cockpitStr("0123456789abcdef0123456789abcdef01234567")
	base := cockpitStr("1123456789abcdef0123456789abcdef01234567")
	for pair := range 4 {
		var split string
		if pair < 2 {
			split = "calibration"
		} else {
			split = "holdout"
		}
		for _, kind := range []string{"bug", "clean"} {
			bug := kind == "bug"
			v2 := rt.Tuple2[string, jsonx.Value]{A: "repository", B: cockpitStr("sample")}
			var v jsonx.Value
			if bug {
				v = commit
			} else {
				v = base
			}
			v4 := rt.Tuple2[string, jsonx.Value]{A: "base", B: v}
			var v3 jsonx.Value
			if bug {
				v3 = base
			} else {
				v3 = commit
			}
			context := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v4, rt.Tuple2[string, jsonx.Value]{A: "head", B: v3}})
			v6 := rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(kind + "-" + strconv.Itoa(pair))}
			v7 := rt.Tuple2[string, jsonx.Value]{A: "kind", B: cockpitStr(kind)}
			v8 := rt.Tuple2[string, jsonx.Value]{A: "split", B: cockpitStr(split)}
			v9 := rt.Tuple2[string, jsonx.Value]{A: "pair", B: cockpitStr("pair-" + strconv.Itoa(pair))}
			var v5 string
			if bug {
				v5 = "reverse-repair"
			} else {
				v5 = "forward-repair"
			}
			v11 := rt.Tuple2[string, jsonx.Value]{A: "input_direction", B: cockpitStr(v5)}
			v12 := rt.Tuple2[string, jsonx.Value]{A: "project", B: cockpitStr("sample-" + split)}
			v13 := rt.Tuple2[string, jsonx.Value]{A: "diff", B: cockpitStr("+title")}
			v14 := rt.Tuple2[string, jsonx.Value]{A: "source_url", B: cockpitStr("fixture")}
			v15 := rt.Tuple2[string, jsonx.Value]{A: "commit", B: commit}
			v16 := rt.Tuple2[string, jsonx.Value]{A: "context", B: context}
			var v10 jsonx.Value
			if bug {
				v10 = tourRows([]jsonx.Value{cockpitStr("title-" + strconv.Itoa(pair))})
			} else {
				v10 = tourRows([]jsonx.Value{})
			}
			cases = append(cases, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v6, v7, v8, v9, v11, v12, v13, v14, v15, v16, rt.Tuple2[string, jsonx.Value]{A: "expected_bugs", B: v10}}))
		}
	}
	corpus := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "cases", B: tourRows(cases)}})
	if err := rvValidateCorpus(corpus); err != nil {
		t.Fatal(err)
	}
	other := tourPut(cases[0], "project", cockpitStr("sample-holdout"))
	cases[0] = other
	result := rt.TryUnit(rvValidateCorpus(tourPut(corpus, "cases", tourRows(cases))))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "project sample-holdout crosses calibration and holdout") {
		t.Fatal("assert failed: !(ok && failure.Message == \"project sample-holdout crosses calibration and holdout\")")
	}
	if rt.TryUnit(rvPair("test", []jsonx.Value{cases[1], cases[1]})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(rvPair(\"test\", []jsonx.Value{cases[1], cases[1]})).Err == nil")
	}
}
