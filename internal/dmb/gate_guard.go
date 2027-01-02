package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func guardTarget(v jsonx.Value) *string {
	for _, key := range []string{"file_path", "path", "Path", "TargetFile"} {
		v2, _ := v.Get(key)
		value := rt.Or(v2.AsString(), "")
		if !(value == "") {
			return new(value)
		}
	}
	for _, key2 := range []string{"tool_input", "arguments", "input"} {
		child, ok := v.Get(key2)
		if !ok {
			continue
		}
		if found := guardTarget(child); found != nil {
			return new(*found)
		}
	}
	return nil
}

func guardAllowed(h *Host, root, path string) bool {
	target, err := realPath(h, nativeJoin(root, path))
	if err != nil {
		return false
	}
	v, _ := inside(h, target, root)
	if v {
		return true
	}
	raw, err := h.Fs.ReadText(nativeJoin(root, ".deepmodebot.json"))
	if err != nil {
		return false
	}
	settings, err := jsonx.Parse(raw)
	if err != nil {
		return false
	}
	v2, _ := settings.Get("extraWriteRoots")
	if !v2.IsList() {
		return false
	}
	items := v2.Items()
	for i := range len(items) {
		name := rt.Trim(rt.Or(items[i].AsString(), ""))
		if !(name == "") {
			v3, _ := inside(h, target, nativeJoin(root, name))
			if v3 {
				return true
			}
		}
	}
	return false
}

func guardJSONError(raw string, bad jsonx.Bad) string {
	eof := bad.Found == jsonx.End
	var end int
	if eof {
		end = len(raw)
	} else {
		end = bad.At
	}
	line := 1
	column := 0
	for i := range end {
		if raw[i] == 10 {
			line++
			column = 0
		} else {
			column++
		}
	}
	if !eof {
		column++
	}
	prefixValue := rt.Trim(raw[:end])
	var reason string
	if eof {
		if strings.HasSuffix(prefixValue, "{") {
			reason = "EOF while parsing an object"
		} else if strings.HasSuffix(prefixValue, "[") {
			reason = "EOF while parsing a list"
		} else if bad.At < len(raw) && raw[bad.At] == 34 {
			reason = "EOF while parsing a string"
		} else {
			reason = "EOF while parsing a value"
		}
	} else if strings.HasSuffix(prefixValue, "{") {
		reason = "key must be a string"
	} else {
		reason = "expected value"
	}
	return reason + " at line " + strconv.Itoa(line) + " column " + strconv.Itoa(column)
}

func gateGuard(h *Host, args []string) byte {
	project := "."
	target := ""
	i := 0
	for i < len(args) {
		if args[i] == "--root" {
			project = args[i+1]
		} else {
			target = args[i+1]
		}
		i += 2
	}
	root, err := realPath(h, project)
	if err != nil {
		h.Stdio.Eprintln("dmb-gate guard [BLOCKED]: cannot resolve project root")
		return 2
	}
	if target == "" {
		bytesValue, err := h.Stdio.ReadAll(16777216)
		if err != nil {
			h.Stdio.Eprintln("dmb-gate guard [BLOCKED]: cannot read stdin or input exceeds 16 MiB")
			return 2
		}
		raw, err := rt.Text(bytesValue)
		if err != nil {
			h.Stdio.Eprintln("dmb-gate guard [BLOCKED]: invalid UTF-8")
			return 2
		}
		if rt.Trim(raw) == "" {
			return 0
		}
		var value jsonx.Value
		subject := rt.Try(jsonx.Parse(raw))
		if subject.Err == nil {
			value = subject.Value
		} else {
			errValue := subject.Err.(jsonx.Bad)
			h.Stdio.Eprintln("dmb-gate guard [BLOCKED]: malformed stdin JSON: " + guardJSONError(raw, errValue))
			return 2
		}
		found := guardTarget(value)
		if found == nil {
			return 0
		}
		target = *found
	}
	if guardAllowed(h, root, target) {
		return 0
	}
	h.Stdio.Eprintln("dmb-gate guard [BLOCKED]: write to `" + target + "` is outside project root `" + root + "` (add to extraWriteRoots in .deepmodebot.json if intentional)")
	return 2
}
