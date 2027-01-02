package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const e2eMaxJSON int = 4194304

const e2eURLPolicy string = "only credential-free HTTP(S) URLs are allowed"

func e2eReserved(name string) bool {
	low := rt.AsciiLower(name)
	return ciIn([]string{"con", "prn", "aux", "nul"}, low) || len(low) == 4 && (strings.HasPrefix(low, "com") || strings.HasPrefix(low, "lpt")) && low[3] >= 48 && low[3] <= 57
}

// Walk only validated JSON. Keep the original byte offsets for diagnostics
// even when two different escape sequences decode to the same key.
func e2eSpace(raw string, pos *int) {
	for *pos < len(raw) && raw[*pos] <= 32 {
		*pos++
	}
}

func e2eDuplicate(raw string, pos int, key string) DbError {
	var at int
	if pos < len(raw) && raw[pos] == 125 {
		at = pos + 1
	} else {
		at = pos
	}
	line := 1
	start := 0
	for j := range at {
		if raw[j] == 10 {
			line++
			start = j + 1
		}
	}
	return DbError{Message: "duplicate JSON key: " + key + " at line " + strconv.Itoa(line) + " column " + strconv.Itoa(at-start)}
}

func e2eScalar(v jsonx.Value, raw string, pos *int) error {
	if v.IsNumber() {
		found := v.AsFloat()
		if found == nil {
			return DbError{Message: "number out of range"}
		}
		n := *found
		if !rt.IsFinite(n) {
			return DbError{Message: "non-finite float"}
		}
	}
	for *pos < len(raw) {
		c := raw[*pos]
		if c <= 32 || c == 44 || c == 93 || c == 125 {
			break
		}
		*pos++
	}
	return nil
}

func e2eUnique(v jsonx.Value, raw string, pos *int, depth int) error {
	e2eSpace(raw, pos)
	if v.IsObject() {
		keys := v.Keys()
		values := v.Items()

		if depth >= 127 {
			return DbError{Message: "recursion limit exceeded"}
		}
		var names rt.Set[string]
		*pos++
		for i := range len(keys) {
			if i > 0 {
				*pos++
			}
			e2eSpace(raw, pos)
			*pos = craftQuotedEnd(raw, *pos)
			e2eSpace(raw, pos)
			*pos++
			if err := e2eUnique(values[i], raw, pos, depth+1); err != nil {
				return err
			}
			e2eSpace(raw, pos)
			if !names.Insert(keys[i]) {
				return e2eDuplicate(raw, *pos, keys[i])
			}
		}
		e2eSpace(raw, pos)
		*pos++
	} else if v.IsList() {
		items := v.Items()

		if depth >= 127 {
			return DbError{Message: "recursion limit exceeded"}
		}
		*pos++
		for i := range len(items) {
			if i > 0 {
				*pos++
			}
			if err := e2eUnique(items[i], raw, pos, depth+1); err != nil {
				return err
			}
			e2eSpace(raw, pos)
		}
		e2eSpace(raw, pos)
		*pos++
	} else if *pos < len(raw) && raw[*pos] == 34 {
		*pos = craftQuotedEnd(raw, *pos)
	} else if err := e2eScalar(v, raw, pos); err != nil {
		return err
	}
	return nil
}

func e2eParse(bytesValue []byte) (jsonx.Value, error) {
	if len(bytesValue) > e2eMaxJSON {
		return jsonx.Value{}, DbError{Message: "JSON exceeds 4 MiB"}
	}
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid UTF-8: " + promptUTF8Error(bytesValue)}
	}
	var v jsonx.Value
	subject := rt.Try(jsonx.Parse(raw))
	if subject.Err == nil {
		v = subject.Value
	} else {
		bad := subject.Err.(jsonx.Bad)
		return jsonx.Value{}, DbError{Message: guardJSONError(raw, bad)}
	}
	pos := 0
	if err := e2eUnique(v, raw, &pos, 0); err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func e2eRead(h *Host, path string) (jsonx.Value, error) {
	meta, err := h.Fs.StatFollow(path)
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "cannot read JSON " + path + ": " + gateMapError(failure.Kind)}
	}
	if meta.Len > e2eMaxJSON {
		return jsonx.Value{}, DbError{Message: "JSON exceeds 4 MiB"}
	}
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "cannot read JSON " + path + ": " + gateMapError(failure.Kind)}
	}
	v, err := e2eParse(data)
	if err != nil {
		failure := err.(DbError)
		return jsonx.Value{}, DbError{Message: "cannot read JSON " + path + ": " + failure.Message}
	}
	return v, nil
}

