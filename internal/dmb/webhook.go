package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const webhookBodyLimit int = 1048576

const webhookTtl int = 600000000000

const webhookCapacity int = 10000

const webhookQueue int = 16

type WebhookReceipt struct {
	Delivery string
	Hash     string
	Time     int
}

type WebhookHistory struct {
	Ids     rt.Set[string]
	Hashes  rt.Set[string]
	Entries []WebhookReceipt
	First   int
}

func webhookSignature(secret, header string, body []byte) bool {
	if secret == "" || len(header) != 71 || !strings.HasPrefix(header, "sha256=") {
		return false
	}
	tag, err := rt.HexDecode(header[7:])
	if err != nil {
		return false
	}
	return rt.HMACVerify([]byte(secret), body, tag)
}

// A single receiver owns both indexes. Evict each ID and signed body together
// in arrival order, and never reserve either for a rejected callback.
func webhookRecord(history *WebhookHistory, id string, body []byte, now int) bool {
	if id == "" {
		return false
	}
	hash := hex.EncodeToString(rt.SHA256(body))
	capacity := webhookCapacity
	for !(history.Ids.Len() == 0) {
		receipt := history.Entries[history.First]
		if now < receipt.Time || now-receipt.Time < webhookTtl {
			break
		}
		history.Ids.Remove(receipt.Delivery)
		history.Hashes.Remove(receipt.Hash)
		history.First = (history.First + 1) % capacity
	}
	if history.Ids.Has(id) || history.Hashes.Has(hash) {
		return false
	}
	next := (history.First + history.Ids.Len()) % capacity
	if history.Ids.Len() == capacity {
		oldest := history.Entries[next]
		history.Ids.Remove(oldest.Delivery)
		history.Hashes.Remove(oldest.Hash)
		history.First = (history.First + 1) % capacity
	}
	history.Ids.Insert(id)
	history.Hashes.Insert(hash)
	entry := WebhookReceipt{Delivery: id, Hash: hash, Time: now}
	if next == len(history.Entries) {
		history.Entries = append(history.Entries, entry)
	} else {
		history.Entries[next] = entry
	}
	return true
}

func webhookEvent(req HttpRequest, id string) string {
	event, _ := req.Headers.Get("x-github-event")
	line := "{\"event\":" + jsonx.Encode(event) + ",\"delivery\":" + jsonx.Encode(id) + ",\"bytes\":" + strconv.Itoa(len(req.Raw))
	if result := rt.Try(rt.Text(req.Raw)); result.Err == nil {
		if result2 := rt.Try(jsonx.Parse(result.Value)); result2.Err == nil {
			line += (",\"payload\":" + orderedJSON(result2.Value))
		}
	}
	line += "}\n"
	return line
}

func webhookText(status uint16, body string) HttpResponse {
	return HttpResponse{Status: status, Body: body, ContentType: "text/plain; charset=utf-8"}
}

func webhookHandle(req HttpRequest, secret string, history *WebhookHistory, now int, busy bool) (HttpResponse, string) {
	if req.Path == "/health" || req.Path == "/healthz" {
		if req.Method != "GET" && req.Method != "HEAD" {
			return httpJSON(405, ""), ""
		}
		return httpJSON(200, `{"engine":"rust-tokio","ok":true}`), ""
	}
	if req.Path != "/webhook" {
		return httpJSON(404, ""), ""
	}
	if req.Method != "POST" {
		return httpJSON(405, ""), ""
	}
	if len(req.Raw) > webhookBodyLimit {
		return webhookText(413, "payload too large"), ""
	}
	v, _ := req.Headers.Get("x-hub-signature-256")
	if !webhookSignature(secret, v, req.Raw) {
		return webhookText(401, "invalid signature"), ""
	}
	v2, _ := req.Headers.Get("x-github-delivery")
	id := rt.Trim(v2)
	if id == "" {
		return httpError(400, "missing X-GitHub-Delivery header"), ""
	}
	if busy {
		return httpError(503, "webhook worker queue full"), ""
	}
	if !webhookRecord(history, id, req.Raw, now) {
		return httpError(409, "duplicate webhook delivery"), ""
	}
	return httpJSON(202, "{\"accepted\":true}"), webhookEvent(req, id)
}
