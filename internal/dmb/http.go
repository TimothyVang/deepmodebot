package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HttpRequest struct {
	Raw     []byte
	Method  string
	Path    string
	Body    string
	Headers rt.Map[string, string]
	Query   rt.Map[string, string]
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpRequest) SetDefaults() {
	v.Raw = []byte(nil)
	v.Method = "GET"
	v.Path = "/"
}

type HttpResponse struct {
	// Process-owned creation receipt. Never serialized as HTTP content.
	Sandbox     *LiveSandbox
	Status      uint16
	Body        string
	ContentType string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpResponse) SetDefaults() {
	v.Status = 200
	v.ContentType = "application/json"
}

func (e HttpResponse) Error() string { return rt.Failure("HttpResponse", e) }

func httpJSON(code uint16, body string) HttpResponse {
	return HttpResponse{Status: code, Body: body, ContentType: "application/json"}
}

func httpError(code uint16, message string) HttpResponse {
	return httpJSON(code, "{\"error\":"+jsonx.Encode(message)+"}")
}

func httpBody(req HttpRequest) jsonx.Value {
	v, err := jsonx.Parse(req.Body)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func httpValidHeader(name, value string) bool {
	if name == "" {
		return false
	}
	for _, b := range []byte(name) {
		if b <= 32 || b >= 127 {
			return false
		}
	}
	for _, b2 := range []byte(value) {
		if b2 < 32 && b2 != 9 || b2 == 127 {
			return false
		}
	}
	return true
}

func httpHead(text string) *HttpRequest {
	lines := rt.Split(text, "\r\n")
	start := rt.Split(lines[0], " ")
	if len(start) != 3 || !strings.HasPrefix(start[1], "/") || start[2] != "HTTP/1.1" && start[2] != "HTTP/1.0" {
		return nil
	}
	target := rt.SplitN(start[1], "?", 2)
	req := HttpRequest{Method: start[0], Path: percentUnquote(target[0]), Raw: []byte(nil)}
	if len(target) == 2 {
		for _, arg := range rt.Split(target[1], "&") {
			pair := rt.SplitN(arg, "=", 2)
			key := percentUnquote(rt.Replace(pair[0], "+", " "))
			v, _ := rt.At(pair, 1)
			value := percentUnquote(rt.Replace(v, "+", " "))
			req.Query.Insert(key, value)
		}
	}
	end := len(lines)
	for i := 1; i < end; i++ {
		row := rt.SplitN(lines[i], ":", 2)
		if len(row) != 2 || !httpValidHeader(row[0], row[1]) {
			return nil
		}
		k := rt.AsciiLower(row[0])
		if req.Headers.Lookup(k) != nil {
			switch k {
			case "host", "authorization", "x-api-key", "origin", "content-length", "transfer-encoding":
				return nil
			default:
			}
		}
		req.Headers.Insert(k, rt.Trim(row[1]))
	}
	if req.Headers.Lookup("transfer-encoding") != nil && req.Headers.Lookup("content-length") != nil {
		return nil
	}
	return new(req)
}

func httpWire(reply HttpResponse, origin string, head, localDashboard bool) []byte {
	var reason string
	switch reply.Status {
	case 200:
		reason = "OK"
	case 201:
		reason = "Created"
	case 202:
		reason = "Accepted"
	case 204:
		reason = "No Content"
	case 400:
		reason = "Bad Request"
	case 401:
		reason = "Unauthorized"
	case 403:
		reason = "Forbidden"
	case 404:
		reason = "Not Found"
	case 405:
		reason = "Method Not Allowed"
	case 408:
		reason = "Request Timeout"
	case 409:
		reason = "Conflict"
	case 413:
		reason = "Content Too Large"
	case 415:
		reason = "Unsupported Media Type"
	case 422:
		reason = "Unprocessable Entity"
	case 431:
		reason = "Request Header Fields Too Large"
	case 502:
		reason = "Bad Gateway"
	case 503:
		reason = "Service Unavailable"
	case 500:
		reason = "Internal Server Error"
	default:
		reason = "Response"
	}
	out := []byte(nil)
	out = append(out, ("HTTP/1.1 " + strconv.Itoa(int(reply.Status)) + " " + reason + "\r\nConnection: close\r\n")...)
	if !(reply.ContentType == "") {
		out = append(out, ("Content-Type: " + reply.ContentType + "\r\n")...)
	}
	if localDashboard {
		out = append(out, "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\nReferrer-Policy: no-referrer\r\n"...)
		out = append(out, "Content-Security-Policy: default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'\r\n"...)
	}
	if !(origin == "") {
		out = append(out, ("Access-Control-Allow-Origin: " + origin + "\r\nVary: Origin\r\nAccess-Control-Allow-Methods: GET, POST, PUT, PATCH, DELETE, OPTIONS\r\nAccess-Control-Allow-Headers: Content-Type, Authorization, X-API-Key, x-api-key, x-tenant-id\r\n")...)
	}
	if reply.ContentType == "text/event-stream" {
		out = append(out, "Cache-Control: no-cache\r\n"...)
	} else if reply.Status != 204 {
		out = append(out, ("Content-Length: " + strconv.Itoa(len(reply.Body)) + "\r\n")...)
	}
	out = append(out, "\r\n"...)
	if !head && reply.Status != 204 {
		out = append(out, reply.Body...)
	}
	return out
}
