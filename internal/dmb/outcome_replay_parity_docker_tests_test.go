package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Opt in with DMB_REPLAY_DOCKER=1 on a Docker host with node:24-slim already installed.
// Each test owns a fresh repository and uses the production pinned-image runner.
func parityReplaySetup(h *Host, root string) (string, error) {
	v, err := outcomeLocalImage(h, root, []string{"node:24-slim"})
	if err != nil {
		return "", err
	}
	image := rt.Trim(v)
	if err := freezeWrite(h, root, "task/prompt.txt", "Return 42."); err != nil {
		return "", err
	}
	if err := freezeWrite(h, root, "task/project/solution.mjs", "export const answer = 0;"); err != nil {
		return "", err
	}
	if err := freezeWrite(h, root, "candidate/solution.mjs", "export const answer = 42;"); err != nil {
		return "", err
	}
	if err := freezeWrite(h, root, "task/hidden/answer.mjs", "import test from 'node:test'; import assert from 'node:assert/strict';\nimport {answer} from '../solution.mjs';\ntest('answer', () => assert.equal(answer,42));\n"); err != nil {
		return "", err
	}
	if err := freezeWrite(h, root, "measurements.json", `{"1":{"hidden":{"passed":1,"total":1,"exit":0,"failed":[],"passing":["answer"]}}}`); err != nil {
		return "", err
	}
	return image, nil
}

