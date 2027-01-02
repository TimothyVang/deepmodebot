package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_TournamentReceipt_TournamentCitationsAcceptPublicHTTPSAndRejectLocalAndReservedURLsOffline(t *testing.T) {
	if err := tourHttps("https://example.com/receipt"); err != nil {
		t.Fatal(err)
	}
	if err := tourHttps("https://8.8.8.8/doc"); err != nil {
		t.Fatal(err)
	}
	if err := tourHttps("https://[2606:4700:4700::1111]/doc"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://example.com", "https://private.localhost.", "https://a.internal/path", "https://example.com/a b", "https://127.0.0.1/admin", "https://192.168.1.1/", "https://[::ffff:127.0.0.1]/", "https://[::ffff:10.0.0.1]/", "https://[::1]/", "https://[::127.0.0.1]/", "https://[2001:db8::1]/", "https://[64:ff9b::127.0.0.1]/", "https://0.0.0.1/", "https://100.64.1.1/", "https://[fc00::1]/", "https://[fe80::1]/", "https://127.1/"} {
		if rt.TryUnit(tourHttps(bad)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(tourHttps(bad)).Err == nil")
		}
	}
}

func Test_TournamentReceipt_TournamentCitationsCheckRepositoryLineRangesAndCommandObservations(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo/src"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/src/lib.rs", "one\ntwo\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/empty", ""); err != nil {
		t.Fatal(err)
	}
	file, err := tourReceipt(h, " src/lib.rs:1-2 ", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if !(boardDisplay(file, "kind", "") == "repo" && boardDisplay(file, "raw", "") == "src/lib.rs:1-2") {
		t.Fatal("assert failed: !(boardDisplay(file, \"kind\", \"\") == \"repo\" && boardDisplay(file, \"raw\", \"\") == \"src/lib.rs:1-2\")")
	}
	v, err := tourReceipt(h, "empty:1", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v, "kind", "") != "repo" {
		t.Fatal("assert failed: boardDisplay(v, \"kind\", \"\") != \"repo\"")
	}
	v2, err := tourReceipt(h, "cmd:check -> output -> more", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v2, "kind", "") != "probe" {
		t.Fatal("assert failed: boardDisplay(v2, \"kind\", \"\") != \"probe\"")
	}
	v3, err := tourReceipt(h, "https://example.com/", "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(v3, "kind", "") != "url" {
		t.Fatal("assert failed: boardDisplay(v3, \"kind\", \"\") != \"url\"")
	}
	for _, bad := range []string{"", "cmd:check", "cmd: -> result", "cmd:check -> ", "src/lib.rs:3", "src/lib.rs:2-1", "src/lib.rs:0", "../escape:1", "src:1", "C:/abs:2", "missing:1"} {
		if rt.Try(tourReceipt(h, bad, "/repo")).Err == nil {
			t.Fatal("assert failed: rt.Try(tourReceipt(h, bad, \"/repo\")).Err == nil")
		}
	}
}
