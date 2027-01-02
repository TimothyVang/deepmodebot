package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookScope_HookWrappersAndIdentifiersKeepLocalTargetsSeparateFromNetworkURLs(t *testing.T) {
	if !hookIsSessionURL("ARTIFACT://item") {
		t.Fatal("assert failed: !hookIsSessionURL(\"ARTIFACT://item\")")
	}
	if hookIsSessionURL("https://example.test") {
		t.Fatal("assert failed: hookIsSessionURL(\"https://example.test\")")
	}
	if !hookIsAnyURL("https://example.test") {
		t.Fatal("assert failed: !hookIsAnyURL(\"https://example.test\")")
	}
	if hookIsAnyURL("repo/index.html") {
		t.Fatal("assert failed: hookIsAnyURL(\"repo/index.html\")")
	}
	if hookStripOmpTargetWrappers(" [src/a.md#abcd#12] ") != "src/a.md" {
		t.Fatal("assert failed: hookStripOmpTargetWrappers(\" [src/a.md#abcd#12] \") != \"src/a.md\"")
	}
	if hookSanitizeID("../a-b_C.4") != "a-b_C4" {
		t.Fatal("assert failed: hookSanitizeID(\"../a-b_C.4\") != \"a-b_C4\"")
	}
	if !(slices.Contains(hookOverheadAgents, "reviewer") && !slices.Contains(hookOverheadAgents, "builder")) {
		t.Fatal("assert failed: !(slices.Contains(hookOverheadAgents, \"reviewer\") && !slices.Contains(hookOverheadAgents, \"builder\"))")
	}
}

func Test_HookScope_HookWorkerContextHonorsExplicitDepthAGYAndUserOptIn(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("AGY_PARENT_CONVERSATION_ID", "parent")
	if !(!hookIsNestedEnv(h, false) && hookIsNestedEnv(h, true)) {
		t.Fatal("assert failed: !(!hookIsNestedEnv(h, false) && hookIsNestedEnv(h, true))")
	}
	h.Env.Set("DEEPMODEBOT_SUBAGENT_DEPTH", "1")
	if !hookIsNestedEnv(h, false) {
		t.Fatal("assert failed: !hookIsNestedEnv(h, false)")
	}
	if hookAllowNestedSubagents(h, "normal prompt") {
		t.Fatal("assert failed: hookAllowNestedSubagents(h, \"normal prompt\")")
	}
	if !hookAllowNestedSubagents(h, "ALLOW_NESTED_SUBAGENTS") {
		t.Fatal("assert failed: !hookAllowNestedSubagents(h, \"ALLOW_NESTED_SUBAGENTS\")")
	}
	if err := h.Fs.MakeDirAll("/plugin/skills/deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/plugin/skills/deepmodebot/worker.md", "brief"); err != nil {
		t.Fatal(err)
	}
	h.Env.Set("PLUGIN_ROOT", "/missing")
	h.Env.Set("DMB_PLUGIN_ROOT", " /plugin ")
	if hookWorkerBriefPath(h) != "/plugin/skills/deepmodebot/worker.md" {
		t.Fatal("assert failed: hookWorkerBriefPath(h) != \"/plugin/skills/deepmodebot/worker.md\"")
	}
	h.Env.Set("DEEPMODEBOT_WORKER_BRIEF", " src\\brief.md ")
	if hookWorkerBriefPath(h) != "src/brief.md" {
		t.Fatal("assert failed: hookWorkerBriefPath(h) != \"src/brief.md\"")
	}
}

func Test_HookScope_HookVerificationLockOnlyExemptsLiteralInspectionSteps(t *testing.T) {
	for _, command := range []string{"pwd", "git status -sb && git diff --stat", "rg -n check src | head -n 3", "sleep 60; sed -n 1,6p file"} {
		if !hookInspectionOnly(command) {
			t.Fatal("assert failed: !hookInspectionOnly(command)")
		}
	}
	for _, command2 := range []string{"", "sleep 0", "sleep 61", "git status || pwd", "git diff --output result", "pwd;", "cat note > file", "sed -n 1d file"} {
		if hookInspectionOnly(command2) {
			t.Fatal("assert failed: hookInspectionOnly(command2)")
		}
	}
}