func paritySeal(h *Host, root, image string) (jsonx.Value, error) {
	v, err := replaySeal(h, root, []string{"task", "candidate", "measurements.json", "1", image, "60", "receipt.json"})
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func parityIsolated(h *Host, root, image string) ([]string, error) {
	result, err := replayIsolated(h, root, []string{"candidate", "task/hidden", image, "30"})
	if err != nil {
		return nil, err
	}
	tap, err := replayCompleted(result)
	if err != nil {
		return nil, err
	}
	if tap.Code != 0 {
		return nil, UsageError{Message: tap.Stdout}
	}
	v, err := replayGrade(outcomeParse(tap.Stdout, tap.Code), nil)
	if err != nil {
		return nil, err
	}
	return cockpitStrings(v, "passing"), nil
}

func Test_OutcomeReplayParityDockerTests_LiveDockerReplayVerifiesSealedResultsAllInputBindingsAndReceiptIntegrity(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	if !rt.Equal(h.Env.Var("DMB_REPLAY_DOCKER"), new("1")) {
		return
	}
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	image, err := parityReplaySetup(h, root)
	if err != nil {
		t.Fatal(err)
	}
	v, err := paritySeal(h, root, image)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(cockpitStrings(v, "passing"), []string{"answer"}) {
		t.Fatal("assert failed: !rt.Equal(cockpitStrings(v, \"passing\"), []string{\"answer\"})")
	}
	v2, err := replayCommand(h, root, []string{"receipt.json"})
	if err != nil {
		t.Fatal(err)
	}
	if boardRenderScore(v2, "passed") != 1 {
		t.Fatal("assert failed: boardRenderScore(v2, \"passed\") != 1")
	}
	for _, name := range []string{"task/project/solution.mjs", "candidate/solution.mjs", "task/hidden/answer.mjs", "task/prompt.txt", "measurements.json"} {
		path := nativeJoin(root, name)
		original, err := h.Fs.ReadText(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(path, original+"\n "); err != nil {
			t.Fatal(err)
		}
		result := rt.Try(replayCommand(h, root, []string{"receipt.json"}))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "replay inputs changed") {
			t.Fatal("assert failed: !(ok && failure.Message == \"replay inputs changed\")")
		}
		if err := h.Fs.WriteText(path, original); err != nil {
			t.Fatal(err)
		}
	}
	receipt := nativeJoin(root, "receipt.json")
	v3, err := h.Fs.ReadText(receipt)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := replayParse(v3)
	if err != nil {
		t.Fatal(err)
	}
	v5 := boardDisplay(sealed, "seal", "")
	v4, err := replayReadReceipt(h, receipt)
	if err != nil {
		t.Fatal(err)
	}
	if v5 != replayDigest(v4) {
		t.Fatal("assert failed: v5 != replayDigest(v4)")
	}
	for _, key := range []string{"stdout", "output", "verdict", "binding"} {
		if err := h.Fs.WriteText(receipt, tourPut(sealed, key, cockpitStr("tampered")).Encode()); err != nil {
			t.Fatal(err)
		}
		result := rt.Try(replayCommand(h, root, []string{"receipt.json"}))
		if result.Err == nil {
			t.Fatal("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "replay seal was modified") {
			t.Fatal("assert failed: !(ok && failure.Message == \"replay seal was modified\")")
		}
	}
}

func Test_OutcomeReplayParityDockerTests_LiveDockerReplayRejectsMismatchedSavedVerdictsAndChangedOutput(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	if !rt.Equal(h.Env.Var("DMB_REPLAY_DOCKER"), new("1")) {
		return
	}
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	image, err := parityReplaySetup(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "candidate/solution.mjs", "export const answer = 7;"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(paritySeal(h, root, image))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(UsageError)
	if !strings.Contains(errValue.Message, "saved verdict mismatch") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"saved verdict mismatch\")")
	}
	if fileExists(h, nativeJoin(root, "receipt.json")) {
		t.Fatal("assert failed: fileExists(h, nativeJoin(root, \"receipt.json\"))")
	}
	if err := freezeWrite(h, root, "task/hidden/answer.mjs", "import test from 'node:test'; import {randomUUID} from 'node:crypto'; console.log(randomUUID()); test('answer',()=>{});"); err != nil {
		t.Fatal(err)
	}
	if _, err := paritySeal(h, root, image); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(replayCommand(h, root, []string{"receipt.json"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure, ok := result2.Err.(UsageError)
	if !(ok && failure.Message == "reexecuted verdict or output mismatch") {
		t.Fatal("assert failed: !(ok && failure.Message == \"reexecuted verdict or output mismatch\")")
	}
}

func Test_OutcomeReplayParityDockerTests_LiveDockerReplayUsesFreshUnprivilegedWorkspacesAndExcludesMetadataFromBothMounts(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	if !rt.Equal(h.Env.Var("DMB_REPLAY_DOCKER"), new("1")) {
		return
	}
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	image, err := parityReplaySetup(h, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "task/hidden/answer.mjs", `import test from 'node:test'; import assert from 'node:assert/strict';
import fs from 'node:fs'; import os from 'node:os';
test('isolation',()=>{
  assert.equal(process.getuid(),65534);
  assert.equal(process.env.REPLAY_SECRET,undefined);
  assert.equal(process.env.DMB_REPLAY_DOCKER,undefined);
  assert.equal(Object.keys(os.networkInterfaces()).join(','),'lo');
  assert.throws(()=>fs.writeFileSync('/base/solution.mjs','bad'));
  assert.throws(()=>fs.writeFileSync('/work/.acceptance/answer.mjs','bad'));
  assert.throws(()=>fs.writeFileSync('/root/leak','bad'));
  const status=fs.readFileSync('/proc/self/status','utf8');
  assert.match(status,/CapEff:\s+0+/); assert.match(status,/NoNewPrivs:\s+1/);
  assert.equal(fs.existsSync('/work/marker'),false); fs.writeFileSync('/work/marker','ok');
});`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		v, err := parityIsolated(h, root, image)
		if err != nil {
			t.Fatal(err)
		}
		if !rt.Equal(v, []string{"isolation"}) {
			t.Fatal("assert failed: !rt.Equal(v, []string{\"isolation\"})")
		}
	}
	v, err := h.Fs.ReadText(nativeJoin(root, "candidate/solution.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	if v != "export const answer = 42;" {
		t.Fatal("assert failed: v != \"export const answer = 42;\"")
	}
	for _, name := range []string{".omp", ".scratch", ".worktrees", "node_modules", "nested/.git"} {
		if err := freezeWrite(h, root, "candidate/"+name+"/marker", "private"); err != nil {
			t.Fatal(err)
		}
	}
	if err := freezeWrite(h, root, "candidate/.git", "gitdir: private"); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "task/hidden/answer.mjs", `import test from 'node:test'; import assert from 'node:assert/strict';
import fs from 'node:fs'; import {answer} from '../solution.mjs';
test('answer',()=>{
  assert.equal(answer,42);
  for (const root of ['/base','/work'])
    for (const name of ['.git','.omp','.scratch','.worktrees','node_modules','nested/.git'])
      assert.equal(fs.existsSync(root+'/'+name),false,root+'/'+name);
});`); err != nil {
		t.Fatal(err)
	}
	v2, err := parityIsolated(h, root, image)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v2, []string{"answer"}) {
		t.Fatal("assert failed: !rt.Equal(v2, []string{\"answer\"})")
	}
	if _, err := paritySeal(h, root, image); err != nil {
		t.Fatal(err)
	}
	if !fileExists(h, nativeJoin(root, "candidate/.omp/marker")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(root, \"candidate/.omp/marker\"))")
	}
}

func Test_OutcomeReplayParityDockerTests_LiveDockerReplayKeepsOriginalBaselineAssertionsWithoutChangingTheCandidate(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	if !rt.Equal(h.Env.Var("DMB_REPLAY_DOCKER"), new("1")) {
		return
	}
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	image, err := parityReplaySetup(h, root)
	if err != nil {
		t.Fatal(err)
	}
	spec := "import test from 'node:test'; import assert from 'node:assert/strict'; import {answer} from '../solution.mjs'; test('baseline',()=>assert.ok(answer>=0));"
	if err := freezeWrite(h, root, "task/project/test/original.mjs", spec); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "candidate/test/original.mjs", "throw Error('not the frozen spec');"); err != nil {
		t.Fatal(err)
	}
	check, err := freezeRead(h, nativeJoin(root, "task/hidden/answer.mjs"), false)
	if err != nil {
		t.Fatal(err)
	}
	data := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "checks", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "answer.mjs", B: cockpitStr(check)}})}, rt.Tuple2[string, jsonx.Value]{A: "specs", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "test/original.mjs", B: cockpitStr(spec)}})}, rt.Tuple2[string, jsonx.Value]{A: "required", B: modelList([]string{"answer"})}, rt.Tuple2[string, jsonx.Value]{A: "maintenance", B: modelList([]string{})}, rt.Tuple2[string, jsonx.Value]{A: "fixes", B: modelList([]string{"answer"})}, rt.Tuple2[string, jsonx.Value]{A: "baseline_required", B: modelList([]string{"baseline"})}})
	v, err := outcomeDigest(data)
	if err != nil {
		t.Fatal(err)
	}
	frozen := tourPut(data, "digest", cockpitStr(v))
	if err := freezeWrite(h, root, "key.json", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "oracle", B: frozen}}).Encode()); err != nil {
		t.Fatal(err)
	}
	attempt := ReplayAttempt{Candidate: "candidate", Oracle: "task/hidden", Image: image, Timeout: 30, Frozen: new(frozen)}
	v2, err := replayRunAttempt(h, root, attempt, false)
	if err != nil {
		t.Fatal(err)
	}
	pair, err := impactSummaryArray(v2, "replay")
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(pair[0], "approved") {
		t.Fatal("assert failed: !mcpBool(pair[0], \"approved\")")
	}
	v3, err := h.Fs.ReadText(nativeJoin(root, "candidate/test/original.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "throw Error('not the frozen spec');" {
		t.Fatal("assert failed: v3 != \"throw Error('not the frozen spec');\"")
	}
	if err := freezeWrite(h, root, "measurements.json", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "1", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "hidden", B: pair[0]}})}}).Encode()); err != nil {
		t.Fatal(err)
	}
	if _, err := paritySeal(h, root, image); err != nil {
		t.Fatal(err)
	}
	v4, err := replayCommand(h, root, []string{"receipt.json"})
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v4, "baseline_preserved") {
		t.Fatal("assert failed: !mcpBool(v4, \"baseline_preserved\")")
	}
	if err := freezeWrite(h, root, "candidate/test/original.mjs", "throw Error('candidate replacement');"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(replayCommand(h, root, []string{"receipt.json"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "replay inputs changed") {
		t.Fatal("assert failed: !(ok && failure.Message == \"replay inputs changed\")")
	}
}

func Test_OutcomeReplayParityDockerTests_LiveDockerReplayRejectsUnstagedOrNoisyInputsAndRemovesTimedOutContainers(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	if !rt.Equal(h.Env.Var("DMB_REPLAY_DOCKER"), new("1")) {
		return
	}
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	image, err := parityReplaySetup(h, root)
	if err != nil {
		t.Fatal(err)
	}
	request := ReplayRequest{Project: "candidate", Oracle: "task/hidden", Image: image, Timeout: 1, Tests: []string{".acceptance/answer.mjs"}}
	result := rt.Try(replayExecute(h, root, request))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "expected a replay staging directory") {
		t.Fatal("assert failed: !(ok && failure.Message == \"expected a replay staging directory\")")
	}
	request.Project = ".scratch/tmp/replay-test/candidate"
	if err := f2pMkdir(h, nativeJoin(root, ".scratch/tmp/replay-test")); err != nil {
		t.Fatal(err)
	}
	if _, err := replayStage(h, root, []string{"candidate", request.Project, "candidate"}); err != nil {
		t.Fatal(err)
	}
	staged, err := workflowInside(h, root, request.Project)
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, staged, "nested/.git", "runtime metadata"); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(replayExecute(h, root, request))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result2.Err.(UsageError)
	if !strings.Contains(errValue.Message, "runtime metadata in staged replay input") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"runtime metadata in staged replay input\")")
	}
	if err := h.Fs.RemoveTree(nativeJoin(staged, "nested")); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "task/hidden/answer.mjs", "process.stdout.write('x'.repeat(5*1024*1024));"); err != nil {
		t.Fatal(err)
	}
	result3 := rt.Try(replayIsolated(h, root, []string{"candidate", "task/hidden", image, "10"}))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure2, ok2 := result3.Err.(UsageError)
	if !(ok2 && failure2.Message == "isolated output exceeds replay limit") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"isolated output exceeds replay limit\")")
	}
	if err := freezeWrite(h, root, "task/hidden/answer.mjs", "setInterval(()=>{},1000);"); err != nil {
		t.Fatal(err)
	}
	request.Oracle = ".scratch/tmp/replay-hidden/candidate"
	if err := f2pMkdir(h, nativeJoin(root, ".scratch/tmp/replay-hidden")); err != nil {
		t.Fatal(err)
	}
	if _, err := replayStage(h, root, []string{"task/hidden", request.Oracle, "oracle"}); err != nil {
		t.Fatal(err)
	}
	v, err := replayExecute(h, root, request)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v, "timed_out") {
		t.Fatal("assert failed: !mcpBool(v, \"timed_out\")")
	}
	label := replayDigest(cockpitStr(staged))
	names, err := replayDockerOutput(h, root, []string{"ps", "-a", "--filter", "label=dmb.replay.project=" + label, "--format", "{{.Names}}"}, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !(names.Status.Exited() && names.Status.Number == 0 && rt.Trim(rt.Lossy(names.Stdout)) == "") {
		t.Fatal("assert failed: !(names.Status.Exited() && names.Status.Number == 0 && rt.Trim(rt.Lossy(names.Stdout)) == \"\")")
	}
}
