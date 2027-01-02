package dmb

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/codec"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPMultipart_HTTPMultipartAcceptsSDKBinaryBodiesAndMergesSplitRunFields(t *testing.T) {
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
	v, err := httpTraces(h, server, HttpRequest{Path: "/info", Raw: []byte(nil), Method: "GET"})
	if err != nil {
		t.Fatal(err)
	}
	found := v
	if found == nil {
		found = new(HttpResponse{Status: 200, ContentType: "application/json"})
	}
	info := *found
	if !strings.Contains(info.Body, "\"use_multipart_endpoint\":true") {
		t.Fatal("assert failed: !strings.Contains(info.Body, \"\\\"use_multipart_endpoint\\\":true\")")
	}
	if !strings.Contains(info.Body, "\"batch_ingest_zstd_enabled\":true") {
		t.Fatal("assert failed: !strings.Contains(info.Body, \"\\\"batch_ingest_zstd_enabled\\\":true\")")
	}
	for _, encoding := range []string{"identity", "gzip", "x-gzip", "deflate", "zstd", "raw"} {
		payload := "--aB\r\nContent-Disposition: form-data; name=\"post." + encoding + ".inputs\"\r\n\r\n{\"message\":\"hi\"}\r\n--aB\r\nContent-Disposition: form-data; name=\"post." + encoding + "\"\r\n\r\n{\"name\":\"trace\",\"inputs\":{\"ignored\":true}}\r\n--aB\ncontent-disposition: form-data; name=patch." + encoding + ".outputs\n\n{\"answer\":\"ok\"}\n--aB--\r\n"
		bytesValue := []byte(payload)
		req := HttpRequest{Method: "POST", Path: "/runs/multipart", Raw: []byte(nil)}
		req.Headers.Insert("content-type", "multipart/form-data; Boundary = \"aB\"")
		var v2 string
		if encoding == "raw" {
			v2 = "zstd"
		} else {
			v2 = encoding
		}
		req.Headers.Insert("content-encoding", v2)
		if encoding == "raw" {
			// A skippable frame, then an SDK-style raw block and an RLE block.
			if _, err := rt.AppendHex(&req.Raw, "502a4d180000000028b52ffda0"); err != nil {
				t.Fatal(err)
			}
			req.Raw = binary.LittleEndian.AppendUint32(req.Raw, uint32(len(bytesValue))+3)
			req.Raw = rt.PutUint24(req.Raw, uint32(len(bytesValue))*8)
			req.Raw = append(req.Raw, bytesValue...)
			req.Raw = rt.PutUint24(req.Raw, 27)
			req.Raw = append(req.Raw, " "...)
		} else if encoding == "identity" {
			req.Raw = append(req.Raw, bytesValue...)
		} else {
			var encoded []byte
			switch encoding {
			case "deflate":
				encoded = codec.Zlib(bytesValue)
			case "zstd":
				encoded = codec.Zstd(bytesValue)
			default:
				encoded = codec.Gzip(bytesValue)
			}
			req.Raw = encoded
		}
		v3, err := httpTraces(h, server, req)
		if err != nil {
			t.Fatal(err)
		}
		found2 := v3
		if found2 == nil {
			found2 = new(HttpResponse{Status: 200, ContentType: "application/json"})
		}
		res := *found2
		if !(res.Status == 202 && res.Body == "{\"accepted\":1}") {
			t.Fatal("assert failed: !(res.Status == 202 && res.Body == \"{\\\"accepted\\\":1}\")")
		}
		row, err := tracePrevious(db, encoding)
		if err != nil {
			t.Fatal(err)
		}
		if streamString(row, []string{"name"}) != "trace" {
			t.Fatal("assert failed: streamString(row, []string{\"name\"}) != \"trace\"")
		}
		v4, ok := row.Get("inputs")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		if streamString(v4, []string{"message"}) != "hi" {
			t.Fatal("assert failed: streamString(v4, []string{\"message\"}) != \"hi\"")
		}
		v5, ok2 := row.Get("outputs")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		if streamString(v5, []string{"answer"}) != "ok" {
			t.Fatal("assert failed: streamString(v5, []string{\"answer\"}) != \"ok\"")
		}
	}
}

func Test_HTTPMultipart_HTTPMultipartChecksBoundariesCodecsAndCountBeforePersistence(t *testing.T) {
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
	req := HttpRequest{Method: "POST", Raw: []byte(nil), Path: "/"}
	req.Raw = append(req.Raw, `{"post":[{"id":"fallback"}]}`...)
	if traceMultipart(h, db, req).Body != "{\"accepted\":1}" {
		t.Fatal("assert failed: traceMultipart(h, db, req).Body != \"{\\\"accepted\\\":1}\"")
	}
	req.Headers.Insert("content-type", "multipart/form-data; boundary=b")
	if traceMultipart(h, db, req).Status != 400 {
		t.Fatal("assert failed: traceMultipart(h, db, req).Status != 400")
	}
	for _, encoding := range []string{"gzip", "deflate", "zstd", "unknown"} {
		req.Headers.Insert("content-encoding", encoding)
		if traceMultipart(h, db, req).Status != 400 {
			t.Fatal("assert failed: traceMultipart(h, db, req).Status != 400")
		}
	}
	req.Headers.Insert("content-encoding", "identity")
	req.Raw = []byte(nil)
	n := 0
	for n < 501 {
		req.Raw = append(req.Raw, `--b
Content-Disposition: form-data; name=post.x

{}
`...)
		n++
	}
	if !strings.Contains(traceMultipart(h, db, req).Body, "closing boundary not found") {
		t.Fatal("assert failed: !strings.Contains(traceMultipart(h, db, req).Body, \"closing boundary not found\")")
	}
	req.Raw = append(req.Raw, "--b--"...)
	if traceMultipart(h, db, req).Status != 413 {
		t.Fatal("assert failed: traceMultipart(h, db, req).Status != 413")
	}
	v, err := scalar(db, "SELECT count(*) FROM runs")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
}
