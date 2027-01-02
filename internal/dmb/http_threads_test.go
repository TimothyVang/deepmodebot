package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPThreads_HTTPThreadsCreateSearchInspectForkAndDeleteWithSQLite(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Process = sys.SystemProcess()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	server := StudioMcp{
		DB: db,
		Cfg: StudioConfig{
			DefaultSandbox:   "none",
			BindAddr:         "127.0.0.1:8765",
			UseSubscription:  true,
			DefaultHarness:   "auto",
			AllowedHarnesses: []string{"agy", "claude", "codex", "omp", "direct"},
			HarnessPriority:  []string{"agy", "claude", "codex", "omp", "direct"},
			MaxIterations:    8,
			MaxRejections:    12,
			StallLimit:       3,
		},
		Logins:        PvLogins{},
		WebhookReplay: HttpWebhookReplay{},
	}
	v, err := httpThreads(h, server, HttpRequest{Method: "POST", Path: "/threads", Body: `{"model":"chosen","metadata":{"k":1}}`, Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	created := *found
	record, err := jsonx.Parse(created.Body)
	if err != nil {
		t.Fatal(err)
	}
	id := streamString(record, []string{"thread_id"})
	if !(!(id == "") && streamString(record, []string{"assistant_id"}) == "deepmode-worker") {
		t.Fatal("assert failed: !(!(id == \"\") && streamString(record, []string{\"assistant_id\"}) == \"deepmode-worker\")")
	}
	v2, err := httpThreads(h, server, HttpRequest{Path: "/threads/search", Method: "POST", Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found2 := v2
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	list := *found2
	if list.Body != "["+created.Body+"]" {
		t.Fatal("assert failed: list.Body != \"[\" + created.Body + \"]\"")
	}
	if err := executeBound(db, "INSERT INTO checkpoints(checkpoint_id,thread_id,values_json,created_at) VALUES ('early',?1,'[5]','ts')", []Param{ParamText{id}}); err != nil {
		t.Fatal(err)
	}
	v3, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id + "/state", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found3 := v3
	if found3 == nil {
		found3 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	state := *found3
	if !(strings.Contains(state.Body, `"checkpoint_id":"early"`) && strings.Contains(state.Body, `"metadata":{"k":1}`)) {
		t.Fatal("assert failed: !(strings.Contains(state.Body, `\"checkpoint_id\":\"early\"`) && strings.Contains(state.Body, `\"metadata\":{\"k\":1}`))")
	}
	v4, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id + "/history", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found4 := v4
	if found4 == nil {
		found4 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	history := *found4
	if !strings.Contains(history.Body, "\"values\":[5]") {
		t.Fatal("assert failed: !strings.Contains(history.Body, \"\\\"values\\\":[5]\")")
	}
	v5, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id + "/copy", Method: "POST", Body: `{"checkpoint_id":"early","harness":"omp"}`, Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found5 := v5
	if found5 == nil {
		found5 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	copyValue := *found5
	if !(strings.Contains(copyValue.Body, "\"values\":[5]") && strings.Contains(copyValue.Body, `"model":"chosen"`) && strings.Contains(copyValue.Body, `"harness":"omp"`)) {
		t.Fatal("assert failed: !(strings.Contains(copyValue.Body, \"\\\"values\\\":[5]\") && strings.Contains(copyValue.Body, `\"model\":\"chosen\"`) && strings.Contains(copyValue.Body, `\"harness\":\"omp\"`))")
	}
	v6, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id + "/runs", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found6 := v6
	if found6 == nil {
		found6 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	runs := *found6
	if runs.Body != "[]" {
		t.Fatal("assert failed: runs.Body != \"[]\"")
	}
	v7, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id + "/runs", Method: "POST", Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	if v7 != nil {
		t.Fatal("assert failed: v7 != nil")
	}
	v8, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id, Method: "DELETE", Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found7 := v8
	if found7 == nil {
		found7 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	removed := *found7
	if removed.Body != `{"deleted":"`+id+"\"}" {
		t.Fatal("assert failed: removed.Body != `{\"deleted\":\"` + id + \"\\\"}\"")
	}
	v9, err := httpThreads(h, server, HttpRequest{Path: "/threads/" + id, Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found8 := v9
	if found8 == nil {
		found8 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	gone := *found8
	if gone.Status != 404 {
		t.Fatal("assert failed: gone.Status != 404")
	}
	v10, err := httpThreads(h, server, HttpRequest{Path: "/threads", Method: "POST", Body: `{"repo_root":"../outside"}`, Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found9 := v10
	if found9 == nil {
		found9 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	denied := *found9
	if denied.Status != 403 {
		t.Fatal("assert failed: denied.Status != 403")
	}
}

func Test_HTTPThreads_HTTPThreadsRestrictRunListsToTheLatest100RootRunsOnThisThread(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "WITH RECURSIVE ids(i) AS (VALUES(100) UNION ALL SELECT i+1 FROM ids WHERE i<200) INSERT INTO runs(id,trace_id,name,start_time,thread_id) SELECT i,'trace','root',i,'one' FROM ids"); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO runs(id,trace_id,name,start_time,thread_id,parent_run_id) VALUES ('nested','trace','step','901','one','200'),('unrelated','trace','root','902','two','')"); err != nil {
		t.Fatal(err)
	}
	response, err := httpThreadList(db, runColumns, "one")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := jsonx.Decode[[]jsonx.Value](response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rows) == 100 && streamString(rows[0], []string{"id"}) == "200" && streamString(rows[99], []string{"id"}) == "101") {
		t.Fatal("assert failed: !(len(rows) == 100 && streamString(rows[0], []string{\"id\"}) == \"200\" && streamString(rows[99], []string{\"id\"}) == \"101\")")
	}
}

func Test_HTTPThreads_HTTPThreadsRejectInvalidCreateBodiesAndUnknownCopiesWithoutWritingRows(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Process = sys.SystemProcess()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := migrateStudioDB(db); err != nil {
		t.Fatal(err)
	}
	server := StudioMcp{
		DB: db,
		Cfg: StudioConfig{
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
	for _, body := range []string{"{bad", "{\"model\":1}", "null"} {
		v, err := httpThreads(h, server, HttpRequest{Path: "/threads", Method: "POST", Body: body, Raw: []byte(nil)})
		if err != nil {
			t.Fatal(err)
		}
		found := v
		if found == nil {
			found = new(HttpResponse{Status: 200, ContentType: "application/json"})
		}
		bad := *found
		if bad.Status != 400 {
			t.Fatal("assert failed: bad.Status != 400")
		}
	}
	v, err := httpThreads(h, server, HttpRequest{Path: "/threads/no/copy", Method: "POST", Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	copyValue := *found
	if !(copyValue.Status == 400 && strings.Contains(copyValue.Body, "source thread")) {
		t.Fatal("assert failed: !(copyValue.Status == 400 && strings.Contains(copyValue.Body, \"source thread\"))")
	}
	v2, err := httpThreads(h, server, HttpRequest{Path: "/threads/no", Method: "POST", Raw: []byte(nil)})
	if err != nil {
		t.Fatal(err)
	}
	found2 := v2
	if found2 == nil {
		found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	method := *found2
	if !(method.Status == 405 && method.Body == `{"error":"GET or DELETE required"}`) {
		t.Fatal("assert failed: !(method.Status == 405 && method.Body == `{\"error\":\"GET or DELETE required\"}`)")
	}
	v3, err := scalar(db, "SELECT count(*) FROM threads")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0 {
		t.Fatal("assert failed: v3 != 0")
	}
}
