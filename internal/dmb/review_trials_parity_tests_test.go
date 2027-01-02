package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const rvFixCheck string = `{"type":"json_equals","path":"value.json","pointer":"/safe","expected":true}`

const rvFixConsumer string = `{"type":"consumer_verifier","test_id":"reject-false"}`

const rvFixScript string = `package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	args := os.Args[1:]
	if len(args) != 4 || args[0] != "--worktree" || args[2] != "--test-id" {
		os.Exit(2)
	}
	for _, pair := range os.Environ() {
		key, _, _ := strings.Cut(pair, "=")
		if strings.Contains(key, "TOKEN") || strings.Contains(key, "API_KEY") {
			os.Exit(3)
		}
	}
	path := filepath.Join(args[1], "value.json")
	id := args[3]
	data, err := os.ReadFile(path)
	if err != nil {
		os.Exit(4)
	}
	passed := string(data) == "{\"safe\":true}" || id == "constant"
	if id == "timeout" {
		time.Sleep(20 * time.Second)
	}
	if id == "mutation" && os.WriteFile(path, []byte("{}"), 0o644) != nil {
		os.Exit(5)
	}
	if id == "mismatch" {
		id = "wrong"
	}
	text := fmt.Sprintf("{\"schema\":1.0,\"test_id\":%q,\"passed\":%t}", id, passed)
	if id == "oversize" {
		text = strings.Repeat("x", 70000)
	}
	if id == "wide" {
		var wide strings.Builder
		for _, r := range text {
			wide.WriteString(string(r) + "\x00")
		}
		text = wide.String()
	}
	fmt.Print(text)
}
`

// rvFixtureBuild compiles one Go program for a test.
func rvFixtureBuild(h *Host, root, source string) (string, error) {
	if err := rvProbePackage(h, root, []byte(source)); err != nil {
		return "", err
	}
	exe := nativeJoin(root, "fixture"+sys.ExeSuffix)
	cmd, err := rvGoCommand(h, root, root, []string{"build", "-o", exe, rvProbeFile})
	if err != nil {
		return "", err
	}
	cmd.TimeoutNs = 120000000000
	if _, err := h.Process.Run(cmd); err != nil {
		if failure, ok := err.(sys.Nonzero); ok {
			return "", UsageError{Message: "fixture build failed: " + failure.Output.Stdout + failure.Output.Stderr}
		}
		return "", err
	}
	return exe, nil
}

func rvFixtureRecord(pair RvPair) jsonx.Value {
	context := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(pair.Base)}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(pair.Head)}})
	result := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case_id", B: cockpitStr("case")}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("valid")}, rt.Tuple2[string, jsonx.Value]{A: "findings", B: tourRows([]jsonx.Value{pair.Finding})}})
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "results", B: tourRows([]jsonx.Value{result})}, rt.Tuple2[string, jsonx.Value]{A: "context_bindings", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "case", B: context}})}})
}

func rvFixtureIdentity(pair RvPair) jsonx.Value {
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "base", B: cockpitStr(pair.Base)}, rt.Tuple2[string, jsonx.Value]{A: "head", B: cockpitStr(pair.Head)}, rt.Tuple2[string, jsonx.Value]{A: "finding_sha256", B: cockpitStr(reviewScoreDigest(pair.Finding))}})
}

func rvFixturePlan(pair RvPair, commands string) (jsonx.Value, error) {
	v2 := tourPut(rvFixtureIdentity(pair), "case_id", cockpitStr("case"))
	v, err := jsonx.Parse("[" + commands + "]")
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(v2, "commands", v), nil
}

