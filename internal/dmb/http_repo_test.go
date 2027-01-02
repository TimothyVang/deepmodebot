package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPRepo_HTTPRepoMemoryFiltersContentKeysAndTagsIndependentlyOfAuditLimits(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE memories(id INTEGER,key TEXT,kind TEXT,content TEXT,priority INTEGER,tags TEXT,source TEXT,updated_at TEXT); CREATE TABLE memory_audit(key TEXT,categories TEXT,created_at TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "WITH RECURSIVE seq(i) AS (VALUES(100) UNION ALL SELECT i+1 FROM seq WHERE i<200) INSERT INTO memories SELECT i,'key'||i,'note','text'||i,7,'tag'||i,NULL,i FROM seq; INSERT INTO memory_audit SELECT key,'category',updated_at FROM memories"); err != nil {
		t.Fatal(err)
	}
	v, err := httpMemoryRows(db, "")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := jsonx.Decode[[]RepoMemoryRow](v)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rows) == 80 && rows[0].ID == 200 && rows[79].ID == 121 && rows[0].Source == "") {
		t.Fatal("assert failed: !(len(rows) == 80 && rows[0].ID == 200 && rows[79].ID == 121 && rows[0].Source == \"\")")
	}
	v2, err := httpMemoryAudits(db)
	if err != nil {
		t.Fatal(err)
	}
	audits, err := jsonx.Decode[[]RepoAuditRow](v2)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(audits) == 40 && audits[39].Key == "key161") {
		t.Fatal("assert failed: !(len(audits) == 40 && audits[39].Key == \"key161\")")
	}
	for _, term := range []string{"tag115", "key115", "text115"} {
		v3, err := httpMemoryRows(db, term)
		if err != nil {
			t.Fatal(err)
		}
		matched, err := jsonx.Decode[[]RepoMemoryRow](v3)
		if err != nil {
			t.Fatal(err)
		}
		if !(len(matched) == 1 && matched[0].ID == 115) {
			t.Fatal("assert failed: !(len(matched) == 1 && matched[0].ID == 115)")
		}
	}
	v3, err := httpMemoryRows(db, "' OR 1=1 --")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "[]" {
		t.Fatal("assert failed: v3 != \"[]\"")
	}
}

func Test_HTTPRepo_HTTPRepoServesAliasesRejectsEscapingLinksAndSkipsOversizedSIMFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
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
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/sim"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot/rules"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/outside"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/outside/data", "hidden"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/outside/data", "/repo/.deepmodebot/sim/escape"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim/item", "{\"a\":2}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/sim/note", "not JSON"); err != nil {
		t.Fatal(err)
	}
	huge := rt.Filled[byte](1048577, 65)
	if err := h.Fs.Write("/repo/.deepmodebot/sim/huge", huge); err != nil {
		t.Fatal(err)
	}
	v, err := httpRepo(h, server, HttpRequest{Path: "/api/studio/sim", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	sim := *found
	if !(strings.Contains(sim.Body, `"content":{"a":2}`) && strings.Contains(sim.Body, `"content":"not JSON"`)) {
		t.Fatal("assert failed: !(strings.Contains(sim.Body, `\"content\":{\"a\":2}`) && strings.Contains(sim.Body, `\"content\":\"not JSON\"`))")
	}
	if !(!strings.Contains(sim.Body, "escape") && !strings.Contains(sim.Body, "huge")) {
		t.Fatal("assert failed: !(!strings.Contains(sim.Body, \"escape\") && !strings.Contains(sim.Body, \"huge\"))")
	}
	for _, path := range []string{"/api/memory", "/api/studio/memory", "/api/rules", "/api/studio/rules"} {
		v2, err := httpRepo(h, server, HttpRequest{Path: path, Raw: []byte(nil), Method: "GET"})
		if err != nil {
			t.Fatal(err)
		}
		found2 := v2
		if found2 == nil {
			found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
		}
		absent := *found2
		if !strings.Contains(absent.Body, "\"exists\":false") {
			t.Fatal("assert failed: !strings.Contains(absent.Body, \"\\\"exists\\\":false\")")
		}
	}
	if err := h.Fs.WriteText("/repo/.deepmodebot/rules/ledger.json", "malformed"); err != nil {
		t.Fatal(err)
	}
	v2, err := httpRepo(h, server, HttpRequest{Path: "/api/rules", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found2 := v2
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	bad := *found2
	if !strings.Contains(bad.Body, `"exists":true,"ledger":null`) {
		t.Fatal("assert failed: !strings.Contains(bad.Body, `\"exists\":true,\"ledger\":null`)")
	}
	if err := h.Fs.Symlink("/outside", "/repo/.scratch"); err != nil {
		t.Fatal(err)
	}
	v3, err := httpRepo(h, server, HttpRequest{Path: "/api/memory", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found3 := v3
	if found3 == nil {
		found3 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	blocked := *found3
	if blocked.Status != 403 {
		t.Fatal("assert failed: blocked.Status != 403")
	}
}
