package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rvFixtureBadBindings(pair RvPair) []jsonx.Value {
	reversed := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(pair.Head)}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(pair.Base)}})
	missing := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(pair.Base)}})
	return []jsonx.Value{jsonx.Value{}, cockpitObject([]rt.Tuple2[string, jsonx.Value]{}), cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case", B: jsonx.Value{}}}), cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{})}}), cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case", B: missing}}), cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case", B: reversed}})}
}

func Test_ReviewApprovalParityTests_ReviewEvidenceRejectsMissingContextBindingsAndUnauthorizedPlansBeforeLaunchingTrials(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	pair, err := rvFixturePair(h, root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := rvFixturePlan(pair, rvFixConsumer)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := rvFixtureVerifier(h, pair)
	if err != nil {
		t.Fatal(err)
	}
	args, err := rvFixtureApprove(h, pair, plan, verifier, "30")
	if err != nil {
		t.Fatal(err)
	}
	for _, binding := range rvFixtureBadBindings(pair) {
		record := tourPut(rvFixtureRecord(pair), "context_bindings", binding)
		if err := wfDriftWrite(h, nativeJoin(root, "run.json"), record.Encode()); err != nil {
			t.Fatal(err)
		}
		code, out, errValue := rvReproduce(h, root, args)
		if !(code == 2 && out == "" && strings.Contains(errValue, "context binding")) {
			t.Fatal("assert failed: !(code == 2 && out == \"\" && strings.Contains(errValue, \"context binding\"))")
		}
	}
	invalid := []string{`{"type":"shell","argv":["echo","bad"]}`, `{"type":"text_contains","path":"../outside","text":"x"}`, `{"type":"json_equals","path":"value.json","pointer":"/safe","expected":true,"shell":"bad"}`}
	for _, command := range invalid {
		v, err := rvFixturePlan(pair, command)
		if err != nil {
			t.Fatal(err)
		}
		options, err := rvFixtureApprove(h, pair, v, jsonx.Value{}, "30")
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(rvAuthorize(h, root, options)).Err == nil {
			t.Fatal("assert failed: rt.Try(rvAuthorize(h, root, options)).Err == nil")
		}
	}
	check, err := rvFixturePlan(pair, rvFixCheck)
	if err != nil {
		t.Fatal(err)
	}
	unapproved, err := rvFixtureApprove(h, pair, check, jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	unapproved[6] = strings.Repeat("0", 64)
	result := rt.Try(rvAuthorize(h, root, unapproved))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "operator approval must equal the canonical plan SHA-256") {
		t.Fatal("assert failed: !(ok && failure.Message == \"operator approval must equal the canonical plan SHA-256\")")
	}
	unknown := tourPut(check, "finding_sha256", cockpitStr("unknown"))
	v, err := rvFixtureApprove(h, pair, unknown, jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(rvAuthorize(h, root, v)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvAuthorize(h, root, v)).Err == nil")
	}
	v2, err := rvFixtureApprove(h, pair, check, jsonx.Value{}, "0")
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(rvAuthorize(h, root, v2)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvAuthorize(h, root, v2)).Err == nil")
	}
	v3, err := h.Fs.Exists(nativeJoin(root, ".worktrees/review-evidence"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
}

func Test_ReviewApprovalParityTests_ReviewEvidenceVerifierApprovalIsIndependentAndBindsTheExactFindingRevisionsAndExternalScript(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	pair, err := rvFixturePair(h, root)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := rvFixturePlan(pair, rvFixConsumer)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := rvFixtureVerifier(h, pair)
	if err != nil {
		t.Fatal(err)
	}
	bad := []jsonx.Value{jsonx.Value{}, tourPut(verifier, "base", cockpitStr(pair.Head)), tourPut(verifier, "head", cockpitStr(pair.Base)), tourPut(verifier, "finding_sha256", cockpitStr(strings.Repeat("0", 64)))}
	for _, item := range bad {
		args, err := rvFixtureApprove(h, pair, plan, item, "30")
		if err != nil {
			t.Fatal(err)
		}
		code, _, reason := rvReproduce(h, root, args)
		if !(code == 2 && strings.Contains(reason, "independent")) {
			t.Fatal("assert failed: !(code == 2 && strings.Contains(reason, \"independent\"))")
		}
	}
	if err := wfDriftWrite(h, boardDisplay(verifier, "script", ""), "changed"); err != nil {
		t.Fatal(err)
	}
	v, err := rvFixtureApprove(h, pair, plan, verifier, "30")
	if err != nil {
		t.Fatal(err)
	}
	code, _, reason := rvReproduce(h, root, v)
	if !(code == 2 && strings.Contains(reason, "bytes")) {
		t.Fatal("assert failed: !(code == 2 && strings.Contains(reason, \"bytes\"))")
	}
	insideValue := tourPut(verifier, "script", cockpitStr(nativeJoin(pair.Repo, "consumer.py")))
	v2, err := rvFixtureApprove(h, pair, plan, insideValue, "30")
	if err != nil {
		t.Fatal(err)
	}
	badPath, _, errValue := rvReproduce(h, root, v2)
	if !(badPath == 2 && strings.Contains(errValue, "outside")) {
		t.Fatal("assert failed: !(badPath == 2 && strings.Contains(errValue, \"outside\"))")
	}
}
