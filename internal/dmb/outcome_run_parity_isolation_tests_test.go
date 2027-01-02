package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeRunParityIsolationTests_OutcomeRuntimeQuotesModelOverridesAndRefusesMissingRunDirectories(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	model := "provider/model:\"quoted\"\\id\n  modelFallback: true\x00\x7fé😀"
	if err := outcomeWriteRuntimeConfig(h, "/repo", model); err != nil {
		t.Fatal(err)
	}
	var expected strings.Builder
	expected.WriteString(`retry:
  modelFallback: false
  fallbackChains: {}
prewalk:
  enabled: false
task:
  perCallModel: false
  agentModelOverrides:
`)
	quoted := `"provider/model:\"quoted\"\\id\n  modelFallback: true\u0000\u007f\u00e9\ud83d\ude00"`
	for _, agent := range []string{"task", "scout", "reviewer", "security-reviewer", "sonic"} {
		expected.WriteString("    " + agent + ": " + quoted + "\n")
	}
	v, err := h.Fs.ReadText("/repo/runtime.yml")
	if err != nil {
		t.Fatal(err)
	}
	if v != workflowLocalText(expected.String()) {
		t.Fatal("assert failed: v != workflowLocalText(expected.String())")
	}
	result := rt.TryUnit(outcomeWriteRuntimeConfig(h, "/repo/missing", model))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(UsageError)
	if !(strings.Contains(errValue.Message, "missing run directory") && !wsIsDir(h, "/repo/missing")) {
		t.Fatal("assert failed: !(strings.Contains(errValue.Message, \"missing run directory\") && !wsIsDir(h, \"/repo/missing\"))")
	}
}

func Test_OutcomeRunParityIsolationTests_OutcomeRunIDsCannotEscapeScratchOrReuseEvidenceAcrossRuns(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	root := "/repo"
	if err := h.Fs.MakeDirAll("/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"../outside", "/outside", "C:/outside", "", "one/two"} {
		result := rt.Try(outcomeSetup(h, root, []string{"--task", "kitty", "--run-id", value}))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		errValue := result.Err.(UsageError)
		if !strings.Contains(errValue.Message, "lowercase project slugs") {
			t.Fatal("assert failed: !strings.Contains(errValue.Message, \"lowercase project slugs\")")
		}
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "first", B: "second"}, rt.Tuple2[string, string]{A: "second", B: "first"}} {
		result := rt.Try2(outcomeCollectCommand(h, root, []string{"--task", "kitty", "--run-id", item.A}))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		errValue := result.Err.(UsageError)
		if !(strings.Contains(errValue.Message, "kitty-"+item.A+"-runs") && !strings.Contains(errValue.Message, "kitty-"+item.B+"-runs")) {
			t.Fatal("assert failed: !(strings.Contains(errValue.Message, \"kitty-\" + item.A + \"-runs\") && !strings.Contains(errValue.Message, \"kitty-\" + item.B + \"-runs\"))")
		}
	}
	if err := h.Fs.MakeDirAll("/repo/evals/outcome/tasks/kitty/project"); err != nil {
		t.Fatal(err)
	}
	runs := "/repo/.scratch/kitty-preserve-runs"
	if err := h.Fs.MakeDirAll(runs); err != nil {
		t.Fatal(err)
	}
	saved := `{"candidates":{"1":{}}}`
	if err := freezeWrite(h, runs, "key.json", saved); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(outcomeSetup(h, root, []string{"--task", "kitty", "--run-id", "preserve"}))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	bad := result.Err.(UsageError)
	if !strings.Contains(bad.Message, "preserve its evidence") {
		t.Fatal("assert failed: !strings.Contains(bad.Message, \"preserve its evidence\")")
	}
	previous := "[\"prior-command\"]\n"
	if err := freezeWrite(h, runs, "1/command.json", previous); err != nil {
		t.Fatal(err)
	}
	key, err := jsonx.Parse(saved)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(evalPreparedCandidates(h, "/repo/.scratch", runs, "kitty-preserve", key))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	failure := result2.Err.(UsageError)
	if !strings.Contains(failure.Message, "already exist") {
		t.Fatal("assert failed: !strings.Contains(failure.Message, \"already exist\")")
	}
	v, err := h.Fs.ReadText(runs + "/1/command.json")
	if err != nil {
		t.Fatal(err)
	}
	if v != workflowLocalText(previous) {
		t.Fatal("assert failed: v != workflowLocalText(previous)")
	}
	if fileExists(h, runs+"/1/events.jsonl") {
		t.Fatal("assert failed: fileExists(h, runs + \"/1/events.jsonl\")")
	}
	evidence := "{\"evidence\":\"keep\"}\n"
	for _, name := range []string{"1", "judge-1"} {
		if err := freezeWrite(h, runs, name+"/events.jsonl", evidence); err != nil {
			t.Fatal(err)
		}
	}
	if rt.Try(evalPreparedCandidates(h, "/repo/.scratch", runs, "kitty-preserve", key)).Err == nil {
		t.Fatal("assert failed: rt.Try(evalPreparedCandidates(h, \"/repo/.scratch\", runs, \"kitty-preserve\", key)).Err == nil")
	}
	result3 := rt.Try(evalJudgeDirs(h, runs))
	if result3.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	judge := result3.Err.(UsageError)
	if !strings.Contains(judge.Message, "already exist") {
		t.Fatal("assert failed: !strings.Contains(judge.Message, \"already exist\")")
	}
	for _, name2 := range []string{"1", "judge-1"} {
		v2, err := h.Fs.ReadText(runs + "/" + name2 + "/events.jsonl")
		if err != nil {
			t.Fatal(err)
		}
		if v2 != workflowLocalText(evidence) {
			t.Fatal("assert failed: v2 != workflowLocalText(evidence)")
		}
	}
	v2, err := h.Fs.ReadText(runs + "/key.json")
	if err != nil {
		t.Fatal(err)
	}
	if !(v2 == saved && !fileExists(h, runs+"/judge-models.json")) {
		t.Fatal("assert failed: !(v2 == saved && !fileExists(h, runs + \"/judge-models.json\"))")
	}
}

