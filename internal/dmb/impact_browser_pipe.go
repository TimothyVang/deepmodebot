package dmb

import (
	"encoding/binary"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Playwright run-driver transports one JSON message per little-endian
// length-prefixed frame. Events may arrive between a request and its reply.
type AppBrowser struct {
	Child    *sys.Child
	Buffer   []byte
	Offset   int
	Seq      int
	Timeout  int
	Chromium string
	Frame    string
	Browser  string
}

func browserFrameSize(bytesValue []byte) int {
	return int(bytesValue[0]) | int(bytesValue[1])<<8 | int(bytesValue[2])<<16 | int(bytesValue[3])<<24
}

func browserRead(pw *AppBrowser) (jsonx.Value, error) {
	chunk := []byte(nil)
	for {
		start := pw.Offset
		if len(pw.Buffer)-start >= 4 {
			lenValue := browserFrameSize(pw.Buffer[start:])
			if lenValue > 16777216 {
				return jsonx.Value{}, UsageError{Message: "oversized Playwright frame"}
			}
			end := start + 4 + lenValue
			if end <= len(pw.Buffer) {
				raw, err := rt.Text(pw.Buffer[start+4 : end])
				if err != nil {
					return jsonx.Value{}, UsageError{Message: "invalid driver text"}
				}
				pw.Offset = end
				v, err := jsonx.Parse(raw)
				if err != nil {
					return jsonx.Value{}, UsageError{Message: "invalid driver JSON"}
				}
				return v, nil
			}
		}
		if start > 0 {
			rest := []byte(nil)
			rest = append(rest, pw.Buffer[start:]...)
			pw.Buffer = rest
			pw.Offset = 0
		}
		chunk = chunk[:0]
		count, err := pw.Child.ReadStdoutWithin(&chunk, 60000000000)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "Playwright read failed"}
		}
		if count == 0 {
			return jsonx.Value{}, UsageError{Message: "Playwright driver closed its output"}
		}
		pw.Buffer = append(pw.Buffer, chunk...)
	}
}

func browserSend(h *Host, pw *AppBrowser, guid, method string, params jsonx.Value) (int, error) {
	pw.Seq++
	meta := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "timeout", B: cockpitNum(pw.Timeout)}})
	packet := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitNum(pw.Seq)}, rt.Tuple2[string, jsonx.Value]{A: "guid", B: cockpitStr(guid)}, rt.Tuple2[string, jsonx.Value]{A: "method", B: cockpitStr(method)}, rt.Tuple2[string, jsonx.Value]{A: "params", B: params}, rt.Tuple2[string, jsonx.Value]{A: "metadata", B: meta}}).Encode()
	bytesValue := []byte(nil)
	bytesValue = binary.LittleEndian.AppendUint32(bytesValue, uint32(len(packet)))
	bytesValue = append(bytesValue, []byte(packet)...)
	pos := 0
	for pos < len(bytesValue) {
		n, err := routeWritePipe(pw.Child, bytesValue[pos:])
		if err != nil {
			return 0, UsageError{Message: "Playwright write failed"}
		}
		if n == 0 {
			h.Clock.Sleep(time.Duration(1) * time.Millisecond)
		}
		pos += n
	}
	return pw.Seq, nil
}

func browserChannel(value jsonx.Value, key string) (string, error) {
	v, _ := value.Get(key)
	found := hookString(v, "guid")
	if found == nil {
		return "", UsageError{Message: "missing Playwright " + key + " channel"}
	}
	return *found, nil
}

func browserEvent(h *Host, pw *AppBrowser, msg jsonx.Value) error {
	data, _ := msg.Get("params")
	method := boardDisplay(msg, "method", "")
	if method == "__create__" {
		init, _ := data.Get("initializer")
		kind := boardDisplay(data, "type", "")
		if kind == "Playwright" {
			v, err := browserChannel(init, "chromium")
			if err != nil {
				return err
			}
			pw.Chromium = v
		}
		if kind == "Page" && pw.Frame == "" {
			v2, err := browserChannel(init, "mainFrame")
			if err != nil {
				return err
			}
			pw.Frame = v2
		}
	} else if method == "route" {
		v, err := browserChannel(data, "route")
		if err != nil {
			return err
		}
		if _, err := browserSend(h, pw, v, "abort", cockpitObject([]rt.Tuple2[string, jsonx.Value]{})); err != nil {
			return err
		}
	} else if method == "webSocketRoute" {
		v, err := browserChannel(data, "webSocketRoute")
		if err != nil {
			return err
		}
		if _, err := browserSend(h, pw, v, "closePage", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "wasClean", B: jsonx.Bool(true)}})); err != nil {
			return err
		}
	} else if method == "navigated" && boardDisplay(msg, "guid", "") == pw.Frame && boardDisplay(data, "url", "") != "about:blank" {
		return UsageError{Message: "subject navigated outside its disposable document"}
	}
	return nil
}

func browserCall(h *Host, pw *AppBrowser, guid, method string, params jsonx.Value) (jsonx.Value, error) {
	id, err := browserSend(h, pw, guid, method, params)
	if err != nil {
		return jsonx.Value{}, err
	}
	for {
		msg, err := browserRead(pw)
		if err != nil {
			return jsonx.Value{}, err
		}
		v, _ := msg.Get("id")
		if !rt.Equal(v.AsInt(), new(id)) {
			if err := browserEvent(h, pw, msg); err != nil {
				return jsonx.Value{}, err
			}
			continue
		}
		if found := msg.Lookup("error"); found != nil {
			v2, _ := found.Get("error")
			detail := rt.Or(hookString(v2, "message"), "driver failed")
			return jsonx.Value{}, UsageError{Message: method + ": " + firstChars(detail, 1000)}
		}
		v3, _ := msg.Get("result")
		return v3, nil
	}
}
