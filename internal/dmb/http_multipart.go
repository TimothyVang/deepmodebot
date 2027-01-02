package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/codec"
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const traceBodyLimit int = 33554432

func multipartParameter(line, key string) *string {
	for _, part := range rt.Split(line, ";") {
		eq, ok := rt.Find(part, "=")
		if !ok {
			continue
		}
		if rt.AsciiLower(rt.Trim(part[:eq])) != key {
			continue
		}
		value := rt.Trim(part[eq+1 : len(part)])
		a := 0
		b := len(value)
		for a < b && value[a] == 34 {
			a++
		}
		for b > a && value[b-1] == 34 {
			b--
		}
		return new(value[a:b])
	}
	return nil
}

func multipartName(headers []byte) string {
	for _, line := range rt.Split(rt.Lossy(headers), "\n") {
		if strings.HasPrefix(rt.AsciiLower(line), "content-disposition:") {
			if found := multipartParameter(line, "name"); found != nil {
				return *found
			}
		}
	}
	return ""
}

// Dedicated JSON parts override the envelope, regardless of their wire order.
func multipartMerge(item *TracePayload, data TracePayload) {
	if item.Inputs.IsNull() {
		item.Inputs = data.Inputs
	}
	if item.Outputs.IsNull() {
		item.Outputs = data.Outputs
	}
	if item.Extra.IsNull() {
		item.Extra = data.Extra
	}
	if !(data.TraceID == "") {
		item.TraceID = data.TraceID
	}
	if !(data.ParentRunID == "") {
		item.ParentRunID = data.ParentRunID
	}
	if !(data.SessionName == "") {
		item.SessionName = data.SessionName
	}
	if !(data.Name == "") {
		item.Name = data.Name
	}
	if !(data.RunType == "") {
		item.RunType = data.RunType
	}
	if !(data.DottedOrder == "") {
		item.DottedOrder = data.DottedOrder
	}
	if !data.StartTime.IsNull() {
		item.StartTime = data.StartTime
	}
	if !data.EndTime.IsNull() {
		item.EndTime = data.EndTime
	}
	if !(len(data.Tags) == 0) {
		item.Tags = slices.Clone(data.Tags)
	}
	if !(data.Error == "") {
		item.Error = data.Error
	}
}

func multipartItem(runs *rt.Map[string, TracePayload], name string, bytesValue []byte) {
	fields := rt.Split(name, ".")
	if len(fields) < 2 {
		return
	}
	found := runs.Remove(fields[1])
	if found == nil {
		found = new(TracePayload{
			ID:        fields[1],
			StartTime: jsonx.Value{},
			EndTime:   jsonx.Value{},
			Inputs:    jsonx.Value{},
			Outputs:   jsonx.Value{},
			Extra:     jsonx.Value{},
		})
	}
	item := *found
	raw, _ := rt.Text(bytesValue)
	if len(fields) == 2 {
		if result := rt.Try(jsonx.Decode[TracePayload](raw)); result.Err == nil {
			multipartMerge(&item, result.Value)
		}
	} else {
		subject := fields[2]
		switch subject {
		case "inputs":
			v, err := jsonx.Parse(raw)
			if err != nil {
				v = jsonx.Value{}
			}
			item.Inputs = v
		case "outputs":
			v2, err := jsonx.Parse(raw)
			if err != nil {
				v2 = jsonx.Value{}
			}
			item.Outputs = v2
		case "extra":
			v3, err := jsonx.Parse(raw)
			if err != nil {
				v3 = jsonx.Value{}
			}
			item.Extra = v3
		default:
		}
	}
	runs.Insert(fields[1], item)
}

func multipartPart(runs *rt.Map[string, TracePayload], data []byte, pos, next int, count *int) *HttpResponse {
	end := next
	if end > pos && data[end-1] == 10 {
		end--
		if end > pos && data[end-1] == 13 {
			end--
		}
	}
	sep := rt.FindBytes(data, pos, end, []byte("\r\n\r\n"))
	width := 4
	if sep == end {
		sep = rt.FindBytes(data, pos, end, []byte("\n\n"))
		width = 2
	}
	if sep == end {
		return new(httpError(400, "malformed multipart payload: missing header separator"))
	}
	*count++
	if *count > 500 {
		return new(httpError(413, "too many multipart parts"))
	}
	multipartItem(runs, multipartName(data[pos:sep]), data[sep+width:end])
	return nil
}

func multipartIngest(h *Host, db int, data []byte, boundary string) HttpResponse {
	var runs rt.Map[string, TracePayload]
	delim := "--" + boundary
	marker := []byte(delim)
	pos := rt.FindBytes(data, 0, len(data), marker)
	if pos == len(data) {
		return httpError(400, "malformed multipart payload: boundary not found")
	}
	count := 0
	for pos < len(data) {
		pos += len(marker)
		if pos+2 <= len(data) && data[pos] == 13 && data[pos+1] == 10 {
			pos += 2
		} else if pos < len(data) && data[pos] == 10 {
			pos++
		} else {
			break
		}
		next := rt.FindBytes(data, pos, len(data), marker)
		if next == len(data) {
			return httpError(400, "malformed multipart payload: closing boundary not found")
		}
		if found := multipartPart(&runs, data, pos, next, &count); found != nil {
			return *found
		}
		pos = next
	}
	// Persist only after checking every part and the overall part count.
	accepted := 0
	for _, item := range runs.Values() {
		if rt.Try(traceSave(h, db, item)).Err == nil {
			accepted++
		}
	}
	return httpJSON(202, "{\"accepted\":"+strconv.Itoa(accepted)+"}")
}

func traceMultipart(h *Host, db int, req HttpRequest) HttpResponse {
	if req.Method != "POST" {
		return httpError(405, "POST required")
	}
	input := req.Raw
	if len(input) > traceBodyLimit {
		return httpError(400, "length limit exceeded")
	}
	ct, _ := req.Headers.Get("content-type")
	var param *string
	if strings.HasPrefix(rt.AsciiLower(ct), "multipart/") {
		param = multipartParameter(ct, "boundary")
	} else {
		param = nil
	}
	if param == nil {
		if len(input) == 0 {
			return traceBatch(h, db, req)
		}
		text, err := rt.Text(input)
		if err != nil {
			return httpError(400, "invalid run batch")
		}
		return traceBatch(h, db, HttpRequest{Method: "POST", Body: text, Raw: []byte(nil), Path: "/"})
	}
	v, _ := req.Headers.Get("content-encoding")
	encoding := rt.AsciiLower(rt.Trim(v))
	var decoded []byte
	switch encoding {
	case "", "identity":
		return multipartIngest(h, db, input, *param)
	case "gzip", "x-gzip":
		v2, err := codec.Gunzip(input, traceBodyLimit)
		if err != nil {
			return httpError(400, "invalid gzip stream")
		}
		decoded = v2
	case "deflate":
		v3, err := codec.Unzlib(input, codec.Limits{MaxOut: traceBodyLimit})
		if err != nil {
			return httpError(400, "invalid deflate stream")
		}
		decoded = v3
	case "zstd":
		v4, err := codec.Unzstd(input, traceBodyLimit)
		if err != nil {
			return httpError(400, "invalid zstd stream")
		}
		decoded = v4
	default:
		return httpError(400, "unsupported content-encoding: "+encoding)
	}
	bytesValue := decoded
	return multipartIngest(h, db, bytesValue, *param)
}
