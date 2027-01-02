package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrThreadArgs_ShowThreadAllowsOneURLWithSharedOptions(t *testing.T) {
	url := "https://github.com/a/b/issues/2"
	opt, err := ptArgs([]string{"--json", url, "--since", "bad", "--full"}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(opt.Format == "json" && opt.Full && opt.Since == 0) {
		t.Fatal("assert failed: !(opt.Format == \"json\" && opt.Full && opt.Since == 0)")
	}
	if rt.Try(ptArgs([]string{url, url}, false, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(ptArgs([]string{url, url}, false, true)).Err == nil")
	}
	if rt.Try(ptArgs([]string{url, "--since"}, false, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(ptArgs([]string{url, \"--since\"}, false, true)).Err == nil")
	}
}

func Test_PrThreadArgs_ThreadCLIUsesTheFinalPullSelectorAndFallsBackOnMalformedNumbers(t *testing.T) {
	opt, err := ptArgs([]string{"--repo", "a/b", "--pr", "5", "--pr", "bad", "--width", "bad", "--port", "65536", "--limit", "0"}, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(opt.Urls) == 0 && opt.Repo == "a/b" && opt.Format == "frames") {
		t.Fatal("assert failed: !(len(opt.Urls) == 0 && opt.Repo == \"a/b\" && opt.Format == \"frames\")")
	}
	if !(opt.Port == 8765 && opt.Width == 80 && opt.Limit == 1) {
		t.Fatal("assert failed: !(opt.Port == 8765 && opt.Width == 80 && opt.Limit == 1)")
	}
	if rt.Try(ptArgs([]string{"--repo", "a/b", "--last", "0"}, false, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(ptArgs([]string{\"--repo\", \"a/b\", \"--last\", \"0\"}, false, false)).Err == nil")
	}
}

func Test_PrThreadArgs_ThreadCLICombinesExplicitPullAndRepoWhileClampingListLimits(t *testing.T) {
	opt, err := ptArgs([]string{"--repo", "a/b", "--pr", "#12", "--limit", "500", "--format", "JSON"}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(opt.Format == "json" && opt.Limit == 100 && opt.Repo == "") {
		t.Fatal("assert failed: !(opt.Format == \"json\" && opt.Limit == 100 && opt.Repo == \"\")")
	}
	if opt.Urls[0] != "https://github.com/a/b/pull/12" {
		t.Fatal("assert failed: opt.Urls[0] != \"https://github.com/a/b/pull/12\"")
	}
	if rt.Try(ptArgs([]string{"--repo", "a/b", "--color", "--ascii"}, true, false)).Err == nil {
		t.Fatal("assert failed: rt.Try(ptArgs([]string{\"--repo\", \"a/b\", \"--color\", \"--ascii\"}, true, false)).Err == nil")
	}
	if rt.Try(ptArgs([]string{"--frames"}, false, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(ptArgs([]string{\"--frames\"}, false, true)).Err == nil")
	}
}