func Test_HookScope_AProofInTheMainCheckoutLocksItsOwnFoldersButNotItsLinkedWorktrees(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	for _, dir := range []string{"/repo/src", "/repo/.scratch/spec-rubric", "/repo/.git/worktrees/a", "/repo/.worktrees/a/src", "/repo/.worktrees/plain/src"} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText("/repo/.git/worktrees/a/commondir", "../.."); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.git/worktrees/a/HEAD", "ref: refs/heads/a"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.worktrees/a/.git", "gitdir: /repo/.git/worktrees/a\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/other.lock", ""); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/other.lock", "/repo/.scratch/spec-rubric/verification.lock"); err != nil {
		t.Fatal(err)
	}
	if hookVerificationWriteDenyReason(h, "/repo/src/a.ts") == nil {
		t.Fatal("assert failed: hookVerificationWriteDenyReason(h, \"/repo/src/a.ts\") == nil")
	}
	if hookVerificationWriteDenyReason(h, "/repo/.worktrees/plain/src/a.ts") == nil {
		t.Fatal("assert failed: hookVerificationWriteDenyReason(h, \"/repo/.worktrees/plain/src/a.ts\") == nil")
	}
	if hookVerificationWriteDenyReason(h, "/repo/.worktrees/a/src/a.ts") != nil {
		t.Fatal("assert failed: hookVerificationWriteDenyReason(h, \"/repo/.worktrees/a/src/a.ts\") != nil")
	}
	if hookSessionShellDenyReason(h, "/repo/.worktrees/a/src", []string{}, new("npm test")) != nil {
		t.Fatal("assert failed: hookSessionShellDenyReason(h, \"/repo/.worktrees/a/src\", []string{}, new(\"npm test\")) != nil")
	}
	if hookSessionShellDenyReason(h, "/repo/.worktrees/a/src", []string{"/repo"}, new("npm test")) == nil {
		t.Fatal("assert failed: hookSessionShellDenyReason(h, \"/repo/.worktrees/a/src\", []string{\"/repo\"}, new(\"npm test\")) == nil")
	}
	if err := h.Fs.MakeDirAll("/repo/.worktrees/a/.scratch/spec-rubric"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/other.lock", "/repo/.worktrees/a/.scratch/spec-rubric/verification.lock"); err != nil {
		t.Fatal(err)
	}
	if hookVerificationWriteDenyReason(h, "/repo/.worktrees/a/src/a.ts") == nil {
		t.Fatal("assert failed: hookVerificationWriteDenyReason(h, \"/repo/.worktrees/a/src/a.ts\") == nil")
	}
}

func Test_HookScope_HookContainmentPreservesRelativeCaseAndChecksEachRepresentationOfGuardedPaths(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/shared"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot.json", `{"extraWriteRoots":[" ../shared ",null,""]}`); err != nil {
		t.Fatal(err)
	}
	roots := hookResolveProjectRoots(h, "/repo/src")
	extra := hookExtraWriteRootsFor(h, roots)
	if !(len(extra) == 1 && hookPathInsideAny(h, "/shared/a.md", extra)) {
		t.Fatal("assert failed: !(len(extra) == 1 && hookPathInsideAny(h, \"/shared/a.md\", extra))")
	}
	if hookPathInsideAny(h, "/shared/a.md", roots) {
		t.Fatal("assert failed: hookPathInsideAny(h, \"/shared/a.md\", roots)")
	}
	if !rt.Equal(hookRelativeToRoot(h, "/repo", "/repo/src/Main.md"), new("src/Main.md")) {
		t.Fatal("assert failed: !rt.Equal(hookRelativeToRoot(h, \"/repo\", \"/repo/src/Main.md\"), new(\"src/Main.md\"))")
	}
	if hookRelativeToRoot(h, "/repo", "/repo2/file") != nil {
		t.Fatal("assert failed: hookRelativeToRoot(h, \"/repo\", \"/repo2/file\") != nil")
	}
	if !hookIsWorkerSlicesPath(".SCRATCH.\\slices:stream\\info") {
		t.Fatal("assert failed: !hookIsWorkerSlicesPath(\".SCRATCH.\\\\slices:stream\\\\info\")")
	}
	if !rt.Equal(hookAntiTamperWriteDenyReason(h, "a", "/repo/a", "/repo/.scratch/spec-rubric/state"), new(hookSpecAntiTamperReason)) {
		t.Fatal("assert failed: !rt.Equal(hookAntiTamperWriteDenyReason(h, \"a\", \"/repo/a\", \"/repo/.scratch/spec-rubric/state\"), new(hookSpecAntiTamperReason))")
	}
	if !rt.Equal(hookAntiTamperWriteDenyReason(h, "a", "/repo/.scratch/code-quality/state", "/repo/a"), new(hookCodeQualityAntiTamperReason)) {
		t.Fatal("assert failed: !rt.Equal(hookAntiTamperWriteDenyReason(h, \"a\", \"/repo/.scratch/code-quality/state\", \"/repo/a\"), new(hookCodeQualityAntiTamperReason))")
	}
}