func e2eText(v jsonx.Value, limit int) *string {
	found := v.AsString()
	if found == nil {
		return nil
	}
	s := *found
	if s == "" || len(s) > limit || strings.Contains(s, "\x00") {
		return nil
	}
	return new(s)
}

func e2eInt(v jsonx.Value, minValue, maxValue int64) *int64 {
	found := v.AsInt64()
	if found == nil {
		return nil
	}
	n := *found
	if n < minValue || n > maxValue || !evalInteger(v) {
		return nil
	}
	return new(n)
}

func e2eFields(v jsonx.Value, keys []string) bool {
	if !v.IsObject() {
		return false
	}
	names := v.Keys()
	if len(names) != len(keys) {
		return false
	}
	for _, key := range keys {
		if v.Lookup(key) == nil {
			return false
		}
	}
	return true
}

func e2eOrigin(url string) (string, error) {
	if url == "" || len(url) > 8192 || strings.Contains(url, "\x00") {
		return "", DbError{Message: "URL must be nonempty text"}
	}
	for c := range rt.Chars(url) {
		if rt.IsSpace(c) || c == 92 {
			return "", DbError{Message: e2eURLPolicy}
		}
	}
	sep, ok := rt.Find(url, "://")
	if !ok {
		return "", DbError{Message: "invalid URL"}
	}
	scheme := rt.AsciiLower(url[:sep])
	if scheme != "http" && scheme != "https" {
		return "", DbError{Message: e2eURLPolicy}
	}
	tail := url[sep+3 : len(url)]
	for c := range rt.Chars(tail) {
		if c == 47 || c == 63 || c == 35 {
			break
		}
		if c == 64 {
			return "", DbError{Message: e2eURLPolicy}
		}
	}
	parsed, err := rt.ParseURL(scheme + "://" + tail)
	if err != nil {
		return "", DbError{Message: "invalid URL"}
	}
	host := rt.AsciiLower(percentUnquote(parsed.Host))
	if findRule(compileRule("^[a-z0-9.-]+$"), host, 0) == nil {
		return "", DbError{Message: "use an ASCII DNS name or IPv4 host"}
	}
	bare, ok2 := strings.CutSuffix(host, ".")
	if !ok2 {
		bare = host
	}
	if found := tourIpv4(bare); found != nil {
		host = strconv.Itoa(*found/16777216) + "." + strconv.Itoa(*found/65536%256) + "." + strconv.Itoa(*found/256%256) + "." + strconv.Itoa(*found%256)
	} else if findRule(compileRule("(^|\\.)([0-9]+|0x[0-9a-f]*)$"), bare, 0) != nil {
		return "", DbError{Message: "invalid URL"}
	}
	var defaultPort uint16
	if scheme == "https" {
		defaultPort = 443
	} else {
		defaultPort = 80
	}
	port := rt.Or(parsed.Port, defaultPort)
	if port != defaultPort {
		return scheme + "://" + host + ":" + strconv.Itoa(int(port)), nil
	}
	return scheme + "://" + host, nil
}

