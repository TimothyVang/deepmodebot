package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GithubAPI_GitHubResponseTrailerPreservesSourceDataAndHonorsRetryLimits(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	v, err := ghbReply(h, `{
"state":"ok"}
200
12

`)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "state", "") != "ok" {
		t.Fatal("assert failed: boardDisplay(v, \"state\", \"\") != \"ok\"")
	}
	result := rt.Try(ghbReply(h, `rate limit
429
0
42
60`))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	if result.Err != nil {
		if failure, ok := result.Err.(UsageError); ok && !strings.Contains(failure.Message, "GitHub Retry-After") {
			t.Fatal("assert failed: !strings.Contains(failure.Message, \"GitHub Retry-After\")")
		}
	}
	if rt.Try(ghbReply(h, `redirect
302


`)).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbReply(h, `redirect\n302\n\n\n`)).Err == nil")
	}
}