func rvFixtureVerifier(h *Host, pair RvPair) (jsonx.Value, error) {
	dir := nativeJoin(pair.Root, "operator")
	if err := freezeNewDir(h, dir); err != nil {
		return jsonx.Value{}, err
	}
	path, err := rvFixtureBuild(h, dir, rvFixScript)
	if err != nil {
		return jsonx.Value{}, err
	}
	verifier := tourPut(rvFixtureIdentity(pair), "test_id", cockpitStr("reject-false"))
	v2 := tourPut(verifier, "script", cockpitStr(path))
	v, err := rvReproScriptHash(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(v2, "script_sha256", cockpitStr(v)), nil
}

func rvFixtureApprove(h *Host, pair RvPair, plan, verifier jsonx.Value, timeout string) ([]string, error) {
	if err := wfDriftWrite(h, nativeJoin(pair.Root, "run.json"), rvFixtureRecord(pair).Encode()); err != nil {
		return nil, err
	}
	if err := wfDriftWrite(h, nativeJoin(pair.Root, "plan.json"), plan.Encode()); err != nil {
		return nil, err
	}
	args := []string{"run.json", "--repo", "repo", "--plan", "plan.json", "--approve-sha256", reviewScoreDigest(plan), "--timeout", timeout}
	if !verifier.IsNull() {
		if err := wfDriftWrite(h, nativeJoin(pair.Root, "verifier.json"), verifier.Encode()); err != nil {
			return nil, err
		}
		args = append(args, "--verifier")
		args = append(args, "verifier.json")
		args = append(args, "--verifier-approve-sha256")
		args = append(args, reviewScoreDigest(verifier))
	}
	return args, nil
}

func rvFixtureTrial(h *Host, pair RvPair, commands, status string, verifier jsonx.Value, timeout string) (jsonx.Value, error) {
	v, err := rvFixturePlan(pair, commands)
	if err != nil {
		return jsonx.Value{}, err
	}
	args, err := rvFixtureApprove(h, pair, v, verifier, timeout)
	if err != nil {
		return jsonx.Value{}, err
	}
	code, text, errValue := rvReproduce(h, pair.Root, args)
	if code == 2 {
		return jsonx.Value{}, UsageError{Message: errValue}
	}
	receipt, err := jsonx.Parse(text)
	if err != nil {
		return jsonx.Value{}, err
	}
	if boardDisplay(receipt, "status", "") != status {
		return jsonx.Value{}, UsageError{Message: "Expected " + status + ", got " + text}
	}
	success := status == "reproduced" || status == "fixed"
	var v2 int32
	if success {
		v2 = 0
	} else {
		v2 = 1
	}
	ok := code != v2
	if !ok {
		v3, err := rvVerifiedStatus(receipt)
		if err != nil {
			return jsonx.Value{}, err
		}
		ok = v3 != status
	}
	if ok {
		return jsonx.Value{}, UsageError{Message: "Incorrect review receipt or exit code"}
	}
	v4, err := rvReproWork(h, pair.Root)
	if err != nil {
		return jsonx.Value{}, err
	}
	v5, err := freezeEntries(h, v4)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !(len(v5) == 0) {
		return jsonx.Value{}, UsageError{Message: "Review snapshots left behind"}
	}
	return receipt, nil
}

func Test_ReviewTrialsParityTests_ReviewEvidenceStaticObservationsAreRepeatedInconclusiveAndLeaveNoSnapshot(t *testing.T) {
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
	before, err := rvFixtureGit(h, pair.Repo, []string{"status", "--porcelain"})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := rvFixtureTrial(h, pair, rvFixCheck, "inconclusive", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := receipt.Get("actionable")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v.AsBool(), new(false))")
	}
	v2, ok2 := receipt.Get("base_outcomes")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != "[[true],[true]]" {
		t.Fatal("assert failed: v2.Encode() != \"[[true],[true]]\"")
	}
	v3, ok3 := receipt.Get("head_outcomes")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != "[[false],[false]]" {
		t.Fatal("assert failed: v3.Encode() != \"[[false],[false]]\"")
	}
	v4, err := rvFixtureGit(h, pair.Repo, []string{"status", "--porcelain"})
	if err != nil {
		t.Fatal(err)
	}
	if v4 != before {
		t.Fatal("assert failed: v4 != before")
	}
	missing, err := rvFixtureTrial(h, pair, `{"type":"text_contains","path":"missing","text":"x"}`, "blocked", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	v5, ok4 := missing.Get("blocker")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v5, "kind", "") != "input_unavailable" {
		t.Fatal("assert failed: boardDisplay(v5, \"kind\", \"\") != \"input_unavailable\"")
	}
	failed, err := rvFixtureTrial(h, pair, `{"type":"json_equals","path":"value.json","pointer":"/safe","expected":"yes"}`, "inconclusive", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	v6, ok5 := failed.Get("base_outcomes")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if v6.Encode() != "[[false],[false]]" {
		t.Fatal("assert failed: v6.Encode() != \"[[false],[false]]\"")
	}
}

func Test_ReviewTrialsParityTests_ReviewEvidenceStaticCompilationRejectsBadSyntaxWithoutExecutingValidSource(t *testing.T) {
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
	script := nativeJoin(pair.Repo, "example.go")
	if err := wfDriftWrite(h, script, "package main\n\nfunc main() {}\n"); err != nil {
		t.Fatal(err)
	}
	v, err := rvFixtureCommit(h, pair.Repo)
	if err != nil {
		t.Fatal(err)
	}
	pair.Base = v
	if err := wfDriftWrite(h, script, "package main\n\nfunc main( {}\n"); err != nil {
		t.Fatal(err)
	}
	v2, err := rvFixtureCommit(h, pair.Repo)
	if err != nil {
		t.Fatal(err)
	}
	pair.Head = v2
	receipt, err := rvFixtureTrial(h, pair, `{"type":"go_compiles","path":"example.go"}`, "inconclusive", jsonx.Value{}, "30")
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := receipt.Get("base_outcomes")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != "[[true],[true]]" {
		t.Fatal("assert failed: v3.Encode() != \"[[true],[true]]\"")
	}
	v4, ok2 := receipt.Get("head_outcomes")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Encode() != "[[false],[false]]" {
		t.Fatal("assert failed: v4.Encode() != \"[[false],[false]]\"")
	}
}

func Test_ReviewTrialsParityTests_ReviewEvidenceApprovedConsumerUsesRealSnapshotsExactOutputBytesAndExclusiveReceiptPaths(t *testing.T) {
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
	v, err := rvFixturePlan(pair, rvFixConsumer)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := rvFixtureVerifier(h, pair)
	if err != nil {
		t.Fatal(err)
	}
	args, err := rvFixtureApprove(h, pair, v, v2, "30")
	if err != nil {
		t.Fatal(err)
	}
	args = append(args, "--out=.scratch/receipt.json")
	code, out, errValue := rvReproduce(h, root, args)
	if !(code == 0 && errValue == "") {
		t.Fatal("assert failed: !(code == 0 && errValue == \"\")")
	}
	path := nativeJoin(root, ".scratch/receipt.json")
	saved, err := rvLoad(h, path)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := jsonx.Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(saved, v3) {
		t.Fatal("assert failed: !evalJSONEqual(saved, v3)")
	}
	v4, err := rvVerifiedStatus(saved)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "reproduced" {
		t.Fatal("assert failed: v4 != \"reproduced\"")
	}
	v5, ok := saved.Get("base_outcomes")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v5.Encode() != "[[true],[true]]" {
		t.Fatal("assert failed: v5.Encode() != \"[[true],[true]]\"")
	}
	v6, ok2 := saved.Get("head_outcomes")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v6.Encode() != "[[false],[false]]" {
		t.Fatal("assert failed: v6.Encode() != \"[[false],[false]]\"")
	}
	v8 := boardDisplay(saved, "run_sha256", "")
	v7, err := rvReproScriptHash(h, nativeJoin(root, "run.json"))
	if err != nil {
		t.Fatal(err)
	}
	if v8 != v7 {
		t.Fatal("assert failed: v8 != v7")
	}
	hash, err := rvReproScriptHash(h, path)
	if err != nil {
		t.Fatal(err)
	}
	again, _, _ := rvReproduce(h, root, args)
	if again != 2 {
		t.Fatal("assert failed: again != 2")
	}
	v9, err := rvReproScriptHash(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if v9 != hash {
		t.Fatal("assert failed: v9 != hash")
	}
	args = append(args, "--unknown")
	bad, _, reason := rvReproduce(h, root, args)
	if !(bad == 2 && strings.Contains(reason, "unrecognized arguments")) {
		t.Fatal("assert failed: !(bad == 2 && strings.Contains(reason, \"unrecognized arguments\"))")
	}
}
