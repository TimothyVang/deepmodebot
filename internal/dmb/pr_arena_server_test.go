package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_PrArenaServer_PRViewerChecksTheExactBoundHostAndPortBeforeRefreshingThreads(t *testing.T) {
	for _, path := range []string{"/", "/index.html", "/api/threads"} {
		for _, host := range []string{"127.0.0.1:8080", "localhost:8080"} {
			found := httpHead("GET " + path + "?nonce=1 HTTP/1.1\r\nHost: " + host)
			if found == nil {
				found = new(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
			}
			req := *found
			if ptViewerStatus(req, 8080) != 200 {
				t.Fatal("assert failed: ptViewerStatus(req, 8080) != 200")
			}
		}
		for _, host2 := range []string{"localhost", "localhost:80", "localhost.example:8080", "127.0.0.2:8080", ""} {
			found := httpHead("GET " + path + " HTTP/1.1\r\nHost: " + host2)
			if found == nil {
				found = new(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"})
			}
			req := *found
			if ptViewerStatus(req, 8080) != 403 {
				t.Fatal("assert failed: ptViewerStatus(req, 8080) != 403")
			}
		}
	}
	if ptViewerStatus(HttpRequest{Method: "POST", Raw: []byte(nil), Path: "/"}, 8080) != 405 {
		t.Fatal("assert failed: ptViewerStatus(HttpRequest{Method: \"POST\", Raw: []byte(nil), Path: \"/\"}, 8080) != 405")
	}
	if ptViewerStatus(HttpRequest{Path: "/missing", Raw: []byte(nil), Method: "GET"}, 8080) != 404 {
		t.Fatal("assert failed: ptViewerStatus(HttpRequest{Path: \"/missing\", Raw: []byte(nil), Method: \"GET\"}, 8080) != 404")
	}
}

func Test_PrArenaServer_PRViewerPreventsCachingAndSuppressesHEADBodies(t *testing.T) {
	reply := httpJSON(200, "[]")
	full := ptViewerWire(HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, reply)
	head := ptViewerWire(HttpRequest{Method: "HEAD", Raw: []byte(nil), Path: "/"}, reply)
	text, err := rt.Text(head)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Cache-Control: no-store\r\n") {
		t.Fatal("assert failed: !strings.Contains(text, \"Cache-Control: no-store\\r\\n\")")
	}
	if !strings.HasSuffix(text, "Content-Length: 2\r\n\r\n") {
		t.Fatal("assert failed: !strings.HasSuffix(text, \"Content-Length: 2\\r\\n\\r\\n\")")
	}
	v, err := rt.Text(full)
	if err != nil {
		t.Fatal(err)
	}
	if v != text+"[]" {
		t.Fatal("assert failed: v != text + \"[]\"")
	}
}

func Test_PrArenaServer_PRViewerRefreshesTheStoredSnapshotOnlyForAnAuthorizedAPIRequest(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	viewer := PtViewer{Port: 7777, Urls: []string{}, Repo: "", Limit: 5, Data: jsonx.Value{}}
	req := HttpRequest{Path: "/api/threads", Raw: []byte(nil), Method: "GET"}
	if ptViewerReply(h, &viewer, req).Status != 403 {
		t.Fatal("assert failed: ptViewerReply(h, &viewer, req).Status != 403")
	}
	if !viewer.Data.IsNull() {
		t.Fatal("assert failed: !viewer.Data.IsNull()")
	}
	req.Headers.Insert("host", "localhost:7777")
	reply := ptViewerReply(h, &viewer, req)
	if !(reply.Status == 200 && reply.Body == orderedJSON(viewer.Data)) {
		t.Fatal("assert failed: !(reply.Status == 200 && reply.Body == orderedJSON(viewer.Data))")
	}
	if !mcpBool(viewer.Data, "live") {
		t.Fatal("assert failed: !mcpBool(viewer.Data, \"live\")")
	}
	if len(rulesRows(viewer.Data, "threads")) != 0 {
		t.Fatal("assert failed: len(rulesRows(viewer.Data, \"threads\")) != 0")
	}
}
