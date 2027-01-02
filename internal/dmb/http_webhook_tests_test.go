package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func httpWebhookFixture(body string) HttpRequest {
	request := HttpRequest{Method: "POST", Path: "/webhooks/channel", Raw: []byte(nil)}
	request.Raw = append(request.Raw, body...)
	digest := hex.EncodeToString(rt.HMAC([]byte("sample"), []byte(body)))
	request.Headers.Insert("x-hub-signature-256", "sha256="+digest)
	return request
}

func Test_HTTPWebhookTests_StudioWebhookReplayIndexesAreSourceScopedBoundedAndIndependentlyExpire(t *testing.T) {
	history := HttpWebhookReplay{}
	if !httpWebhookRecord(&history, "a", "delivery", []byte("one"), 0) {
		t.Fatal("assert failed: !httpWebhookRecord(&history, \"a\", \"delivery\", []byte(\"one\"), 0)")
	}
	if httpWebhookRecord(&history, "a", "delivery", []byte("two"), 1) {
		t.Fatal("assert failed: httpWebhookRecord(&history, \"a\", \"delivery\", []byte(\"two\"), 1)")
	}
	if httpWebhookRecord(&history, "a", "", []byte("one"), 2) {
		t.Fatal("assert failed: httpWebhookRecord(&history, \"a\", \"\", []byte(\"one\"), 2)")
	}
	if !httpWebhookRecord(&history, "b", "delivery", []byte("one"), 3) {
		t.Fatal("assert failed: !httpWebhookRecord(&history, \"b\", \"delivery\", []byte(\"one\"), 3)")
	}
	if !httpWebhookRecord(&history, "a", "delivery", []byte("one"), webhookTtl) {
		t.Fatal("assert failed: !httpWebhookRecord(&history, \"a\", \"delivery\", []byte(\"one\"), webhookTtl)")
	}
	if httpWebhookRecord(&history, "b", "", []byte("one"), webhookTtl) {
		t.Fatal("assert failed: httpWebhookRecord(&history, \"b\", \"\", []byte(\"one\"), webhookTtl)")
	}
	for i := range httpWebhookCap {
		if !httpWebhookRecord(&history, "c", "", []byte("body-"+strconv.Itoa(i)), webhookTtl+i) {
			t.Fatal("assert failed: !httpWebhookRecord(&history, \"c\", \"\", []byte(\"body-\" + strconv.Itoa(i)), webhookTtl + i)")
		}
	}
	if !(history.Keys.Len() == httpWebhookCap && len(history.Queue) == httpWebhookCap) {
		t.Fatal("assert failed: !(history.Keys.Len() == httpWebhookCap && len(history.Queue) == httpWebhookCap)")
	}
	if !httpWebhookRecord(&history, "a", "delivery", []byte("one"), webhookTtl+httpWebhookCap) {
		t.Fatal("assert failed: !httpWebhookRecord(&history, \"a\", \"delivery\", []byte(\"one\"), webhookTtl + httpWebhookCap)")
	}
	if !httpWebhookRecord(&history, "c", "", []byte("body-1"), webhookTtl+httpWebhookCap) {
		t.Fatal("assert failed: !httpWebhookRecord(&history, \"c\", \"\", []byte(\"body-1\"), webhookTtl + httpWebhookCap)")
	}
	if httpWebhookRecord(&history, "c", "", []byte("body-3"), webhookTtl+httpWebhookCap) {
		t.Fatal("assert failed: httpWebhookRecord(&history, \"c\", \"\", []byte(\"body-3\"), webhookTtl + httpWebhookCap)")
	}
}

