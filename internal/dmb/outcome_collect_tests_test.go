package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeCollectTests_CollectionPathsAcceptOnlyPrivateStageNamesAndLowercaseRunSlugs(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	paths, err := outcomeCollectArgs(h, "/repo", []string{"collect-a1_b", "split", "first"})
	if err != nil {
		t.Fatal(err)
	}
	if paths.Display != nativeJoin(".scratch", "split-first-review") {
		t.Fatal("assert failed: paths.Display != nativeJoin(\".scratch\", \"split-first-review\")")
	}
	if paths.Runs != nativeJoin("/repo", ".scratch/split-first-runs") {
		t.Fatal("assert failed: paths.Runs != nativeJoin(\"/repo\", \".scratch/split-first-runs\")")
	}
	if rt.Try(outcomeCollectArgs(h, "/repo", []string{"collect-", "split"})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeCollectArgs(h, \"/repo\", []string{\"collect-\", \"split\"})).Err == nil")
	}
	if rt.Try(outcomeCollectArgs(h, "/repo", []string{"collect-a/b", "split"})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeCollectArgs(h, \"/repo\", []string{\"collect-a/b\", \"split\"})).Err == nil")
	}
	if rt.Try(outcomeCollectArgs(h, "/repo", []string{"collect-t", "../task"})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeCollectArgs(h, \"/repo\", []string{\"collect-t\", \"../task\"})).Err == nil")
	}
	if rt.Try(outcomeCollectArgs(h, "/repo", []string{"collect-t", "split", "ID"})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeCollectArgs(h, \"/repo\", []string{\"collect-t\", \"split\", \"ID\"})).Err == nil")
	}
}

func Test_OutcomeCollectTests_CollectionVerifiesTheFrozenOracleBeforeCreatingThePack(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	paths, err := outcomeCollectArgs(h, "/repo", []string{"collect-test", "split"})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(paths.Source); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(paths.Runs); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(paths.Stage); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(paths.Source, "base.js"), "base"); err != nil {
		t.Fatal(err)
	}
	key, err := jsonx.Parse(`{"oracle":{"digest":"wrong"},"seed":1,"candidates":{"1":{}}}`)
	if err != nil {
		t.Fatal(err)
	}
	file := nativeJoin(paths.Runs, "key.json")
	if err := h.Fs.WriteText(file, key.Encode()); err != nil {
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
	v, ok2 := key.Get("oracle")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	digest, err := outcomeDigest(v)
	if err != nil {
		t.Fatal(err)
	}
	oracle := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "digest", B: cockpitStr(digest)}})
	if err := h.Fs.WriteText(file, tourPut(key, "oracle", oracle).Encode()); err != nil {
		t.Fatal(err)
	}
	result2, err := outcomePrepareCollection(h, "/repo", []string{"collect-test", "split"})
	if err != nil {
		t.Fatal(err)
	}
	v2, ok3 := result2.Get("assignments")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v2.Encode() != `[["1","A"]]` {
		t.Fatal("assert failed: v2.Encode() != `[[\"1\",\"A\"]]`")
	}
	v3, err := h.Fs.ReadText(nativeJoin(paths.Stage, "pack/base/base.js"))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "base" {
		t.Fatal("assert failed: v3 != \"base\"")
	}
	if rt.Try2(outcomePreparePack(h, paths)).Err == nil {
		t.Fatal("assert failed: rt.Try2(outcomePreparePack(h, paths)).Err == nil")
	}
}

