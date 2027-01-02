package main

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type Response struct {
	Status uint16
	Body   string
	Mime   string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *Response) SetDefaults() {
	v.Mime = "application/json"
}

func replyError(status uint16, message string) Response {
	return Response{Status: status, Body: "{\"error\":" + jsonx.Encode(message) + "}", Mime: "application/json"}
}

func wire(reply Response) []byte {
	var reason string
	switch reply.Status {
	case 200:
		reason = "OK"
	case 204:
		reason = "No Content"
	case 400:
		reason = "Bad Request"
	case 403:
		reason = "Forbidden"
	case 404:
		reason = "Not Found"
	case 501:
		reason = "Not Implemented"
	default:
		reason = "Internal Server Error"
	}
	out := []byte(nil)
	out = append(out, ("HTTP/1.0 " + strconv.Itoa(int(reply.Status)) + " " + reason + "\r\nContent-Type: " + reply.Mime + "\r\nContent-Length: " + strconv.Itoa(len(reply.Body)) + "\r\n")...)
	out = append(out, "Cache-Control: no-store\r\nX-Content-Type-Options: nosniff\r\nConnection: close\r\n\r\n"...)
	out = append(out, reply.Body...)
	return out
}

func getPage(db int, path string) (Response, error) {
	switch path {
	case "/":
		return page(200, form), nil
	case "/saved":
		v, err := readExport(db)
		if err != nil {
			return Response{}, err
		}
		return v, nil
	case "/popup":
		return page(200, `<h1>Popup boundary fixture</h1><a id="popup" href="/" target="_blank" rel="noopener">Open another tab</a>`), nil
	case "/favicon.ico":
		return Response{Status: 204, Body: "", Mime: "text/html; charset=utf-8"}, nil
	default:
		return page(404, "<h1>Not found</h1>"), nil
	}
}

func parseHeaders(lines []string) *rt.Map[string, string] {
	var headers rt.Map[string, string]
	end := len(lines)
	for i := 1; i < end; i++ {
		pair := rt.SplitN(lines[i], ":", 2)
		if len(pair) != 2 {
			return nil
		}
		name := rt.AsciiLower(pair[0])
		if headers.Lookup(name) != nil || name == "transfer-encoding" {
			return nil
		}
		headers.Insert(name, rt.Trim(pair[1]))
	}
	return new(headers)
}

func postExport(db int, host string, headers rt.Map[string, string], body []byte) (*Response, error) {
	v, _ := headers.Get("host")
	ok3 := v != host
	if !ok3 {
		v2, ok2 := headers.Get("origin")
		if !ok2 {
			v2 = "http://" + host
		}
		ok3 = v2 != "http://"+host
	}
	if ok3 {
		return new(replyError(403, "Loopback fixture origin required")), nil
	}
	v3, _ := headers.Get("content-length")
	size, _ := rt.ParseCount(v3)
	v4, _ := headers.Get("content-type")
	mime := rt.SplitN(v4, ";", 2)
	if size == 0 || size > 32768 || rt.AsciiLower(rt.Trim(mime[0])) != "application/json" {
		return new(replyError(400, "Expected bounded JSON")), nil
	}
	if len(body) < size {
		return nil, nil
	}
	text, _ := rt.Text(body[:size])
	requestValue, err := jsonx.Parse(text)
	if err != nil {
		return new(replyError(400, "Invalid JSON")), nil
	}
	v5, ok6 := requestValue.Get("ids")
	if !ok6 {
		v5 = jsonx.Value{}
	}
	found := identifiers(v5)
	if found == nil {
		return new(replyError(400, "Expected at most 100 nonempty identifiers, each at most 256 characters")), nil
	}
	ids := *found
	v6, err := saveExport(db, ids)
	if err != nil {
		return nil, err
	}
	return new(v6), nil
}

func request(db int, host string, data []byte) (*Response, error) {
	invalid := replyError(400, "Invalid request")
	pos, ok := rt.Find(rt.Lossy(data), "\r\n\r\n")
	if !ok {
		if len(data) > 32768 {
			return new(invalid), nil
		}
		return nil, nil
	}
	if pos > 32768 || pos+4 > len(data) {
		return new(invalid), nil
	}
	head, err := rt.Text(data[:pos])
	if err != nil {
		return new(invalid), nil
	}
	lines := rt.Split(head, "\r\n")
	start := rt.Split(lines[0], " ")
	if len(start) != 3 {
		return new(invalid), nil
	}
	found := parseHeaders(lines)
	if found == nil {
		return new(invalid), nil
	}
	headers := *found
	if start[0] == "GET" {
		v, err := getPage(db, start[1])
		if err != nil {
			return nil, err
		}
		return new(v), nil
	}
	if start[0] != "POST" {
		return new(replyError(501, "Unsupported method")), nil
	}
	if start[1] != "/exports" {
		return new(replyError(404, "Unknown endpoint")), nil
	}
	v2, err := postExport(db, host, headers, data[pos+4:len(data)])
	if err != nil {
		return nil, err
	}
	return v2, nil
}
