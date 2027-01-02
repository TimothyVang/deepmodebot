package dmb

import (
	"testing"
)

func Test_HTTPFrame_HTTPHandlesSplitChunkHeadersAndUTF8Bodies(t *testing.T) {
	f := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	buf := []byte(nil)
	buf = append(buf, "POST /mcp HTTP/1.1\r\nTransfer-Encoding: chunked\r\n\r\n1\r\na\r\n2\r"...)
	if httpParse(&f, buf, httpBodyLimit, false) != 0 {
		t.Fatal("assert failed: httpParse(&f, buf, httpBodyLimit, false) != 0")
	}
	buf = append(buf, "\né\r\n0\r\n\r\n"...)
	if httpParse(&f, buf, httpBodyLimit, false) != 200 {
		t.Fatal("assert failed: httpParse(&f, buf, httpBodyLimit, false) != 200")
	}
	if f.Req.Body != "aé" {
		t.Fatal("assert failed: f.Req.Body != \"aé\"")
	}
	oversized := HttpFrame{Req: HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}, Decoded: []byte(nil)}
	if httpParse(&oversized, []byte("POST / HTTP/1.1\r\nContent-Length: 33554433\r\n\r\n"), httpBodyLimit, false) != 413 {
		t.Fatal("assert failed: httpParse(&oversized, []byte(\"POST / HTTP/1.1\\r\\nContent-Length: 33554433\\r\\n\\r\\n\"), httpBodyLimit, false) != 413")
	}
}