func e2eAction(action jsonx.Value, allowed rt.Set[string]) (string, error) {
	if !action.IsObject() {
		return "", DbError{Message: "action must be an object"}
	}
	v, _ := action.Get("type")
	found := v.AsString()
	if found == nil {
		return "", DbError{Message: "action type must be text"}
	}
	kind := *found
	var keys []string
	switch kind {
	case "open":
		keys = []string{"type", "url"}
	case "click", "check", "uncheck", "wait":
		keys = []string{"type", "selector"}
	case "fill":
		keys = []string{"type", "selector", "text"}
	case "press":
		keys = []string{"type", "key"}
	case "pause":
		keys = []string{"type", "ms"}
	case "scroll":
		keys = []string{"type", "direction", "pixels"}
	default:
		return "", DbError{Message: "unsupported action or fields"}
	}
	if !e2eFields(action, keys) {
		return "", DbError{Message: "unsupported action or fields"}
	}
	for _, key := range keys {
		if err := e2eActionField(action, key); err != nil {
			return "", err
		}
	}
	if strings.HasPrefix(boardDisplay(action, "selector", ""), "@") {
		return "", DbError{Message: "replay needs stable selectors, not transient snapshot refs"}
	}
	if kind == "open" {
		v2, err := e2eOrigin(boardDisplay(action, "url", ""))
		if err != nil {
			return "", err
		}
		if !allowed.Has(v2) {
			return "", DbError{Message: "navigation origin is not allowlisted"}
		}
	}
	if kind == "pause" {
		v3, _ := action.Get("ms")
		if e2eInt(v3, 1, 5000) == nil {
			return "", DbError{Message: "pause must be 1..5000 ms"}
		}
	}
	if kind == "scroll" {
		ok4 := !ciIn([]string{"up", "down", "left", "right"}, boardDisplay(action, "direction", ""))
		if !ok4 {
			v4, _ := action.Get("pixels")
			ok4 = e2eInt(v4, 1, 2000) == nil
		}
		if ok4 {
			return "", DbError{Message: "invalid scroll"}
		}
	}
	return kind, nil
}

func e2eActionField(action jsonx.Value, key string) error {
	if ciIn([]string{"type", "ms", "pixels"}, key) {
		return nil
	}
	v2, _ := action.Get(key)
	if key == "text" && rt.Equal(v2.AsString(), new("")) {
		return nil
	}
	found2 := e2eText(v2, 8192)
	if found2 == nil {
		return DbError{Message: "invalid " + key}
	}
	s := *found2
	if strings.HasPrefix(s, "-") {
		return DbError{Message: "option-like " + key + " is not allowed"}
	}
	return nil
}

func e2eEntry(item jsonx.Value, kind string) error {
	v, _ := item.Get("selector")
	found := e2eText(v, 8192)
	if found == nil {
		return DbError{Message: "expectation selector required"}
	}
	sel := *found
	if strings.HasPrefix(sel, "-") || strings.HasPrefix(sel, "@") {
		return DbError{Message: "expectation needs a stable selector"}
	}
	if kind == "state" {
		ok3 := !e2eFields(item, []string{"selector", "property", "equals"}) || !ciIn([]string{"visible", "enabled", "checked"}, boardDisplay(item, "property", ""))
		if !ok3 {
			v2, _ := item.Get("equals")
			ok3 = v2.AsBool() == nil
		}
		if ok3 {
			return DbError{Message: "invalid state expectation"}
		}
		return nil
	}
	contains := e2eFields(item, []string{"selector", "contains"})
	if !contains && !e2eFields(item, []string{"selector", "equals"}) {
		return DbError{Message: "invalid text expectation"}
	}
	var key string
	if contains {
		key = "contains"
	} else {
		key = "equals"
	}
	v2, _ := item.Get(key)
	found2 := v2.AsString()
	if found2 == nil {
		return DbError{Message: "invalid expected text"}
	}
	term := *found2
	if len(term) > 8192 || strings.Contains(term, "\x00") {
		return DbError{Message: "invalid expected text"}
	}
	if contains && rt.Trim(term) == "" {
		return DbError{Message: "contains needs nonblank text; it would always pass"}
	}
	return nil
}

