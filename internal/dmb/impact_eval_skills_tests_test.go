package dmb

import (
	"encoding/hex"
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactEvalSkillsTests_ImpactEvalSkillPreviewRejectsAbbreviatedFlagsCorruptInventoriesAndUnknownSkills(t *testing.T) {
	result := rt.Try(impactOptions([]string{"preview", "--ref", "HEAD", "--ski", "deepmodebot"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "unrecognized argument: --ski") {
		t.Fatal("assert failed: !(ok && failure.Message == \"unrecognized argument: --ski\")")
	}
	invalid := OutcomeSkills{Commit: "bad", Prefix: "", Command: "", Archive: []byte{}}
	if rt.Try(impactDependencies(invalid)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactDependencies(invalid)).Err == nil")
	}
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	v, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	source, err := outcomeSnapshot(h, v, "HEAD", true)
	if err != nil {
		t.Fatal(err)
	}
	result2 := rt.Try(impactCompression(source, "missing"))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "unknown skill: missing") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"unknown skill: missing\")")
	}
}

func Test_ImpactEvalSkillsTests_ImpactEvalSkillSnapshotsPreservePinnedGitTarBytesAndStableCompressionEvidence(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	root, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	source, err := outcomeSnapshot(h, root, "HEAD", true)
	if err != nil {
		t.Fatal(err)
	}
	v, err := workflowGit(h, root, []string{"show", source.Commit + ":brand/brand.json"})
	if err != nil {
		t.Fatal(err)
	}
	v2, err := outcomeGitText(v)
	if err != nil {
		t.Fatal(err)
	}
	brand, err := jsonx.Parse(v2)
	if err != nil {
		t.Fatal(err)
	}
	path := source.Commit + ":plugins/" + boardDisplay(brand, "slug", "") + "/skills"
	archive, err := workflowGit(h, root, []string{"archive", "--mtime=2000-01-01T00:00:00Z", path})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(source.Archive, archive) {
		t.Fatal("assert failed: !rt.Equal(source.Archive, archive)")
	}
	receipt, err := impactCompression(source, "app-automation-relay")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(receipt, "source_archive_sha256", "") != hex.EncodeToString(rt.SHA256(archive)) {
		t.Fatal("assert failed: boardDisplay(receipt, \"source_archive_sha256\", \"\") != hex.EncodeToString(rt.SHA256(archive))")
	}
	v3, err := isumCount(receipt, "bytes_saved")
	if err != nil {
		t.Fatal(err)
	}
	if !(v3 > 0) {
		t.Fatal("assert failed: !(v3 > 0)")
	}
	v4, err := impactCompression(source, "app-automation-relay")
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(receipt, v4) {
		t.Fatal("assert failed: !evalJSONEqual(receipt, v4)")
	}
}

func Test_ImpactEvalSkillsTests_ImpactEvalRetirementRemovesTheSelectedSkillFromInstalledFilesAndTheExplicitSkillList(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Random = sys.LiveRandom()
	root, err := localRepoRoot(h, "")
	if err != nil {
		t.Fatal(err)
	}
	source, err := outcomeSnapshot(h, root, "HEAD", false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := installNonce(h)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := workflowInside(h, root, ".scratch/impact-install-"+v)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, dir)
	}()
	input, err := impactAgentInput(h, dir, source, jsonx.Value{}, "inspect", "tournament", "")
	if err != nil {
		t.Fatal(err)
	}
	if !(!slices.Contains(input.Skills, "tournament") && slices.Contains(input.Skills, "deepmodebot")) {
		t.Fatal("assert failed: !(!slices.Contains(input.Skills, \"tournament\") && slices.Contains(input.Skills, \"deepmodebot\"))")
	}
	v2, err := h.Fs.Exists(nativeJoin(dir, ".omp/skills/tournament"))
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	if !fileExists(h, nativeJoin(dir, ".omp/skills/deepmodebot/SKILL.md")) {
		t.Fatal("assert failed: !fileExists(h, nativeJoin(dir, \".omp/skills/deepmodebot/SKILL.md\"))")
	}
}