func Test_OutcomeCollectTests_CollectionPublicationRefusesPartialStagingAndPreservesPreviousEvidenceOnCollision(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	paths, err := outcomeCollectArgs(h, "/repo", []string{"collect-test", "split"})
	if err != nil {
		t.Fatal(err)
	}
	next := nativeJoin(paths.Stage, "pack")
	archive := paths.Stage + ".previous"
	measurements := nativeJoin(paths.Runs, "measurements.json")
	if err := h.Fs.MakeDirAll(paths.Runs); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(paths.Pack); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(next); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(paths.Pack, "old"), "old"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(next, "new"), "new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(measurements, "old"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(outcomeSwapPack(h, paths))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "missing staged pack or measurements") {
		t.Fatal("assert failed: !(ok && failure.Message == \"missing staged pack or measurements\")")
	}
	if err := h.Fs.WriteText(nativeJoin(paths.Stage, "measurements.json"), "new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(archive); err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(outcomeSwapPack(h, paths))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "cannot archive the previous review pack") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"cannot archive the previous review pack\")")
	}
	v, err := h.Fs.ReadText(measurements)
	if err != nil {
		t.Fatal(err)
	}
	if v != "old" {
		t.Fatal("assert failed: v != \"old\"")
	}
	if !fileExists(h, nativeJoin(paths.Pack, "old")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(paths.Pack, \"old\"))")
	}
	if err := h.Fs.RemoveTree(archive); err != nil {
		t.Fatal(err)
	}
	v2, err := outcomeSwapPack(h, paths)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	v3, err := h.Fs.ReadText(measurements)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "new" {
		t.Fatal("assert failed: v3 != \"new\"")
	}
	if !fileExists(h, nativeJoin(paths.Pack, "new")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(paths.Pack, \"new\"))")
	}
	if !(!wsIsDir(h, archive) && !wsIsDir(h, next)) {
		t.Fatal("assert failed: !(!wsIsDir(h, archive) && !wsIsDir(h, next))")
	}
}

func Test_OutcomeCollectTests_CollectionRestoresThePreviousPackIfMeasurementsCannotBeReplaced(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	paths, err := outcomeCollectArgs(h, "/repo", []string{"collect-test", "split"})
	if err != nil {
		t.Fatal(err)
	}
	next := nativeJoin(paths.Stage, "pack")
	collision := nativeJoin(paths.Runs, "measurements.json")
	if err := h.Fs.MakeDirAll(collision); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(collision, "keep"), "keep"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(paths.Pack); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(next); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(paths.Pack, "old"), "old"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(next, "new"), "new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(paths.Stage, "measurements.json"), "new"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(outcomeSwapPack(h, paths)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeSwapPack(h, paths)).Err == nil")
	}
	if !fileExists(h, nativeJoin(paths.Pack, "old")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(paths.Pack, \"old\"))")
	}
	if !fileExists(h, nativeJoin(next, "new")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(next, \"new\"))")
	}
	if !fileExists(h, nativeJoin(collision, "keep")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(collision, \"keep\"))")
	}
}

func Test_OutcomeCollectTests_CollectionFileReadsAreSortedUniqueAndRequireObjectArguments(t *testing.T) {
	read, err := jsonx.Parse(`{"name":"read","args":{"path":"test.js"}}`)
	if err != nil {
		t.Fatal(err)
	}
	empty, err := jsonx.Parse(`{"name":"read","args":{}}`)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := outcomeCollectReads([]jsonx.Value{read, empty, read})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(paths, []string{"None", "test.js"}) {
		t.Fatal("assert failed: !rt.Equal(paths, []string{\"None\", \"test.js\"})")
	}
	invalid, err := jsonx.Parse(`{"name":"read","args":"invalid"}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(outcomeCollectReads([]jsonx.Value{invalid}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "read event must have an arguments object") {
		t.Fatal("assert failed: !(ok && failure.Message == \"read event must have an arguments object\")")
	}
}

func Test_OutcomeCollectTests_CollectionOptionErrorsLeaveNoTemporaryStagingDirectories(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Env = sys.NewEnv()
	root := "/repo"
	scratch := nativeJoin(root, ".scratch")
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		t.Fatal(err)
	}
	result := rt.Try2(outcomeCollectCommand(h, root, []string{"--task"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "missing value for --task") {
		t.Fatal("assert failed: !(ok && failure.Message == \"missing value for --task\")")
	}
	result2 := rt.Try2(outcomeCollectCommand(h, root, []string{"--unknown", "v"}))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "unexpected collection option: --unknown") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"unexpected collection option: --unknown\")")
	}
	if rt.Try2(outcomeCollectCommand(h, root, []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try2(outcomeCollectCommand(h, root, []string{})).Err == nil")
	}
	v, err := h.Fs.List(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 0 {
		t.Fatal("assert failed: len(v) != 0")
	}
}
