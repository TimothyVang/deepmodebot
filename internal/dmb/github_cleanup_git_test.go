package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubCleanupGit_GitHubBotCleanupParsesNULWorktreeRecordsWithoutLosingSpacesOrLocks(t *testing.T) {
	records, err := ghbMembers("worktree /clone\x00HEAD abc\x00\x00worktree /a b\x00locked reason\x00\x00")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(records) == 2 && records[0].Unlocked && !records[1].Unlocked && records[1].Path == "/a b") {
		t.Fatal("assert failed: !(len(records) == 2 && records[0].Unlocked && !records[1].Unlocked && records[1].Path == \"/a b\")")
	}
	if rt.Try(ghbMembers("")).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbMembers(\"\")).Err == nil")
	}
	if rt.Try(ghbMembers("unknown field\x00")).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbMembers(\"unknown field\\x00\")).Err == nil")
	}
}

func Test_GithubCleanupGit_GitHubBotCleanupRejectsMalformedOriginEvidenceAndDeduplicatesCommits(t *testing.T) {
	oid := "0123456789abcdef0123456789abcdef01234567"
	v, err := ghbAdvertised(oid + "\trefs/heads/main\n" + oid + "\trefs/tags/v1\n")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, []string{oid}) {
		t.Fatal("assert failed: !rt.Equal(v, []string{oid})")
	}
	if rt.Try(ghbAdvertised("not-an-oid\trefs/heads/main")).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbAdvertised(\"not-an-oid\\trefs/heads/main\")).Err == nil")
	}
}
