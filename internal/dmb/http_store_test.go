package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPStore_StudioStoreItemsShareBothRoutesAndReplaceOnlyTheSelectedNamespace(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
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
	get := HttpRequest{Path: "/store", Raw: []byte(nil), Method: "GET"}
	get.Query.Insert("namespace", "team/a")
	get.Query.Insert("key", "user's note")
	v, err := httpStore(h, server, get)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	missing := *v
	if missing.Status != 404 {
		t.Fatal("assert failed: missing.Status != 404")
	}
	put := HttpRequest{
		Path:   "/store/items",
		Method: "PUT",
		Body:   `{"namespace":["team","a"],"key":"user's note","value":{"text":"hi"}}`,
		Raw:    []byte(nil),
	}
	v2, err := httpStore(h, server, put)
	if err != nil {
		t.Fatal(err)
	}
	if v2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	saved := *v2
	if saved.Status != 200 {
		t.Fatal("assert failed: saved.Status != 200")
	}
	v3, err := httpStore(h, server, get)
	if err != nil {
		t.Fatal(err)
	}
	if v3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	item := *v3
	if item.Body != `{"key":"user's note","namespace":["team","a"],"value":{"text":"hi"}}` {
		t.Fatal("assert failed: item.Body != `{\"key\":\"user's note\",\"namespace\":[\"team\",\"a\"],\"value\":{\"text\":\"hi\"}}`")
	}
	put.Method = "POST"
	put.Body = `{"namespace":["team","a"],"key":"user's note","value":null}`
	v4, err := httpStoreItem(h, db, put)
	if err != nil {
		t.Fatal(err)
	}
	if v4.Status != 200 {
		t.Fatal("assert failed: v4.Status != 200")
	}
	v5, err := httpStoreItem(h, db, get)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(v5.Body, "\"value\":{}}") {
		t.Fatal("assert failed: !strings.HasSuffix(v5.Body, \"\\\"value\\\":{}}\")")
	}
	v6, err := scalar(db, "SELECT count(*) FROM store_items")
	if err != nil {
		t.Fatal(err)
	}
	if v6 != 1 {
		t.Fatal("assert failed: v6 != 1")
	}
	v7, err := httpStoreItem(h, db, HttpRequest{Method: "DELETE", Raw: []byte(nil), Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if v7.Status != 405 {
		t.Fatal("assert failed: v7.Status != 405")
	}
	v8, err := httpStoreItem(h, db, HttpRequest{Method: "POST", Body: `{"namespace":"bad"}`, Raw: []byte(nil), Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if v8.Status != 400 {
		t.Fatal("assert failed: v8.Status != 400")
	}
	v9, err := httpStoreItem(h, db, HttpRequest{Method: "POST", Body: "{}", Raw: []byte(nil), Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if v9.Status != 200 {
		t.Fatal("assert failed: v9.Status != 200")
	}
	v10, err := httpStoreItem(h, db, HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	if v10.Body != `{"key":"","namespace":[""],"value":{}}` {
		t.Fatal("assert failed: v10.Body != `{\"key\":\"\",\"namespace\":[\"\"],\"value\":{}}`")
	}
	v11, err := httpStore(h, server, HttpRequest{Path: "/other", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	if v11 != nil {
		t.Fatal("assert failed: v11 != nil")
	}
}

func Test_HTTPStore_StudioDatasetsReportConflictsAndExamplesHonorDatasetQueryPrecedence(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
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
	req := HttpRequest{Method: "POST", Body: "{}", Raw: []byte(nil), Path: "/"}
	v, err := httpDatasets(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != 400 {
		t.Fatal("assert failed: v.Status != 400")
	}
	req.Body = `{"name":"Demo","extra":1}`
	v2, err := httpDatasets(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	dataset, err := jsonx.Decode[HttpDataset](v2.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(dataset.ID) == 36 && dataset.DataType == "kv" && dataset.CreatedAt == dataset.UpdatedAt && len(dataset.CreatedAt) == 30) {
		t.Fatal("assert failed: !(len(dataset.ID) == 36 && dataset.DataType == \"kv\" && dataset.CreatedAt == dataset.UpdatedAt && len(dataset.CreatedAt) == 30)")
	}
	v3, err := httpDatasets(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if v3.Status != 409 {
		t.Fatal("assert failed: v3.Status != 409")
	}
	v4, err := httpDatasets(h, db, HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	v5, err := jsonx.Decode[[]HttpDataset](v4.Body)
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 1 {
		t.Fatal("assert failed: len(v5) != 1")
	}
	req.Body = `{"id":"one","dataset_id":"set","inputs":[1],"created_at":"b"}`
	created, err := httpExamples(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if !(created.Status == 200 && strings.Contains(created.Body, "\"outputs\":null")) {
		t.Fatal("assert failed: !(created.Status == 200 && strings.Contains(created.Body, \"\\\"outputs\\\":null\"))")
	}
	v6, err := httpExamples(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if v6.Status != 500 {
		t.Fatal("assert failed: v6.Status != 500")
	}
	req.Body = `{"id":"two","dataset_id":"set","created_at":"a"}`
	v7, err := httpExamples(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if v7.Status != 200 {
		t.Fatal("assert failed: v7.Status != 200")
	}
	get := HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}
	get.Query.Insert("dataset_id", "other")
	v8, err := httpExamples(h, db, get)
	if err != nil {
		t.Fatal(err)
	}
	if v8.Body != "[]" {
		t.Fatal("assert failed: v8.Body != \"[]\"")
	}
	get.Query.Insert("dataset", "set")
	v9, err := httpExamples(h, db, get)
	if err != nil {
		t.Fatal(err)
	}
	result, err := jsonx.Decode[[]HttpExample](v9.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(result) == 2 && result[0].ID == "two" && result[1].Outputs.Encode() == "{}") {
		t.Fatal("assert failed: !(len(result) == 2 && result[0].ID == \"two\" && result[1].Outputs.Encode() == \"{}\")")
	}
}

func Test_HTTPStore_StudioFeedbackDistinguishesNullFromZeroAndCronConflictsOnlyUpdateTimingState(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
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
	req := HttpRequest{Method: "POST", Body: `{"run_id":"r","key":"review","score":0,"value":false}`, Raw: []byte(nil), Path: "/"}
	first, err := httpFeedback(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if !(first.Status == 200 && strings.Contains(first.Body, `"source":"api"`)) {
		t.Fatal("assert failed: !(first.Status == 200 && strings.Contains(first.Body, `\"source\":\"api\"`))")
	}
	if !(strings.Contains(first.Body, "\"score\":0") && strings.Contains(first.Body, "\"value\":false")) {
		t.Fatal("assert failed: !(strings.Contains(first.Body, \"\\\"score\\\":0\") && strings.Contains(first.Body, \"\\\"value\\\":false\"))")
	}
	v, err := httpFeedbackList(db, "r")
	if err != nil {
		t.Fatal(err)
	}
	if v != "["+first.Body+"]" {
		t.Fatal("assert failed: v != \"[\" + first.Body + \"]\"")
	}
	req.Body = `{"run_id":"other","key":"notes","value":null}`
	second, err := httpFeedback(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if !(second.Status == 200 && !strings.Contains(second.Body, "\"value\"") && !strings.Contains(second.Body, "\"score\"")) {
		t.Fatal("assert failed: !(second.Status == 200 && !strings.Contains(second.Body, \"\\\"value\\\"\") && !strings.Contains(second.Body, \"\\\"score\\\"\"))")
	}
	v2, err := httpFeedbackList(db, "other")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "["+second.Body+"]" {
		t.Fatal("assert failed: v2 != \"[\" + second.Body + \"]\"")
	}
	v3, err := httpFeedbackList(db, "")
	if err != nil {
		t.Fatal(err)
	}
	v4, err := jsonx.Decode[[]HttpFeedback](v3)
	if err != nil {
		t.Fatal(err)
	}
	if len(v4) != 2 {
		t.Fatal("assert failed: len(v4) != 2")
	}
	req.Body = `{"cron_id":"c","name":"first","schedule":"0 * * * *","enabled":false}`
	v5, err := httpCrons(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v5.Body, "\"enabled\":true") {
		t.Fatal("assert failed: !strings.Contains(v5.Body, \"\\\"enabled\\\":true\")")
	}
	req.Body = `{"cron_id":"c","name":"changed","next_run_at":"soon"}`
	v6, err := httpCrons(h, db, req)
	if err != nil {
		t.Fatal(err)
	}
	if v6.Status != 200 {
		t.Fatal("assert failed: v6.Status != 200")
	}
	v7, err := httpCrons(h, db, HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	list, err := jsonx.Decode[[]HttpCron](v7.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(list) == 1 && list[0].Name == "first" && list[0].NextRunAt == "soon") {
		t.Fatal("assert failed: !(len(list) == 1 && list[0].Name == \"first\" && list[0].NextRunAt == \"soon\")")
	}
	if !(list[0].Enabled && list[0].Payload.Encode() == "{}") {
		t.Fatal("assert failed: !(list[0].Enabled && list[0].Payload.Encode() == \"{}\")")
	}
}
