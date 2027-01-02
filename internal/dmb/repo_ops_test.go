package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RepoOps_RepositoryAPIPagesPreserveDelimitersInQuotedStrings(t *testing.T) {
	rows, err := repoPages(`[{"a":"\"}["}][{"b":2}] {"c":3}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatal("assert failed: len(rows) != 3")
	}
	if boardDisplay(rows[0], "a", "") != "\"}[" {
		t.Fatal("assert failed: boardDisplay(rows[0], \"a\", \"\") != \"\\\"}[\"")
	}
	if rt.Try(repoPages("[{}][")).Err == nil {
		t.Fatal("assert failed: rt.Try(repoPages(\"[{}][\")).Err == nil")
	}
}

func Test_RepoOps_RepositoryDateAndOriginValidation(t *testing.T) {
	if repoShiftDate("2024-03-01", -1) != "2024-02-29" {
		t.Fatal("assert failed: repoShiftDate(\"2024-03-01\", -1) != \"2024-02-29\"")
	}
	if repoValidDate("2025-02-29") {
		t.Fatal("assert failed: repoValidDate(\"2025-02-29\")")
	}
	if !repoBaseAllowed("https://api.github.com", false) {
		t.Fatal("assert failed: !repoBaseAllowed(\"https://api.github.com\", false)")
	}
	if repoBaseAllowed("http://localhost:9000", false) {
		t.Fatal("assert failed: repoBaseAllowed(\"http://localhost:9000\", false)")
	}
	if !repoBaseAllowed("http://127.0.0.1:8765", true) {
		t.Fatal("assert failed: !repoBaseAllowed(\"http://127.0.0.1:8765\", true)")
	}
	if repoBaseAllowed("https://github.com.example", true) {
		t.Fatal("assert failed: repoBaseAllowed(\"https://github.com.example\", true)")
	}
}

func Test_RepoOps_RepositoryRequestsValidateTheOriginBeforeResolvingALocalHTTPClient(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Env.Set("PATH", "/empty")
	h.Env.Set("SystemRoot", "/windows")
	var curl string
	if sys.Target() == sys.Windows {
		curl = "/windows/System32/curl.exe"
	} else {
		curl = "/usr/bin/curl"
	}
	if err := h.Fs.MakeDirAll("/windows/System32"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/usr/bin"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(curl, "fixture"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(repoGetPrepare(h, "http://localhost:9876", "/pulls")).Err == nil {
		t.Fatal("assert failed: rt.Try(repoGetPrepare(h, \"http://localhost:9876\", \"/pulls\")).Err == nil")
	}
	h.Env.Set("DMB_ALLOW_LOCAL_API_BASE", "1")
	request, err := repoGetPrepare(h, "http://localhost:9876/", "/pulls")
	if err != nil {
		t.Fatal(err)
	}
	if !(!request.Gh && slices.Contains(request.Cmd.Args, "http://localhost:9876/pulls")) {
		t.Fatal("assert failed: !(!request.Gh && slices.Contains(request.Cmd.Args, \"http://localhost:9876/pulls\"))")
	}
	if rt.Try(repoGetPrepare(h, "http://localhost:9876", "/pulls\n/other")).Err == nil {
		t.Fatal("assert failed: rt.Try(repoGetPrepare(h, \"http://localhost:9876\", \"/pulls\\n/other\")).Err == nil")
	}
}
