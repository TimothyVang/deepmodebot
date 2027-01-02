package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Replay bindings use compact JSON, Python floats and escaped UTF-16 units.
func replayDigest(value jsonx.Value) string {
	return wfHashAscii(impactCanonical(value, false, false))
}

func wfHashAscii(text string) string {
	payload := ""
	for c := range rt.Chars(text) {
		if c < 127 {
			payload += string(rune(c))
		} else if c < 65536 {
			cqUtf16Escape(&payload, c)
		} else {
			cqUtf16Escape(&payload, 0xd800+(c-65536)/1024)
			cqUtf16Escape(&payload, 0xdc00+(c-65536)%1024)
		}
	}
	return hex.EncodeToString(rt.SHA256([]byte(payload)))
}

func replayText(value jsonx.Value, key string) (string, error) {
	found := hookString(value, key)
	if found == nil {
		return "", UsageError{Message: "missing replay " + key}
	}
	return *found, nil
}

func replayParse(text string) (jsonx.Value, error) {
	v, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(text, bad)}
	}
	return v, nil
}

func replayWriteReceipt(h *Host, path string, record jsonx.Value) error {
	fields := decisionFields(record)
	v, _ := record.Get("schema")
	if !rt.Equal(v.AsInt(), new(1)) || fields.Has("seal") {
		return UsageError{Message: "expected unsealed replay record"}
	}
	v2, err := replayText(record, "stdout")
	if err != nil {
		return err
	}
	fields.Insert("output", cockpitStr(replayHashOutput(v2)))
	seal := replayDigest(rulesObj(fields))
	fields.Insert("seal", cockpitStr(seal))
	text := prettyJSON(orderedJSON(rulesObj(fields)))
	if err := workflowWriteNew(h, path, []byte(text)); err != nil {
		return err
	}
	return nil
}

func replayReadReceipt(h *Host, path string) (jsonx.Value, error) {
	v, err := outcomeEventText(h, path, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	text := rt.Or(v, "")
	record, err := replayParse(text)
	if err != nil {
		failure := err.(UsageError)
		return jsonx.Value{}, UsageError{Message: path + ": " + failure.Message}
	}
	fields := decisionFields(record)
	seal := hookString(record, "seal")
	fields.Remove("seal")
	data := rulesObj(fields)
	v2, _ := data.Get("schema")
	if !rt.Equal(v2.AsInt(), new(1)) || !rt.Equal(seal, new(replayDigest(data))) {
		return jsonx.Value{}, UsageError{Message: "replay seal was modified"}
	}
	return data, nil
}

func replayReceipt(h *Host, root string, args []string) (jsonx.Value, error) {
	errorValue := UsageError{Message: "expected write|read RECEIPT"}
	if len(args) != 2 {
		return jsonx.Value{}, errorValue
	}
	path, err := workflowInside(h, root, args[1])
	if err != nil {
		return jsonx.Value{}, err
	}
	if args[0] == "read" {
		v, err := replayReadReceipt(h, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	if args[0] != "write" {
		return jsonx.Value{}, errorValue
	}
	v2, err := controlPacket(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := replayWriteReceipt(h, path, v2); err != nil {
		return jsonx.Value{}, err
	}
	return jsonx.Value{}, nil
}

func replayRelative(h *Host, root, raw string) (string, error) {
	var name string
	if sys.Target() == sys.Windows {
		name = rt.Replace(raw, "\\", "/")
	} else {
		name = raw
	}
	if rt.IsAbsolute(raw) {
		if strings.Contains(name, "\\") {
			return "", UsageError{Message: "replay input is outside the repository"}
		}
		found := fenceRelative(root, name)
		if found == nil {
			return "", UsageError{Message: "replay input is outside the repository"}
		}
		name = *found
	}
	if _, err := workflowInside(h, root, name); err != nil {
		return "", err
	}
	return name, nil
}

func replaySavedVerdict(measurement jsonx.Value, frozen bool) (jsonx.Value, error) {
	hidden, _ := measurement.Get("hidden")
	if frozen {
		return hidden, nil
	}
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"passed", "total", "exit"} {
		v, _ := hidden.Get(key)
		fields.Insert(key, v)
	}
	for _, key2 := range []string{"failed", "passing"} {
		var names []string
		v, _ := hidden.Get(key2)
		v2, err := impactSummaryArray(v, "missing saved "+key2)
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, item := range v2 {
			found := item.AsString()
			if found == nil {
				return jsonx.Value{}, UsageError{Message: "invalid saved test name"}
			}
			names = append(names, *found)
		}
		rt.Sort(names)
		fields.Insert(key2, outcomeModelList(names))
	}
	return rulesObj(fields), nil
}
