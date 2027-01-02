package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func guardTomlEntry(line string, ln int, multiline *string, skip *bool) *string {
	if strings.HasPrefix(line, "[") {
		*skip = true
		return guardTomlHeader(line, ln)
	}
	eq, ok := rt.Find(line, "=")
	if !ok {
		return new("expected key = value at line " + strconv.Itoa(ln))
	}
	if rt.Trim(line[:eq]) == "" {
		return new("empty key at line " + strconv.Itoa(ln))
	}
	value := rt.Trim(line[eq+1 : len(line)])
	if strings.HasPrefix(value, `"""`) || strings.HasPrefix(value, "'''") {
		delim := value[:3]
		if !strings.Contains(value[3:len(value)], delim) {
			*multiline = delim
		}
		*skip = true
	}
	return nil
}

func guardTomlHeader(line string, ln int) *string {
	header := rt.Trim(rt.Split(line, "#")[0])
	if !strings.HasSuffix(header, "]") {
		return new("unclosed table header at line " + strconv.Itoa(ln))
	}
	var n int
	if strings.HasPrefix(header, "[[") && strings.HasSuffix(header, "]]") {
		n = 2
	} else {
		n = 1
	}
	if rt.Trim(header[n:len(header)-n]) == "" {
		return new("empty table header at line " + strconv.Itoa(ln))
	}
	return nil
}

func guardTomlLine(line string, ln int, depth *int32) *string {
	var quote byte
	i := 0
	for i < len(line) {
		b := line[i]
		i++
		if quote != 0 {
			if quote == 34 && b == 92 && i < len(line) {
				i++
				continue
			}
			quote = guardToggleQuote(quote, b)
		} else {
			if b == 35 {
				break
			}
			if b == 34 || b == 39 {
				quote = b
			} else if b == 91 || b == 123 {
				*depth++
			} else if b == 93 || b == 125 {
				*depth--
				if *depth < 0 {
					return new("unexpected closing bracket at line " + strconv.Itoa(ln))
				}
			}
		}
	}
	if quote != 0 {
		return new("unterminated string literal at line " + strconv.Itoa(ln))
	}
	return nil
}

func guardToggleQuote(quote, b byte) byte {
	if b == quote {
		quote = 0
	}
	return quote
}

func guardTomlError(text string) *string {
	multiline := ""
	var depth int32
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		if !(multiline == "") {
			if strings.Contains(raw, multiline) {
				multiline = ""
			}
			continue
		}
		line := rt.Trim(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if depth == 0 {
			skip := false
			if found := guardTomlEntry(line, ln, &multiline, &skip); found != nil {
				return new(*found)
			}
			if skip {
				continue
			}
		}
		if found := guardTomlLine(line, ln, &depth); found != nil {
			return new(*found)
		}
	}
	if !(multiline == "") || depth != 0 {
		return new("unterminated multiline string or bracket")
	}
	return nil
}

func guardPending(doc jsonx.Value) []string {
	if doc.Lookup("slices") == nil {
		return []string{}
	}
	v, _ := doc.Get("inventory")
	if !v.IsList() {
		return []string{}
	}
	items := v.Items()
	var pending []string
	for i := range len(items) {
		v2, _ := items[i].Get("status")
		if rt.Or(v2.AsString(), "") == "pending" {
			v3, _ := items[i].Get("id")
			pending = append(pending, rt.Or(v3.AsString(), "?"))
			if len(pending) == 5 {
				break
			}
		}
	}
	return pending
}

// Validate delimiters in flow-style YAML values. Literal and folded blocks
// may contain arbitrary text and are exempt from collection syntax.
func guardYamlQuoted(line string, b byte, quote *byte, i *int) bool {
	if *quote != 0 {
		if b == 92 && *quote == 34 && *i < len(line) {
			*i++
			return true
		}
		if b == *quote {
			if b == 39 && *i < len(line) && line[*i] == 39 {
				*i++
				return true
			}
			*quote = 0
		}
		return true
	}
	return false
}

func guardYamlValueStart(b byte, i int, flow bool) bool {
	return b == 58 || b == 45 && i == 1 || b == 44 && flow
}

func guardYamlComment(line string, b byte, i int) bool {
	return b == 35 && (i == 1 || line[i-2] == 32)
}

func guardYamlLine(line string, ln, indent int, quote *byte, block **int, closers *[]byte) *string {
	i := 0
	valueStart := true
loop109:
	for i < len(line) {
		b := line[i]
		i++
		if guardYamlQuoted(line, b, quote, &i) {
			continue
		}
		if b == 32 || b == 9 {
			continue
		}
		if guardYamlComment(line, b, i) {
			break
		}
		if valueStart {
			switch b {
			case 34, 39:
				*quote = b
			case 124, 62:
				*block = new(indent)
				break loop109
			case '[':
				*closers = append(*closers, ']')
				continue
			case '{':
				*closers = append(*closers, '}')
				continue
			default:
			}
		}
		if !(len(*closers) == 0) && (b == 93 || b == 125) {
			v, _ := rt.Pop(closers)
			if v != b {
				return new("mismatched flow delimiter at line " + strconv.Itoa(ln) + " column " + strconv.Itoa(i))
			}
		}
		valueStart = guardYamlValueStart(b, i, !(len(*closers) == 0))
	}
	return nil
}

