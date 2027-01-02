package dmb

import (
	"encoding/hex"
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Webhook_WebhookChecksExactSignedBytesIncludingUpperCaseHexTags(t *testing.T) {
	body := "The quick brown fox jumps over the lazy dog"
	tag := "f7bc83f430538424b13298e6aa6fb143ef4d59a14946175997479dbc2d1a3cd8"
	if !webhookSignature("key", "sha256="+tag, []byte(body)) {
		t.Fatal("assert failed: !webhookSignature(\"key\", \"sha256=\" + tag, []byte(body))")
	}
	if !webhookSignature("key", "sha256="+rt.AsciiUpper(tag), []byte(body)) {
		t.Fatal("assert failed: !webhookSignature(\"key\", \"sha256=\" + rt.AsciiUpper(tag), []byte(body))")
	}
	if webhookSignature("", "sha256="+tag, []byte(body)) {
		t.Fatal("assert failed: webhookSignature(\"\", \"sha256=\" + tag, []byte(body))")
	}
	if webhookSignature("key", "sha256="+tag, []byte(body+".")) {
		t.Fatal("assert failed: webhookSignature(\"key\", \"sha256=\" + tag, []byte(body + \".\"))")
	}
	for _, bad := range []string{"", "sha1=" + tag, "sha256=deadbeef", "sha256=" + tag + "00"} {
		if webhookSignature("key", bad, []byte(body)) {
			t.Fatal("assert failed: webhookSignature(\"key\", bad, []byte(body))")
		}
	}
}

func Test_Webhook_WebhookQueueRefusalDoesNotReserveADeliveryAndBothReplayIndexesExpire(t *testing.T) {
	history := WebhookHistory{}
	req := HttpRequest{Method: "POST", Path: "/webhook", Raw: []byte(nil)}
	body := "{\"number\":7}"
	req.Raw = append(req.Raw, body...)
	v, _ := webhookHandle(req, "sample", &history, 0, false)
	if v.Status != 401 {
		t.Fatal("assert failed: v.Status != 401")
	}
	mac := hex.EncodeToString(rt.HMAC([]byte("sample"), []byte(body)))
	req.Headers.Insert("x-hub-signature-256", "sha256="+mac)
	req.Headers.Insert("x-github-event", "push")
	v2, _ := webhookHandle(req, "sample", &history, 0, false)
	if v2.Status != 400 {
		t.Fatal("assert failed: v2.Status != 400")
	}
	req.Headers.Insert("x-github-delivery", " a ")
	v3, _ := webhookHandle(req, "sample", &history, 0, true)
	if v3.Status != 503 {
		t.Fatal("assert failed: v3.Status != 503")
	}
	reply, line := webhookHandle(req, "sample", &history, 0, false)
	if reply.Status != 202 {
		t.Fatal("assert failed: reply.Status != 202")
	}
	if rt.Trim(line) != `{"event":"push","delivery":"a","bytes":12,"payload":{"number":7}}` {
		t.Fatal("assert failed: rt.Trim(line) != `{\"event\":\"push\",\"delivery\":\"a\",\"bytes\":12,\"payload\":{\"number\":7}}`")
	}
	if webhookRecord(&history, "a", []byte("other"), 1) {
		t.Fatal("assert failed: webhookRecord(&history, \"a\", []byte(\"other\"), 1)")
	}
	req.Headers.Insert("x-github-delivery", "b")
	v4, _ := webhookHandle(req, "sample", &history, 1, false)
	if v4.Status != 409 {
		t.Fatal("assert failed: v4.Status != 409")
	}
	v5, _ := webhookHandle(req, "sample", &history, webhookTtl, false)
	if v5.Status != 202 {
		t.Fatal("assert failed: v5.Status != 202")
	}
}

func Test_Webhook_WebhookPreservesRawBytesAndCapsFixedAndChunkedRequestsBeforeBufferingBodies(t *testing.T) {
	frame := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	buf := []byte(nil)
	buf = append(buf, "POST /webhook HTTP/1.1\r\nContent-Length: 1\r\n\r\n"...)
	buf = append(buf, 255)
	if httpParse(&frame, buf, webhookBodyLimit, true) != 200 {
		t.Fatal("assert failed: httpParse(&frame, buf, webhookBodyLimit, true) != 200")
	}
	if !(len(frame.Req.Raw) == 1 && frame.Req.Raw[0] == 255) {
		t.Fatal("assert failed: !(len(frame.Req.Raw) == 1 && frame.Req.Raw[0] == 255)")
	}
	fixed := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if httpParse(&fixed, []byte("POST /webhook HTTP/1.1\r\nContent-Length: 1048577\r\n\r\n"), webhookBodyLimit, true) != 413 {
		t.Fatal("assert failed: httpParse(&fixed, []byte(\"POST /webhook HTTP/1.1\\r\\nContent-Length: 1048577\\r\\n\\r\\n\"), webhookBodyLimit, true) != 413")
	}
	chunked := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if httpParse(&chunked, []byte("POST /webhook HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n100001\r\n"), webhookBodyLimit, true) != 413 {
		t.Fatal("assert failed: httpParse(&chunked, []byte(\"POST /webhook HTTP/1.1\\r\\nTransfer-Encoding: chunked\\r\\n\\r\\n100001\\r\\n\"), webhookBodyLimit, true) != 413")
	}
}

func Test_Webhook_WebhookHealthAndMethodResponsesDoNotEnqueueEvents(t *testing.T) {
	history := WebhookHistory{}
	for _, path := range []string{"/health", "/healthz"} {
		reply, line := webhookHandle(HttpRequest{Path: path, Raw: []byte(nil), Method: "GET"}, "sample", &history, 0, false)
		if !(reply.Status == 200 && line == "") {
			t.Fatal("assert failed: !(reply.Status == 200 && line == \"\")")
		}
		v, err := jsonx.Parse(reply.Body)
		if err != nil {
			t.Fatal(err)
		}
		if !mcpBool(v, "ok") {
			t.Fatal("assert failed: !mcpBool(v, \"ok\")")
		}
	}
	v, _ := webhookHandle(HttpRequest{Path: "/webhook", Raw: []byte(nil), Method: "GET"}, "sample", &history, 0, false)
	if v.Status != 405 {
		t.Fatal("assert failed: v.Status != 405")
	}
	v2, _ := webhookHandle(HttpRequest{Path: "/missing", Raw: []byte(nil), Method: "GET"}, "sample", &history, 0, false)
	if v2.Status != 404 {
		t.Fatal("assert failed: v2.Status != 404")
	}
	if len(history.Entries) != 0 {
		t.Fatal("assert failed: len(history.Entries) != 0")
	}
}

func Test_Webhook_WebhookHistoryCapsSignedReceiptsAndEvictsTheOldestAcceptedPair(t *testing.T) {
	history := WebhookHistory{}
	for i := range webhookCapacity {
		if !webhookRecord(&history, "id-"+strconv.Itoa(i), []byte("body-"+strconv.Itoa(i)), i) {
			t.Fatal("assert failed: !webhookRecord(&history, \"id-\" + strconv.Itoa(i), []byte(\"body-\" + strconv.Itoa(i)), i)")
		}
	}
	if webhookRecord(&history, "id-0", []byte("fresh"), webhookCapacity) {
		t.Fatal("assert failed: webhookRecord(&history, \"id-0\", []byte(\"fresh\"), webhookCapacity)")
	}
	if !webhookRecord(&history, "new", []byte("fresh"), webhookCapacity) {
		t.Fatal("assert failed: !webhookRecord(&history, \"new\", []byte(\"fresh\"), webhookCapacity)")
	}
	if !(!history.Ids.Has("id-0") && history.Ids.Has("id-1")) {
		t.Fatal("assert failed: !(!history.Ids.Has(\"id-0\") && history.Ids.Has(\"id-1\"))")
	}
	if !webhookRecord(&history, "id-0", []byte("body-0"), webhookCapacity+1) {
		t.Fatal("assert failed: !webhookRecord(&history, \"id-0\", []byte(\"body-0\"), webhookCapacity + 1)")
	}
	if !(len(history.Entries) == webhookCapacity && history.Hashes.Len() == webhookCapacity) {
		t.Fatal("assert failed: !(len(history.Entries) == webhookCapacity && history.Hashes.Len() == webhookCapacity)")
	}
}
