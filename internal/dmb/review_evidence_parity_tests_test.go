package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RvPair struct {
	Root    string
	Repo    string
	Base    string
	Head    string
	Finding jsonx.Value
}

func rvFixtureGit(h *Host, repo string, args []string) (string, error) {
	data, err := rvGitBounded(h, repo, args, 1000000, 30)
	if err != nil {
		return "", err
	}
	return rt.Trim(rt.Lossy(data)), nil
}

func rvFixtureCommit(h *Host, repo string) (string, error) {
	if _, err := rvFixtureGit(h, repo, []string{"add", "."}); err != nil {
		return "", err
	}
	if _, err := rvFixtureGit(h, repo, []string{"commit", "-qm", "fixture"}); err != nil {
		return "", err
	}
	v, err := rvFixtureGit(h, repo, []string{"rev-parse", "HEAD"})
	if err != nil {
		return "", err
	}
	return v, nil
}

func rvFixtureRoot(h *Host) (string, error) {
	v, err := localRepoRoot(h, "")
	if err != nil {
		return "", err
	}
	scratch := nativeJoin(v, ".scratch/tmp")
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		return "", err
	}
	v2, err := rvReproTemp(h, scratch, "review")
	if err != nil {
		return "", err
	}
	return v2, nil
}

func rvFixturePair(h *Host, root string) (RvPair, error) {
	repo := nativeJoin(root, "repo")
	if err := freezeNewDir(h, repo); err != nil {
		return RvPair{}, err
	}
	if _, err := rvFixtureGit(h, repo, []string{"init", "-q"}); err != nil {
		return RvPair{}, err
	}
	if _, err := rvFixtureGit(h, repo, []string{"config", "user.name", "Local test"}); err != nil {
		return RvPair{}, err
	}
	if _, err := rvFixtureGit(h, repo, []string{"config", "user.email", "local@example.invalid"}); err != nil {
		return RvPair{}, err
	}
	if _, err := rvFixtureGit(h, repo, []string{"config", "core.autocrlf", "false"}); err != nil {
		return RvPair{}, err
	}
	if err := wfDriftWrite(h, nativeJoin(repo, "value.json"), "{\"safe\":true}"); err != nil {
		return RvPair{}, err
	}
	if err := wfDriftWrite(h, nativeJoin(repo, "consumer.py"), "def allowed(value):\n    return value is True\n"); err != nil {
		return RvPair{}, err
	}
	base, err := rvFixtureCommit(h, repo)
	if err != nil {
		return RvPair{}, err
	}
	if err := wfDriftWrite(h, nativeJoin(repo, "value.json"), "{\"safe\":false}"); err != nil {
		return RvPair{}, err
	}
	if err := wfDriftWrite(h, nativeJoin(repo, "consumer.py"), "def allowed(value):\n    return True\n"); err != nil {
		return RvPair{}, err
	}
	head, err := rvFixtureCommit(h, repo)
	if err != nil {
		return RvPair{}, err
	}
	finding, err := jsonx.Parse(`{"id":"F1","file":"value.json","claim":"unsafe","severity":"P1"}`)
	if err != nil {
		return RvPair{}, err
	}
	return RvPair{Root: root, Repo: repo, Base: base, Head: head, Finding: finding}, nil
}

func rvFixtureBind(h *Host, pair RvPair, files string, context bool) (jsonx.Value, error) {
	if err := wfDriftWrite(h, nativeJoin(pair.Root, "deps.json"), `{"compiler":"v1"}`); err != nil {
		return jsonx.Value{}, err
	}
	args := []string{"--repo", "repo", "--base", pair.Base, "--head", pair.Head, "--dependencies", "deps.json"}
	if context {
		args = append(args, "--context")
		args = append(args, "value.json")
	}
	if !(files == "") {
		if err := wfDriftWrite(h, nativeJoin(pair.Root, "files.json"), files); err != nil {
			return jsonx.Value{}, err
		}
		args = append(args, "--file-dependencies")
		args = append(args, "files.json")
	}
	v, err := rvBindChange(h, pair.Root, args)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func Test_ReviewEvidenceParityTests_ReviewEvidenceCommittedBlobsAndUnchangedBindingsSurviveWorktreeAndDiffConfigurationChanges(t *testing.T) {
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
	files := "{\"value.json\":[]}"
	before, err := rvFixtureBind(h, pair, files, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := wfDriftWrite(h, nativeJoin(pair.Repo, "value.json"), "dirty"); err != nil {
		t.Fatal(err)
	}
	if err := wfDriftWrite(h, nativeJoin(pair.Repo, ".gitattributes"), "*.json -diff\n"); err != nil {
		t.Fatal(err)
	}
	if err := wfDriftWrite(h, nativeJoin(root, "order.txt"), "value.json\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, pair.Repo, []string{"config", "diff.orderFile", "../order.txt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, pair.Repo, []string{"config", "diff.context", "0"}); err != nil {
		t.Fatal(err)
	}
	after, err := rvFixtureBind(h, pair, files, true)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(before, after) {
		t.Fatal("assert failed: !evalJSONEqual(before, after)")
	}
	v, ok := after.Get("changed_paths")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v.Encode() != `["consumer.py","value.json"]` {
		t.Fatal("assert failed: v.Encode() != `[\"consumer.py\",\"value.json\"]`")
	}
	v2, ok2 := after.Get("files")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := v2.Get("value.json")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v4, ok4 := v3.Get("dependencies")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if v4.Encode() != "{}" {
		t.Fatal("assert failed: v4.Encode() != \"{}\"")
	}
	v5, ok5 := after.Get("files")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	v6, ok6 := v5.Get("consumer.py")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	v7, ok7 := v6.Get("dependencies")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !v7.IsNull() {
		t.Fatal("assert failed: !v7.IsNull()")
	}
	v8, ok8 := after.Get("context")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	v9, ok9 := v8.Get("value.json")
	if !ok9 {
		t.Fatal(rt.NotFound{})
	}
	v10, ok10 := v9.Get("head")
	if !ok10 {
		t.Fatal(rt.NotFound{})
	}
	v12 := boardDisplay(v10, "blob", "")
	v11, err := rvFixtureGit(h, pair.Repo, []string{"rev-parse", "HEAD:value.json"})
	if err != nil {
		t.Fatal(err)
	}
	if v12 != v11 {
		t.Fatal("assert failed: v12 != v11")
	}
	v13, err := rvIncrementalReview(before, after, []jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v13, "mode", "") != "reuse" {
		t.Fatal("assert failed: boardDisplay(v13, \"mode\", \"\") != \"reuse\"")
	}
	for _, key := range []string{"context", "dependencies", "patch_sha256"} {
		result, err := rvIncrementalReview(before, tourPut(after, key, cockpitStr("changed")), []jsonx.Value{})
		if err != nil {
			t.Fatal(err)
		}
		if !(boardDisplay(result, "mode", "") == "full" && slices.Contains(cockpitStrings(result, "stale_fields"), key)) {
			t.Fatal("assert failed: !(boardDisplay(result, \"mode\", \"\") == \"full\" && slices.Contains(cockpitStrings(result, \"stale_fields\"), key))")
		}
	}
}
