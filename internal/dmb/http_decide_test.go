package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPDecide_HTTPDecideCreatesALedgerAndPreservesExistingFieldsWhenADecisionChanges(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	server := StudioMcp{
		Cfg: StudioConfig{
			RepoRoot:         "/repo",
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	req := HttpRequest{Method: "POST", Body: `{"rule_id":"a","decision":"approved","note":"keep"}`, Raw: []byte(nil), Path: "/"}
	first := httpDecide(h, server, req)
	if !(first.Status == 200 && first.Body == `{"decision":"approved","ok":true,"rule_id":"a"}`) {
		t.Fatal("assert failed: !(first.Status == 200 && first.Body == `{\"decision\":\"approved\",\"ok\":true,\"rule_id\":\"a\"}`)")
	}
	path := "/repo/.deepmodebot/rules/ledger.json"
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.HasSuffix(raw, "\n") && strings.Contains(raw, "\"schema_version\": 1") && strings.Contains(raw, "\"history\": []")) {
		t.Fatal("assert failed: !(strings.HasSuffix(raw, \"\\n\") && strings.Contains(raw, \"\\\"schema_version\\\": 1\") && strings.Contains(raw, \"\\\"history\\\": []\"))")
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	v, ok := doc.Get("entries")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	entry, ok2 := v.Get("a")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v2, ok3 := entry.Get("id")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsString(), new("a")) {
		t.Fatal("assert failed: !rt.Equal(v2.AsString(), new(\"a\"))")
	}
	v3, ok4 := entry.Get("decided_via")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsString(), new("deepmode-studio")) {
		t.Fatal("assert failed: !rt.Equal(v3.AsString(), new(\"deepmode-studio\"))")
	}
	if err := h.Fs.WriteText(path, `{"custom":true,"entries":{"a":{"note":"keep","x":7},"b":true},"history":[1]}`); err != nil {
		t.Fatal(err)
	}
	req.Body = `{"rule_id":"a","decision":"rejected"}`
	if httpDecide(h, server, req).Status != 200 {
		t.Fatal("assert failed: httpDecide(h, server, req).Status != 200")
	}
	v4, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := jsonx.Parse(v4)
	if err != nil {
		t.Fatal(err)
	}
	v5, ok5 := updated.Get("entries")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	row, ok6 := v5.Get("a")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	v6, ok7 := row.Get("status")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsString(), new("rejected")) {
		t.Fatal("assert failed: !rt.Equal(v6.AsString(), new(\"rejected\"))")
	}
	v7, ok8 := row.Get("note")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v7.AsString(), new("keep")) {
		t.Fatal("assert failed: !rt.Equal(v7.AsString(), new(\"keep\"))")
	}
	v8, ok9 := row.Get("x")
	if !ok9 {
		t.Fatal(rt.NotFound{})
	}
	if !(rt.Equal(v8.AsInt64(), new(int64(7))) && row.Lookup("id") == nil) {
		t.Fatal("assert failed: !(rt.Equal(v8.AsInt64(), new(int64(7))) && row.Lookup(\"id\") == nil)")
	}
	v9, ok10 := updated.Get("entries")
	if !ok10 {
		t.Fatal(rt.NotFound{})
	}
	v10, ok11 := v9.Get("b")
	if !ok11 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v10.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v10.AsBool(), new(true))")
	}
	v11, ok12 := updated.Get("history")
	if !ok12 {
		t.Fatal(rt.NotFound{})
	}
	if v11.Encode() != "[1]" {
		t.Fatal("assert failed: v11.Encode() != \"[1]\"")
	}
	v12, ok13 := updated.Get("custom")
	if !ok13 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v12.AsBool(), new(true)) {
		t.Fatal("assert failed: !rt.Equal(v12.AsBool(), new(true))")
	}
}

func Test_HTTPDecide_HTTPDecideRejectsInvalidRequestsOversizedLedgersAndSymlinkEscapes(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/rules"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	server := StudioMcp{
		Cfg: StudioConfig{
			RepoRoot:         "/repo",
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			DefaultSandbox:   "worktree",
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	if httpDecide(h, server, HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}).Status != 405 {
		t.Fatal("assert failed: httpDecide(h, server, HttpRequest{Raw: []byte(nil), Method: \"GET\", Path: \"/\"}).Status != 405")
	}
	for _, body := range []string{"{", "{}", `{"rule_id":"a..b","decision":"approved"}`, `{"rule_id":"a\nb","decision":"approved"}`, `{"rule_id":"a","decision":"yes"}`} {
		if httpDecide(h, server, HttpRequest{Method: "POST", Body: body, Raw: []byte(nil), Path: "/"}).Status != 400 {
			t.Fatal("assert failed: httpDecide(h, server, HttpRequest{Method: \"POST\", Body: body, Raw: []byte(nil), Path: \"/\"}).Status != 400")
		}
	}
	path := "/repo/.deepmodebot/rules/ledger.json"
	req := HttpRequest{Method: "POST", Body: `{"rule_id":"a","decision":"approved"}`, Raw: []byte(nil), Path: "/"}
	if err := h.Fs.Write(path, rt.Filled[byte](1048577, 65)); err != nil {
		t.Fatal(err)
	}
	if httpDecide(h, server, req).Status != 413 {
		t.Fatal("assert failed: httpDecide(h, server, req).Status != 413")
	}
	v, err := h.Fs.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if v.Len != 1048577 {
		t.Fatal("assert failed: v.Len != 1048577")
	}
	if err := h.Fs.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside/data", "untouched"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside/data", path); err != nil {
		t.Fatal(err)
	}
	if httpDecide(h, server, req).Status != 403 {
		t.Fatal("assert failed: httpDecide(h, server, req).Status != 403")
	}
	v2, err := h.Fs.ReadText("/outside/data")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "untouched" {
		t.Fatal("assert failed: v2 != \"untouched\"")
	}
}
