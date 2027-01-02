package dmb

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GithubUpdateTests_LocalUpdateAcceptsCanonicalCheckoutOriginsAndRejectsForks(t *testing.T) {
	if !ghuCanonical("https://github.com/TimothyVang/deepmodebot.git") {
		t.Fatal("assert failed: !ghuCanonical(\"https://github.com/TimothyVang/deepmodebot.git\")")
	}
	if !ghuCanonical("git@github.com:TimothyVang/deep-mode.git") {
		t.Fatal("assert failed: !ghuCanonical(\"git@github.com:TimothyVang/deep-mode.git\")")
	}
	if !ghuCanonical(" ssh://git@github.com/TimothyVang/DeepModeBot/ ") {
		t.Fatal("assert failed: !ghuCanonical(\" ssh://git@github.com/TimothyVang/DeepModeBot/ \")")
	}
	if ghuCanonical("https://github.com/someone-else/deepmodebot.git") {
		t.Fatal("assert failed: ghuCanonical(\"https://github.com/someone-else/deepmodebot.git\")")
	}
	if ghuCanonical("https://github.com/TimothyVang/deepmodebot-backup.git") {
		t.Fatal("assert failed: ghuCanonical(\"https://github.com/TimothyVang/deepmodebot-backup.git\")")
	}
	if !ghuGenerated("foo/__pycache__/bar.pyc") {
		t.Fatal("assert failed: !ghuGenerated(\"foo/__pycache__/bar.pyc\")")
	}
	if ghuGenerated("src/lib.rs") {
		t.Fatal("assert failed: ghuGenerated(\"src/lib.rs\")")
	}
	if err := ghuCleanStatus("?? foo/__pycache__/bar.pyc\x00", false); err != nil {
		t.Fatal(err)
	}
	if err := ghuCleanStatus(".pytest_cache/status\x00", true); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(ghuCleanStatus(" M .pytest_cache/status\x00", false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghuCleanStatus(\" M .pytest_cache/status\\x00\", false)).Err == nil")
	}
	if rt.TryUnit(ghuCleanStatus("?? new.md\x00", false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghuCleanStatus(\"?? new.md\\x00\", false)).Err == nil")
	}
	if rt.TryUnit(ghuCleanStatus("private.txt\x00", true)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghuCleanStatus(\"private.txt\\x00\", true)).Err == nil")
	}
}

func Test_GithubUpdateTests_LocalUpdateCopyPlanningRejectsCaseCollisionsAndPreservesUnknownFiles(t *testing.T) {
	old := GhuTree{}
	old.Files.Insert("README.md", rt.Tuple2[string, string]{A: "abc", B: "100644"})
	current := rt.Clone(old)
	current.Files.Insert("Notes.md", rt.Tuple2[string, string]{A: "def", B: "100644"})
	plan := GhuPlan{Previous: rt.Clone(old), Desired: rt.Clone(old), Base: "old", Sha: "new"}
	if !ghuMatches(old, current) {
		t.Fatal("assert failed: !ghuMatches(old, current)")
	}
	if err := ghuCollisions(current, plan, false); err != nil {
		t.Fatal(err)
	}
	plan.Desired.Files.Insert("notes.md", rt.Tuple2[string, string]{A: "def", B: "100644"})
	result := rt.TryUnit(ghuCollisions(current, plan, false))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "canonical file differs only in letter case from a local file: notes.md; preserved") {
		t.Fatal("assert failed: !(ok && failure.Message == \"canonical file differs only in letter case from a local file: notes.md; preserved\")")
	}
	if plan.Desired.Files.Remove("notes.md") == nil {
		t.Fatal("assert failed: plan.Desired.Files.Remove(\"notes.md\") == nil")
	}
	plan.Desired.Files.Insert("Notes.md", rt.Tuple2[string, string]{A: "def", B: "100644"})
	if rt.TryUnit(ghuCollisions(current, plan, false)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghuCollisions(current, plan, false)).Err == nil")
	}
	if err := ghuCollisions(current, plan, true); err != nil {
		t.Fatal(err)
	}
	current.Files.Insert("Notes.md", rt.Tuple2[string, string]{A: "changed", B: "100644"})
	if rt.TryUnit(ghuCollisions(current, plan, true)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghuCollisions(current, plan, true)).Err == nil")
	}
}