func guardYamlFlow(text string) *string {
	if strings.Contains(text, "\n---") {
		return nil
	}
	var closers []byte
	var quote byte
	var block *int
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		line := rt.Trim(raw)
		if line == "" {
			continue
		}
		indent := 0
		for indent < len(raw) && raw[indent] == 32 {
			indent++
		}
		if block != nil {
			base := *block
			if indent > base {
				continue
			}
			block = nil
		}
		if found := guardYamlLine(line, ln, indent, &quote, &block, &closers); found != nil {
			return new(*found)
		}
	}
	if quote != 0 {
		return new("unterminated quoted scalar at line " + strconv.Itoa(ln))
	}
	if !(len(closers) == 0) {
		return new("unterminated flow collection at line " + strconv.Itoa(ln))
	}
	return nil
}

func guardYamlData(rel, text string, catalog []GuardRule, out *[]SlopFinding) {
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		if strings.HasPrefix(raw, "\t") {
			*out = append(*out, guardFinding(catalog, "ai085", rel, ln, "YAML indentation cannot start with tabs."))
			break
		}
	}
	if len(*out) == 0 {
		if found := guardYamlFlow(text); found != nil {
			*out = append(*out, guardFinding(catalog, "ai085", rel, 1, "Invalid YAML syntax: "+*found+"."))
		}
	}
}

func guardConfigData(rel string, ext, text string, catalog []GuardRule) []SlopFinding {
	var out []SlopFinding
	if ext == "json" && !isJsoncPath(rel) {
		var doc jsonx.Value
		subject := rt.Try(jsonx.Parse(text))
		if subject.Err != nil {
			errValue := subject.Err.(jsonx.Bad)
			return []SlopFinding{guardFinding(catalog, "ai085", rel, 1, "Invalid JSON syntax: "+guardJSONError(text, errValue)+".")}
		}
		doc = subject.Value
		pending := guardPending(doc)
		if !(len(pending) == 0) {
			out = append(out, guardFinding(catalog, "ai084", rel, 1, "Manifest has unresolved pending inventory items: "+strings.Join(pending, ", ")+"."))
		}
	} else if ext == "toml" {
		if found := guardTomlError(text); found != nil {
			return []SlopFinding{guardFinding(catalog, "ai085", rel, 1, "Invalid TOML syntax: "+*found+".")}
		}
	} else if ext == "yaml" || ext == "yml" {
		guardYamlData(rel, text, catalog, &out)
	}
	parts := rt.Split(rt.Replace(rel, "\\", "/"), "/")
	name := rt.AsciiLower(parts[len(parts)-1])
	if !strings.Contains(name, ".example.") && !strings.Contains(name, ".sample.") && !strings.Contains(name, "template") {
		placeholder := compileRule(`(?i)['"]\s*(?:CHANGEME|TODO_REPLACE|YOUR_API_KEY_HERE|INSERT_SECRET_HERE|REPLACE_ME)\s*['"]`)
		ln := 0
		for _, raw := range rt.Lines(text) {
			ln++
			if findRule(placeholder, raw, 0) != nil {
				out = append(out, guardFinding(catalog, "ai086", rel, ln, "Placeholder secret/config token left in live config."))
			}
		}
	}
	return out
}

func guardGodotRoot(h *Host, root, rel string) *string {
	top, err := realPath(h, root)
	if err != nil {
		return nil
	}
	current, err := realPath(h, nativeJoin(root, rel))
	if err != nil {
		return nil
	}
	for current != top {
		dir, err := rt.ParentPathIn(rt.HostFlavor(), current)
		if err != nil {
			break
		}
		ok := dir == current
		if !ok {
			v, _ := inside(h, dir, top)
			ok = !v
		}
		if ok {
			break
		}
		if fileExists(h, nativeJoin(dir, "project.godot")) {
			return new(dir)
		}
		current = dir
	}
	return nil
}

func guardResources(h *Host, root string, rel, text string, catalog []GuardRule) []SlopFinding {
	found := guardGodotRoot(h, root, rel)
	if found == nil {
		return []SlopFinding{}
	}
	extRes := compileRule(`^\[ext_resource\b[^\]]*\bpath="res://([^"]+)"`)
	var out []SlopFinding
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		found2 := findRule(extRes, rt.Trim(raw), 0)
		if found2 == nil {
			continue
		}
		resource := found2.Groups[1]
		candidate := nativeJoin(*found, percentUnquote(resource))
		v, _ := inside(h, candidate, *found)
		ok := !v
		if !ok {
			v2, _ := h.Fs.Exists(candidate)
			ok = !v2
		}
		if ok {
			out = append(out, guardFinding(catalog, "ai097", rel, ln, "Missing or escaped Godot resource `res://"+resource+"`."))
		}
	}
	return out
}

