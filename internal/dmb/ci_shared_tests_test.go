package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_CiSharedTests_CISharedResultsOutliveACommitThatChangesNoFile(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	v, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	root, err := realPath(h, v)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	if _, err := rvFixtureGit(h, root, []string{"init", "-q"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, root, []string{"config", "user.name", "Local test"}); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureGit(h, root, []string{"config", "user.email", "local@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteAtomic(nativeJoin(root, "a.txt"), []byte("one\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureCommit(h, root); err != nil {
		t.Fatal(err)
	}
	found := ciSharedRepo(h, root)
	if found == nil {
		t.Fatal(UsageError{Message: "the fixture is not shareable"})
	}
	common, files := (*found).A, (*found).B
	if _, err := rvFixtureGit(h, root, []string{"commit", "-qm", "same files", "--allow-empty"}); err != nil {
		t.Fatal(err)
	}
	if !ciSharedCurrent(h, common, files, root) {
		t.Fatal("assert failed: !ciSharedCurrent(h, common, files, root)")
	}
	if err := h.Fs.WriteAtomic(nativeJoin(root, "a.txt"), []byte("two\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := rvFixtureCommit(h, root); err != nil {
		t.Fatal(err)
	}
	if ciSharedCurrent(h, common, files, root) {
		t.Fatal("assert failed: ciSharedCurrent(h, common, files, root)")
	}
}