func Test_HTTPWebhookTests_StudioWebhookPromptPrecedencePreservesEmptyCommentsAndIgnoresUntrustedOptions(t *testing.T) {
	v, err := jsonx.Parse(`{"prompt":"first","comment":{"body":"second"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if httpWebhookPrompt(v) != "first" {
		t.Fatal("assert failed: httpWebhookPrompt(v) != \"first\"")
	}
	v2, err := jsonx.Parse(`{"prompt":"","comment":{"body":"reply"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if httpWebhookPrompt(v2) != "reply" {
		t.Fatal("assert failed: httpWebhookPrompt(v2) != \"reply\"")
	}
	v3, err := jsonx.Parse(`{"comment":{"body":""},"event":{"text":"other"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if httpWebhookPrompt(v3) != "" {
		t.Fatal("assert failed: httpWebhookPrompt(v3) != \"\"")
	}
	v4, err := jsonx.Parse(`{"event":{"text":"event"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if httpWebhookPrompt(v4) != "event" {
		t.Fatal("assert failed: httpWebhookPrompt(v4) != \"event\"")
	}
	if httpWebhookPrompt(jsonx.Value{}) != "" {
		t.Fatal("assert failed: httpWebhookPrompt(jsonx.Value{}) != \"\"")
	}
}

func Test_HTTPWebhookTests_StudioWebhooksRejectUnsignedBodiesEchoSignedChallengesAndStoreAcceptedTraces(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	h.Process = sys.SystemProcess()
	h.Net = sys.LiveNet()
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Stdio = sys.CaptureStdio()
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
			DBPath:           ":memory:",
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
	var workers []HttpWorker
	defer func() {
		rt.Each(workers, func(worker HttpWorker) { httpStop(h, worker) })
	}()
	challenge := httpWebhookFixture(`{"challenge":"hello"}`)
	invalid := HttpRequest{Path: "/webhooks/", Raw: []byte(nil), Method: "GET"}
	if httpWebhook(h, &workers, &server, invalid).Status != 404 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, invalid).Status != 404")
	}
	invalid.Path = "/webhooks/source"
	if httpWebhook(h, &workers, &server, invalid).Status != 405 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, invalid).Status != 405")
	}
	if httpWebhook(h, &workers, &server, challenge).Status != 503 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, challenge).Status != 503")
	}
	h.Env.Set("DMB_WEBHOOK_SECRET", " sample ")
	bad := rt.Clone(challenge)
	bad.Raw = append(bad.Raw, 32)
	if httpWebhook(h, &workers, &server, bad).Status != 401 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, bad).Status != 401")
	}
	if httpWebhook(h, &workers, &server, challenge).Body != `{"challenge":"hello"}` {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, challenge).Body != `{\"challenge\":\"hello\"}`")
	}
	if httpWebhook(h, &workers, &server, challenge).Status != 409 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, challenge).Status != 409")
	}
	v, err := traceList(db, rt.Map[string, string]{})
	if err != nil {
		t.Fatal(err)
	}
	if v != "[]" {
		t.Fatal("assert failed: v != \"[]\"")
	}
	req := httpWebhookFixture(`{"prompt":"log only"}`)
	req.Headers.Insert("x-webhook-id", "delivery")
	reply := httpWebhook(h, &workers, &server, req)
	if !(reply.Status == 202 && reply.Body == `{"accepted":true,"source":"channel","thread_id":""}`) {
		t.Fatal("assert failed: !(reply.Status == 202 && reply.Body == `{\"accepted\":true,\"source\":\"channel\",\"thread_id\":\"\"}`)")
	}
	dupe := httpWebhookFixture("{}")
	dupe.Headers.Insert("x-delivery-id", "delivery")
	if httpWebhook(h, &workers, &server, dupe).Status != 409 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, dupe).Status != 409")
	}
	saved, err := traceList(db, rt.Map[string, string]{})
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(saved, "webhook:channel") && strings.Contains(saved, "log only")) {
		t.Fatal("assert failed: !(strings.Contains(saved, \"webhook:channel\") && strings.Contains(saved, \"log only\"))")
	}
	mention := httpWebhookFixture(`{"event":{"text":"@Deepmodebot check"},"harness":"ignored"}`)
	response := httpWebhook(h, &workers, &server, mention)
	v2, err := jsonx.Parse(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	thread := streamString(v2, []string{"thread_id"})
	if !(!(thread == "") && len(workers) == 0) {
		t.Fatal("assert failed: !(!(thread == \"\") && len(workers) == 0)")
	}
	row, err := httpGetThread(db, thread, false)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(row.Body, "deepmode-worker") && strings.Contains(row.Body, "webhook") && !strings.Contains(row.Body, "ignored")) {
		t.Fatal("assert failed: !(strings.Contains(row.Body, \"deepmode-worker\") && strings.Contains(row.Body, \"webhook\") && !strings.Contains(row.Body, \"ignored\"))")
	}
	binaryValue := HttpRequest{Method: "POST", Path: "/webhooks/bytes", Raw: []byte(nil)}
	binaryValue.Raw = append(binaryValue.Raw, 255)
	tag := hex.EncodeToString(rt.HMAC([]byte("sample"), binaryValue.Raw))
	binaryValue.Headers.Insert("x-hub-signature-256", "sha256="+tag)
	if httpWebhook(h, &workers, &server, binaryValue).Status != 202 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, binaryValue).Status != 202")
	}
	binaryValue.Raw = append(binaryValue.Raw, strings.Repeat("a", 4194304)...)
	if httpWebhook(h, &workers, &server, binaryValue).Status != 413 {
		t.Fatal("assert failed: httpWebhook(h, &workers, &server, binaryValue).Status != 413")
	}
}