func Test_OutcomeRunParityIsolationTests_OutcomeCollectionPublishesOnlyCompleteEvidenceUnderAnExclusiveLock(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	paths, err := outcomeCollectArgs(h, root, []string{"collect-invalid", "kitty", "probe"})
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, "evals/outcome/tasks/kitty/project/data.txt", "new base"); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, ".scratch/kitty-probe-review/previous-evidence.txt", "keep me"); err != nil {
		t.Fatal(err)
	}
	old := nativeJoin(paths.Pack, "previous-evidence.txt")
	file := nativeJoin(paths.Runs, "key.json")
	measurements := nativeJoin(paths.Runs, "measurements.json")
	key, err := jsonx.Parse(`{"seed":7,"candidates":{"12":{},"2":{}},"oracle":{"checks":{},"digest":"wrong"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, root, ".scratch/kitty-probe-runs/key.json", key.Encode()); err != nil {
		t.Fatal(err)
	}
	if err := f2pMkdir(h, paths.Stage); err != nil {
		t.Fatal(err)
	}
	result := rt.Try2(outcomePreparePack(h, paths))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "frozen oracle digest mismatch") {
		t.Fatal("assert failed: !(ok && failure.Message == \"frozen oracle digest mismatch\")")
	}
	if wsIsDir(h, nativeJoin(paths.Stage, "pack")) {
		t.Fatal("assert failed: wsIsDir(h, nativeJoin(paths.Stage, \"pack\"))")
	}
	oracle, ok2 := key.Get("oracle")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v, err := outcomeDigest(oracle)
	if err != nil {
		t.Fatal(err)
	}
	valid := tourPut(oracle, "digest", cockpitStr(v))
	if err := h.Fs.WriteText(file, tourPut(key, "oracle", valid).Encode()); err != nil {
		t.Fatal(err)
	}
	missing := nativeJoin(root, "missing")
	if err := h.Fs.Rename(paths.Source, missing); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try2(outcomePreparePack(h, paths))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result2.Err.(UsageError)
	if !strings.Contains(errValue.Message, "missing directory") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"missing directory\")")
	}
	v2, err := h.Fs.ReadText(old)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "keep me" {
		t.Fatal("assert failed: v2 != \"keep me\"")
	}
	if err := h.Fs.Rename(missing, paths.Source); err != nil {
		t.Fatal(err)
	}
	next, err := outcomeCollectArgs(h, root, []string{"collect-ok_1", "kitty", "probe"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f2pMkdir(h, next.Stage); err != nil {
		t.Fatal(err)
	}
	_, result3, err := outcomePreparePack(h, next)
	if err != nil {
		t.Fatal(err)
	}
	if result3.Encode() != `[["2","B"],["12","A"]]` {
		t.Fatal("assert failed: result3.Encode() != `[[\"2\",\"B\"],[\"12\",\"A\"]]`")
	}
	v3, err := h.Fs.ReadText(nativeJoin(next.Stage, "pack/base/data.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "new base" {
		t.Fatal("assert failed: v3 != \"new base\"")
	}
	result4 := rt.Try2(outcomeCollectCommand(h, root, []string{"--task", "kitty", "--run-id", "probe"}))
	if result4.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	incomplete := result4.Err.(UsageError)
	if !strings.Contains(incomplete.Message, "candidate is missing its folder") {
		t.Fatal("assert failed: !strings.Contains(incomplete.Message, \"candidate is missing its folder\")")
	}
	v4, err := h.Fs.ReadText(old)
	if err != nil {
		t.Fatal(err)
	}
	if !(v4 == "keep me" && !fileExists(h, measurements)) {
		t.Fatal("assert failed: !(v4 == \"keep me\" && !fileExists(h, measurements))")
	}
	if err := h.Fs.WriteText(nativeJoin(next.Stage, "measurements.json"), "{}\n"); err != nil {
		t.Fatal(err)
	}
	fd, err := h.Fs.Open(nativeJoin(paths.Runs, "collection-publish.lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		_ = err.(sys.IoError)
		_ = h.Fs.Close(fd)
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	competing := rt.Try(outcomePublishPack(h, next))
	if err := h.Fs.Close(fd); err != nil {
		t.Fatal(err)
	}
	if competing.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	busy := competing.Err.(UsageError)
	if !strings.Contains(busy.Message, "publication lock unavailable") {
		t.Fatal("assert failed: !strings.Contains(busy.Message, \"publication lock unavailable\")")
	}
	v5, err := h.Fs.ReadText(old)
	if err != nil {
		t.Fatal(err)
	}
	if !(v5 == "keep me" && !fileExists(h, measurements)) {
		t.Fatal("assert failed: !(v5 == \"keep me\" && !fileExists(h, measurements))")
	}
	if err := f2pMkdir(h, measurements); err != nil {
		t.Fatal(err)
	}
	if rt.Try(outcomePublishPack(h, next)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomePublishPack(h, next)).Err == nil")
	}
	v6, err := h.Fs.ReadText(old)
	if err != nil {
		t.Fatal(err)
	}
	if v6 != "keep me" {
		t.Fatal("assert failed: v6 != \"keep me\"")
	}
	if err := h.Fs.RemoveTree(measurements); err != nil {
		t.Fatal(err)
	}
	if _, err := outcomePublishPack(h, next); err != nil {
		t.Fatal(err)
	}
	v7, err := h.Fs.ReadText(measurements)
	if err != nil {
		t.Fatal(err)
	}
	if v7 != "{}\n" {
		t.Fatal("assert failed: v7 != \"{}\\n\"")
	}
	v8, err := h.Fs.ReadText(nativeJoin(next.Pack, "base/data.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if v8 != "new base" {
		t.Fatal("assert failed: v8 != \"new base\"")
	}
	if !(!fileExists(h, old) && !wsIsDir(h, next.Stage+".previous")) {
		t.Fatal("assert failed: !(!fileExists(h, old) && !wsIsDir(h, next.Stage + \".previous\"))")
	}
}

func Test_OutcomeRunParityIsolationTests_OutcomeComparisonNormalizesMalformedTextAndExcludesNestedRuntimeState(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	root, err := parityWork(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = h.Fs.RemoveTree(root)
	}()
	if err := freezeWrite(h, root, "project/empty.txt", ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".git", ".omp", ".scratch", ".worktrees", "node_modules"} {
		if err := freezeWrite(h, root, "project/src/"+name+"/excluded", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.Write(nativeJoin(root, "project/src/z.txt"), []byte{97, 13, 10, 98, 13, 99, 255}); err != nil {
		t.Fatal(err)
	}
	v, err := outcomeSnapshotCommand(h, root, []string{"project"})
	if err != nil {
		t.Fatal(err)
	}
	if v != `{"empty.txt":"","src/z.txt":"a\nb\nc�"}` {
		t.Fatal("assert failed: v != `{\"empty.txt\":\"\",\"src/z.txt\":\"a\\nb\\nc�\"}`")
	}
	result := rt.Try(outcomeSnapshotCommand(h, root, []string{".."}))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(UsageError)
	if !strings.Contains(errValue.Message, "within the repository") {
		t.Fatal("assert failed: !strings.Contains(errValue.Message, \"within the repository\")")
	}
	if sys.Target() != sys.Windows {
		if err := h.Fs.WriteText(nativeJoin(root, "project")+"/src\\z.txt", "must not alias"); err != nil {
			t.Fatal(err)
		}
		result2 := rt.Try(outcomeSnapshotCommand(h, root, []string{"project"}))
		if result2.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		unsafePath := result2.Err.(UsageError)
		if !strings.Contains(unsafePath.Message, "unsafe relative path") {
			t.Fatal("assert failed: !strings.Contains(unsafePath.Message, \"unsafe relative path\")")
		}
	}
}

func Test_OutcomeRunParityIsolationTests_OutcomeBlindTranscriptPreservesRawCallsAndRedactsProjectNamesBeforeTruncation(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	run := "/repo/runs"
	if err := h.Fs.MakeDirAll(run); err != nil {
		t.Fatal(err)
	}
	xs := strings.Repeat("x", 392)
	event := "{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"Used Deepmode playbooks in C:/work\\\\kitty-1 (KITTY-1), see `.omp/./skills/build/SKILL.md`.\"},{\"type\":\"toolCall\",\"name\":\"read\",\"arguments\":{\"path\":\"LONG C:\\\\work\\\\kitty-1\"}},{\"type\":\"toolCall\",\"name\":\"read\",\"arguments\":{\"path\":\"skill://deepmodebot\"}},{\"type\":\"toolCall\",\"name\":\"list\",\"arguments\":{\"path\":\"src\",\"context\":[{\"file\":\".OMP\\\\./SKILLS\\\\review\"}]}},{\"type\":\"toolCall\",\"name\":\"grep\\r\",\"arguments\":{\"pattern\":\"one\\rtwo\"}}]}}"
	if err := freezeWrite(h, run, "events.jsonl", rt.Replace(event, "LONG", xs)); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, run, "sessions/s1/worker.jsonl", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","name":"read","arguments":{"path":"C:/work/kitty-1"}}]}}`); err != nil {
		t.Fatal(err)
	}
	v, err := outcomeReadRun(h, "/repo", []string{"runs", "C:/work/kitty-1", "kitty"})
	if err != nil {
		t.Fatal(err)
	}
	packet, err := impactSummaryArray(v, "transcript")
	if err != nil {
		t.Fatal(err)
	}
	blind, ok := rt.Pop(&packet)
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v3 := tourRows(packet)
	v2, err := outcomeReadRun(h, "/repo", []string{"runs"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v3, v2) {
		t.Fatal("assert failed: !rt.Equal(v3, v2)")
	}
	if !rt.Equal(packet[0].AsString(), new("Used Deepmode playbooks in C:/work\\kitty-1 (KITTY-1), see `.omp/./skills/build/SKILL.md`.")) {
		t.Fatal("assert failed: !rt.Equal(packet[0].AsString(), new(\"Used Deepmode playbooks in C:/work\\\\kitty-1 (KITTY-1), see `.omp/./skills/build/SKILL.md`.\"))")
	}
	calls, err := impactSummaryArray(packet[3], "calls")
	if err != nil {
		t.Fatal(err)
	}
	v4, ok2 := calls[0].Get("args")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(v4, "path", "") != xs+" C:\\work\\kitty-1" {
		t.Fatal("assert failed: boardDisplay(v4, \"path\", \"\") != xs + \" C:\\\\work\\\\kitty-1\"")
	}
	if boardDisplay(blind, "reply", "") != "Used the workflow checklists in <project> (<project>), see `<skill>`.\n" {
		t.Fatal("assert failed: boardDisplay(blind, \"reply\", \"\") != \"Used the workflow checklists in <project> (<project>), see `<skill>`.\\n\"")
	}
	if rt.Trim(boardDisplay(blind, "actions", "")) != "read: "+xs+" <projec\ngrep : one two\n[helper] read: <project>" {
		t.Fatal("assert failed: rt.Trim(boardDisplay(blind, \"actions\", \"\")) != \"read: \" + xs + \" <projec\\ngrep : one two\\n[helper] read: <project>\"")
	}
}
