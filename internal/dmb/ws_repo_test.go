package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WsRepo_WorkspaceMapLinkedCheckoutSharesTheMainKeyAndReadsItsOwnHEAD(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/main/.git/worktrees/feature"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/main/.git/refs/remotes/origin"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/feature"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/main/.git/config", `[remote "other"]
url = ignore
[remote "origin"]
 URL = git@github.com:Team/Repo.git
`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/main/.git/HEAD", "ref: refs/heads/main\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/main/.git/worktrees/feature/HEAD", "ref: refs/heads/topic/feature\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/main/.git/refs/remotes/origin/HEAD", "ref: refs/remotes/origin/main\n"); err != nil {
		t.Fatal(err)
	}
	mainValue := wsRepoInfo(h, "/main", "/main/.git", "/main/.git")
	linked := wsRepoInfo(h, "/feature", "/main/.git", "/main/.git/worktrees/feature")
	if !(mainValue.RepoKey == linked.RepoKey && mainValue.WorktreeKey != linked.WorktreeKey) {
		t.Fatal("assert failed: !(mainValue.RepoKey == linked.RepoKey && mainValue.WorktreeKey != linked.WorktreeKey)")
	}
	if !(linked.CurrentBranch == "topic/feature" && linked.DefaultBranch == "main") {
		t.Fatal("assert failed: !(linked.CurrentBranch == \"topic/feature\" && linked.DefaultBranch == \"main\")")
	}
	if !(linked.RemoteSlug == "Team/Repo" && linked.Name == "Team/Repo") {
		t.Fatal("assert failed: !(linked.RemoteSlug == \"Team/Repo\" && linked.Name == \"Team/Repo\")")
	}
	if wsDBPath(h, nil, false, new(linked)) != nativeJoin(mainValue.MainCheckout, ".scratch/workspace-map.db") {
		t.Fatal("assert failed: wsDBPath(h, nil, false, new(linked)) != nativeJoin(mainValue.MainCheckout, \".scratch/workspace-map.db\")")
	}
	if err := h.Fs.WriteText("/main/.git/HEAD", "abc123\n"); err != nil {
		t.Fatal(err)
	}
	if rt.Or(wsBranch(h, "/main/.git/HEAD", "ref: refs/heads/"), "missing") != "" {
		t.Fatal("assert failed: rt.Or(wsBranch(h, \"/main/.git/HEAD\", \"ref: refs/heads/\"), \"missing\") != \"\"")
	}
	if err := h.Fs.WriteText("/main/.git/config", `[includeIf "gitdir:/main/"]
path = /other
`); err != nil {
		t.Fatal(err)
	}
	if wsOrigin(h, "/main/.git") != nil {
		t.Fatal("assert failed: wsOrigin(h, \"/main/.git\") != nil")
	}
}

func Test_WsRepo_WorkspaceMapDatabasePrecedenceIsExplicitThenGlobalThenEnvironment(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("HOME", "/user")
	h.Env.Set("DEEPMODEBOT_MAP_DB", " env.db ")
	if wsDBPath(h, new("dir/../manual.db"), true, nil) != wsAbsolute(h, "manual.db") {
		t.Fatal("assert failed: wsDBPath(h, new(\"dir/../manual.db\"), true, nil) != wsAbsolute(h, \"manual.db\")")
	}
	if wsDBPath(h, new(" "), true, nil) != nativeJoin("/user", ".cache/deepmodebot/workspace-map.db") {
		t.Fatal("assert failed: wsDBPath(h, new(\" \"), true, nil) != nativeJoin(\"/user\", \".cache/deepmodebot/workspace-map.db\")")
	}
	if wsDBPath(h, nil, false, nil) != wsAbsolute(h, "env.db") {
		t.Fatal("assert failed: wsDBPath(h, nil, false, nil) != wsAbsolute(h, \"env.db\")")
	}
	h.Env.Set("DEEPMODEBOT_MAP_DB", " ")
	if wsDBPath(h, nil, false, nil) != wsGlobalDBPath(h) {
		t.Fatal("assert failed: wsDBPath(h, nil, false, nil) != wsGlobalDBPath(h)")
	}
	if !(wsKey("") == "/" && wsKey("/") == "/") {
		t.Fatal("assert failed: !(wsKey(\"\") == \"/\" && wsKey(\"/\") == \"/\")")
	}
	if wsRemoteSlug("https://git.example.net/a-b/lib.2.git/") != "a-b/lib.2" {
		t.Fatal("assert failed: wsRemoteSlug(\"https://git.example.net/a-b/lib.2.git/\") != \"a-b/lib.2\"")
	}
	if wsRemoteSlug("local") != "" {
		t.Fatal("assert failed: wsRemoteSlug(\"local\") != \"\"")
	}
}
