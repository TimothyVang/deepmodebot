package dmb

import (
	"encoding/json"
	"net/url"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const harHelp = "Usage: dmb har sanitize --har <recording.har> --output <new-file>\nWrites a minimized HAR: no headers, cookies, query values or non-JSON bodies; JSON values become type-shaped examples.\nURL paths and field names remain. Review the result before sharing it.\n"

func harShape(v jsonx.Value) jsonx.Value {
	switch {
	case v.IsObject():
		keys := v.Keys()
		values := make([]jsonx.Value, len(keys))
		for i, key := range keys {
			field, _ := v.Get(key)
			values[i] = harShape(field)
		}
		return jsonx.Object(keys, values)
	case v.IsList():
		if first, ok := v.At(0); ok {
			return jsonx.List([]jsonx.Value{harShape(first)})
		}
		return jsonx.List(nil)
	case v.IsString():
		return jsonx.String("REDACTED")
	case v.IsBool():
		return jsonx.Bool(false)
	case v.IsNumber():
		return jsonx.Number("0")
	default:
		return jsonx.Value{}
	}
}

func harBody(part jsonx.Value) (string, bool) {
	if !strings.Contains(boardDisplay(part, "mimeType", ""), "json") || boardDisplay(part, "encoding", "") != "" {
		return "", false
	}
	text := hookString(part, "text")
	if text == nil {
		return "", false
	}
	body, err := jsonx.Parse(*text)
	if err != nil {
		return "", false
	}
	return harShape(body).Encode(), true
}

func harEntry(entry jsonx.Value) (map[string]any, error) {
	request, ok := entry.Get("request")
	if !ok {
		return nil, UsageError{Message: "HAR entry has no request"}
	}
	response, ok := entry.Get("response")
	if !ok {
		return nil, UsageError{Message: "HAR entry has no response"}
	}
	method := hookString(request, "method")
	if method == nil {
		return nil, UsageError{Message: "HAR request has no method"}
	}
	raw := hookString(request, "url")
	if raw == nil {
		return nil, UsageError{Message: "HAR request has no URL"}
	}
	statusValue, _ := response.Get("status")
	status := statusValue.AsInt64()
	if status == nil {
		return nil, UsageError{Message: "HAR response has no status"}
	}
	u, err := url.Parse(*raw)
	if err != nil {
		return nil, UsageError{Message: "HAR has an invalid request URL"}
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return nil, UsageError{Message: "HAR request URLs must be HTTP(S)"}
	}
	if u.User != nil {
		return nil, UsageError{Message: "HAR request URLs must not contain credentials"}
	}
	base, _, _ := strings.Cut(*raw, "#")
	base, query, _ := strings.Cut(base, "?")
	listed := []map[string]string{}
	var clean strings.Builder
	clean.WriteString(base)
	for field := range strings.SplitSeq(query, "&") {
		if field == "" {
			continue
		}
		key, _, _ := strings.Cut(field, "=")
		if len(listed) == 0 {
			clean.WriteByte('?')
		} else {
			clean.WriteByte('&')
		}
		clean.WriteString(key)
		clean.WriteString("=REDACTED")
		name := percentUnquote(strings.ReplaceAll(key, "+", " "))
		listed = append(listed, map[string]string{"name": name, "value": "REDACTED"})
	}
	empty := [0]any{}
	sent := map[string]any{"method": *method, "url": clean.String(), "httpVersion": "HTTP/1.1", "headers": empty, "cookies": empty, "queryString": listed, "headersSize": -1, "bodySize": 0}
	post, _ := request.Get("postData")
	if text, ok := harBody(post); ok {
		sent["postData"] = map[string]string{"mimeType": "application/json", "text": text}
	}
	content, _ := response.Get("content")
	kept := map[string]any{"size": 0, "mimeType": rt.Or(hookString(content, "mimeType"), "")}
	if text, ok := harBody(content); ok {
		kept["text"] = text
	}
	got := map[string]any{"status": *status, "statusText": "", "httpVersion": "HTTP/1.1", "headers": empty, "cookies": empty, "content": kept, "redirectURL": "", "headersSize": -1, "bodySize": 0}
	return map[string]any{"startedDateTime": "2000-01-01T00:00:00Z", "time": 0, "request": sent, "response": got, "cache": struct{}{}, "timings": map[string]int{"send": 0, "wait": 0, "receive": 0}}, nil
}

func harSanitized(raw string) ([]byte, error) {
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return nil, UsageError{Message: "invalid HAR JSON: " + guardJSONError(raw, err.(jsonx.Bad))}
	}
	log, _ := doc.Get("log")
	rows, _ := log.Get("entries")
	if rows.Len() == 0 {
		return nil, UsageError{Message: "HAR contains no requests"}
	}
	entries := make([]map[string]any, 0, rows.Len())
	for _, row := range rows.Items() {
		entry, err := harEntry(row)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	clean := map[string]any{"version": "1.2", "creator": map[string]string{"name": "dmb har sanitize", "version": "1"}, "entries": entries}
	out, err := json.MarshalIndent(map[string]any{"log": clean}, "", "  ")
	return append(out, '\n'), err
}

func harCLI(h *Host, args []string) (byte, error) {
	if len(args) == 0 || ciIn([]string{"-h", "--help"}, args[0]) {
		return 0, h.Stdio.Write([]byte(harHelp))
	}
	if len(args) != 5 || args[0] != "sanitize" || args[1] != "--har" || args[3] != "--output" {
		h.Stdio.Eprintln(strings.TrimSpace(harHelp))
		return 2, nil
	}
	raw, err := h.Fs.ReadText(args[2])
	if err != nil {
		h.Stdio.Eprintln("har: cannot read " + args[2])
		return 1, nil
	}
	clean, err := harSanitized(raw)
	if err == nil {
		err = workflowWriteNew(h, args[4], clean)
	}
	if err != nil {
		if failure, ok := err.(UsageError); ok {
			h.Stdio.Eprintln("har: " + failure.Message)
		} else {
			return 0, err
		}
		return 1, nil
	}
	rulesPrint(h, "Wrote "+args[4]+". Review URL paths, field names and body shapes before sharing it.")
	return 0, nil
}