func guardGdTick(raw string, gdDef Pattern, tick **int) {
	if found := findRule(gdDef, raw, 0); found != nil {
		*tick = new(len(found.Groups[1]))
	} else if found2 := *tick; found2 != nil && !(rt.Trim(raw) == "") && !strings.HasPrefix(rt.Trim(raw), "#") {
		i := 0
		for i < len(raw) && (raw[i] == 32 || raw[i] == 9) {
			i++
		}
		if i <= *found2 {
			*tick = nil
		}
	}
}

func guardCsTick(raw string, csDef Pattern, update *bool, depth *int32) {
	if findRule(csDef, raw, 0) != nil {
		*update = true
	}
	if *update {
		for c := range rt.Chars(raw) {
			if c == 123 {
				*depth++
			}
			if c == 125 {
				*depth--
			}
		}
		if *depth <= 0 && strings.Contains(raw, "}") {
			*update = false
			*depth = 0
		}
	}
}

func guardGameSource(rel string, ext, text string, catalog []GuardRule) []SlopFinding {
	gdDef := compileRule(`^(\s*)func\s+_(?:process|physics_process)\s*\(`)
	gdEmpty := compileRule(`^\s*func\s+_(?:process|physics_process)\s*\([^)]*\)\s*(?:->\s*\w+\s*)?:\s*pass\s*(?:#.*)?$`)
	gdHot := compileRule(`(?:\bResourceLoader\.load\s*\(|\bload\s*\(\s*['"]res://|\bget_nodes_in_group\s*\()`)
	csDef := compileRule(`\bvoid\s+Update\s*\(\s*\)`)
	csEmpty := compileRule(`\bvoid\s+Update\s*\(\s*\)\s*\{\s*\}`)
	suppress := compileRule(`(?:@warning_ignore\s*\(|#\s*pragma\s+warning\s*\(\s*disable|#\s*pragma\s+warning\s+disable\b|//\s*ReSharper\s+disable\b)`)
	cast := compileRule("\\bconst_cast\\s*<")
	var tick *int
	update := false
	var depth int32
	var out []SlopFinding
	ln := 0
	for _, raw := range rt.Lines(text) {
		ln++
		if ext == "gd" {
			guardGdTick(raw, gdDef, &tick)
			if findRule(gdEmpty, raw, 0) != nil {
				out = append(out, guardFinding(catalog, "ai096", rel, ln, "Empty GDScript `_process`/`_physics_process` stub."))
			} else if tick != nil && findRule(gdHot, raw, 0) != nil {
				out = append(out, guardFinding(catalog, "ai098", rel, ln, "Per-frame resource load or group scan inside `_process`."))
			}
		} else if ext == "cs" {
			guardCsTick(raw, csDef, &update, &depth)
			if findRule(csEmpty, raw, 0) != nil {
				out = append(out, guardFinding(catalog, "ai096", rel, ln, "Empty C# `Update()` lifecycle stub."))
			} else if update && strings.Contains(raw, "FindObjectOfType") {
				out = append(out, guardFinding(catalog, "ai098", rel, ln, "Per-frame `FindObjectOfType` scan inside `Update()`."))
			}
		}
		if findRule(suppress, raw, 0) != nil {
			out = append(out, guardFinding(catalog, "ai095", rel, ln, "Engine/compiler warning suppression directive."))
		}
		if ext != "cs" && ext != "gd" && findRule(cast, raw, 0) != nil {
			out = append(out, guardFinding(catalog, "ai032", rel, ln, "Unsafe `const_cast` in C/C++ production source."))
		}
	}
	return out
}

func guardConfig(h *Host, root string, rel, text string, catalog []GuardRule) []SlopFinding {
	if isTestPath(rel) {
		return []SlopFinding{}
	}
	parts := rt.Split(rt.Replace(rel, "\\", "/"), "/")
	name := rt.AsciiLower(parts[len(parts)-1])
	segments := rt.Split(name, ".")
	if len(segments) == 1 || len(segments) == 2 && segments[0] == "" {
		return []SlopFinding{}
	}
	ext := segments[len(segments)-1]
	switch ext {
	case "toml", "json", "yaml", "yml":
		return guardConfigData(rel, ext, text, catalog)
	case "tscn", "tres":
		return guardResources(h, root, rel, text, catalog)
	case "gd", "cs", "cpp", "cc", "cxx", "c", "h", "hpp":
		return guardGameSource(rel, ext, text, catalog)
	default:
		return []SlopFinding{}
	}
}