func Test_GithubUpdateTests_LocalUpdateRejectsNonregularCanonicalTreeEntriesAndPathsOutsidePrefix(t *testing.T) {
	id := ghuBlob([]byte(""))
	tree, err := ghuParseTree("100644 blob "+id+"\tplugin/file\x00", "plugin")
	if err != nil {
		t.Fatal(err)
	}
	pair, ok := tree.Files.Get("file")
	v, v2 := pair.A, pair.B
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if (rt.Tuple2[string, string]{A: v, B: v2}) != (rt.Tuple2[string, string]{A: id, B: "100644"}) {
		t.Fatal("assert failed: (rt.Tuple2[string, string]{A: v, B: v2}) != (rt.Tuple2[string, string]{A: id, B: \"100644\"})")
	}
	for _, bad := range []string{"120000 blob " + id + "\tplugin/link", "100644 blob " + id + "\tplugin/../file", "100644 blob " + id + "\tother/file", "160000 commit " + id + "\tplugin/submodule"} {
		if rt.Try(ghuParseTree(bad, "plugin")).Err == nil {
			t.Fatal("assert failed: rt.Try(ghuParseTree(bad, \"plugin\")).Err == nil")
		}
	}
	expected := hex.EncodeToString(rt.SHA256([]byte(`{"file":["` + id + `","100644"]}`)))
	if ghuBackupKey(tree) != expected {
		t.Fatal("assert failed: ghuBackupKey(tree) != expected")
	}
}

func Test_GithubUpdateTests_LocalUpdateParsesAliasCopySourceAndPreviewFlags(t *testing.T) {
	opts, err := ghuOptions([]string{"--repo", "copy", "--source", "source", "--prefix", "plugins/deepmodebot", "--dry-run", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Target == "copy" && rt.Equal(opts.Source, new("source")) && rt.Equal(opts.Prefix, new("plugins/deepmodebot"))) {
		t.Fatal("assert failed: !(opts.Target == \"copy\" && rt.Equal(opts.Source, new(\"source\")) && rt.Equal(opts.Prefix, new(\"plugins/deepmodebot\")))")
	}
	if !(opts.JSON && opts.Dry) {
		t.Fatal("assert failed: !(opts.JSON && opts.Dry)")
	}
	if rt.Try(ghuOptions([]string{"--target"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ghuOptions([]string{\"--target\"})).Err == nil")
	}
	if rt.Try(ghuOptions([]string{"--bad", "value"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ghuOptions([]string{\"--bad\", \"value\"})).Err == nil")
	}
}

func Test_GithubUpdateTests_BotUpdateReportsMissingTargetWithoutConsultingGit(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	h.Stdio = sys.CaptureStdio()
	h.Random = sys.FixedRandom()
	v, err := ghbUpdate(h, "cache", []string{"--json"})
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 {
		t.Fatal("assert failed: v != 2")
	}
	v2, err := h.Stdio.StdoutText()
	if err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Parse(v2)
	if err != nil {
		t.Fatal(err)
	}
	v3, ok := data.Get("ok")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3, jsonx.Bool(false)) {
		t.Fatal("assert failed: !rt.Equal(v3, jsonx.Bool(false))")
	}
	if boardDisplay(data, "canonical", "") != ghuCanonicalValue {
		t.Fatal("assert failed: boardDisplay(data, \"canonical\", \"\") != ghuCanonicalValue")
	}
	if !strings.HasPrefix(boardDisplay(data, "error", ""), "bot update: specify --target") {
		t.Fatal("assert failed: !strings.HasPrefix(boardDisplay(data, \"error\", \"\"), \"bot update: specify --target\")")
	}
}

func Test_GithubUpdateTests_LocalUpdateRejectsAmbiguousCaseOnlyReplacementsOnCaselessHosts(t *testing.T) {
	previous := GhuTree{}
	previous.Files.Insert("File.md", rt.Tuple2[string, string]{A: "oid", B: "100644"})
	desired := GhuTree{}
	desired.Files.Insert("file.md", rt.Tuple2[string, string]{A: "oid", B: "100644"})
	plan := GhuPlan{Previous: rt.Clone(previous), Desired: desired, Base: "old", Sha: "new"}
	rejected := rt.TryUnit(ghuCollisions(previous, plan, false)).Err != nil
	if !(rejected == (sys.Target() == sys.Windows || sys.Target() == sys.MacOS)) {
		t.Fatal("assert failed: !(rejected == (sys.Target() == sys.Windows || sys.Target() == sys.MacOS))")
	}
}