func e2eExpected(expected jsonx.Value, allowed rt.Set[string]) error {
	if !expected.IsObject() {
		return DbError{Message: "expectations are required"}
	}
	keys := expected.Keys()
	if len(keys) == 0 {
		return DbError{Message: "expectations are required"}
	}
	for i := range len(keys) {
		if !ciIn([]string{"url", "text", "state"}, keys[i]) {
			return DbError{Message: "expectations are required"}
		}
	}
	if found := expected.Lookup("url"); found != nil {
		found2 := found.AsString()
		if found2 == nil {
			return DbError{Message: "expected URL is not allowlisted"}
		}
		s := *found2
		v, err := e2eOrigin(s)
		if err != nil {
			return err
		}
		if !allowed.Has(v) {
			return DbError{Message: "expected URL is not allowlisted"}
		}
	}
	for _, key := range []string{"text", "state"} {
		if expected.Lookup(key) == nil {
			continue
		}
		rows := rulesRows(expected, key)
		if len(rows) == 0 || len(rows) > 8 {
			return DbError{Message: "expectation list needs 1..8 entries"}
		}
		for _, item := range rows {
			if err := e2eEntry(item, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func e2eValidate(v jsonx.Value) error {
	if !v.IsObject() {
		return DbError{Message: "scenario must be an object"}
	}
	keys := v.Keys()
	for i := range len(keys) {
		if !ciIn([]string{"schema_version", "intent", "allowed_origins", "steps"}, keys[i]) {
			return DbError{Message: "unknown scenario fields"}
		}
	}
	return e2eValidateHeader(v)
}

func e2eValidateHeader(v jsonx.Value) error {
	v2, _ := v.Get("schema_version")
	if e2eInt(v2, 1, 1) == nil {
		return DbError{Message: "scenario version must be 1"}
	}
	v3, _ := v.Get("intent")
	if e2eText(v3, 32768) == nil {
		return DbError{Message: "operator intent is required verbatim"}
	}
	origins := rulesRows(v, "allowed_origins")
	if len(origins) == 0 || len(origins) > 20 {
		return DbError{Message: "allow 1..20 explicit origins"}
	}
	var allowed rt.Set[string]
	for _, item := range origins {
		found := item.AsString()
		if found == nil {
			return DbError{Message: "origins must be canonical, without paths"}
		}
		s := *found
		v4, err := e2eOrigin(s)
		if err != nil {
			return err
		}
		if v4 != s {
			return DbError{Message: "origins must be canonical, without paths"}
		}
		if !allowed.Insert(s) {
			return DbError{Message: "duplicate origins"}
		}
	}
	steps := rulesRows(v, "steps")
	if len(steps) == 0 || len(steps) > 40 {
		return DbError{Message: "scenario needs 1..40 steps"}
	}
	var ids rt.Set[string]
	pattern := compileRule("^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$")
	opened := false
	for _, step := range steps {
		if !e2eFields(step, []string{"id", "action", "expected"}) {
			return DbError{Message: "invalid step fields"}
		}
		id := boardDisplay(step, "id", "")
		if findRule(pattern, id, 0) == nil || e2eReserved(id) || !ids.Insert(rt.AsciiLower(id)) {
			return DbError{Message: "invalid, reserved, or repeated step id"}
		}
		v4, _ := step.Get("action")
		kind, err := e2eAction(v4, allowed)
		if err != nil {
			return err
		}
		if ids.Len() == 1 {
			opened = kind == "open"
		}
		v5, _ := step.Get("expected")
		if err := e2eExpected(v5, allowed); err != nil {
			return err
		}
	}
	if !opened {
		return DbError{Message: "first step must open an allowlisted URL"}
	}
	return nil
}

func e2eSpecs(expected jsonx.Value) []jsonx.Value {
	var specs []jsonx.Value
	if found := expected.Lookup("url"); found != nil {
		var obj rt.Map[string, jsonx.Value]
		obj.Insert("kind", cockpitStr("url"))
		obj.Insert("equals", *found)
		specs = append(specs, rulesObj(obj))
	}
	for _, kind := range []string{"text", "state"} {
		for _, item := range rulesRows(expected, kind) {
			if item.IsObject() {
				obj := decisionFields(item)
				obj.Insert("kind", cockpitStr(kind))
				specs = append(specs, rulesObj(obj))
			}
		}
	}
	return specs
}

func e2ePasses(spec, actual jsonx.Value) bool {
	eq, _ := spec.Get("equals")
	if boardDisplay(spec, "kind", "") == "state" {
		return actual.AsBool() != nil && rt.Equal(actual, eq)
	}
	found := actual.AsString()
	if found == nil {
		return false
	}
	s := *found
	v, _ := spec.Get("contains")
	if found2 := v.AsString(); found2 != nil {
		return strings.Contains(s, *found2)
	}
	return rt.Equal(eq.AsString(), new(s))
}
