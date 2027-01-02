package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type IntelSymbol struct {
	Name      string
	Kind      string
	Line      int
	Signature string
}

type CodeExcerpt struct {
	Excerpt string `json:"excerpt,required"`
	Line    int    `json:"line,required"`
	Symbol  string `json:"symbol,required"`
}

func intelLang(path string) string {
	parts := rt.Split(rt.Replace(rt.AsciiLower(path), "\\", "/"), "/")
	base, _ := rt.Pop(&parts)
	if base == "makefile" || base == "justfile" || base == "dockerfile" {
		return base
	}
	if !strings.Contains(base, ".") {
		return "text"
	}
	extensions := rt.Split(base, ".")
	v, _ := rt.Pop(&extensions)
	switch v {
	case "py", "pyi":
		return "python"
	case "ts", "tsx", "mts", "cts":
		return "typescript"
	case "js", "jsx", "mjs", "cjs":
		return "javascript"
	case "rs":
		return "rust"
	case "blood":
		return "blood"
	case "go":
		return "go"
	case "cs":
		return "csharp"
	case "java":
		return "java"
	case "cpp", "cc", "cxx", "hpp", "hh":
		return "cpp"
	case "c", "h":
		return "c"
	case "md", "mdx":
		return "markdown"
	case "json":
		return "json"
	case "toml":
		return "toml"
	case "yaml", "yml":
		return "yaml"
	case "sh", "bash":
		return "shell"
	case "ps1":
		return "powershell"
	case "html":
		return "html"
	case "css":
		return "css"
	case "sql":
		return "sql"
	default:
		return "text"
	}
}

func safeExcerpt(text string) *string {
	lower := rt.AsciiLower(text)
	for _, marker := range []string{"password", "secret", "api_key", "private_key", "-----begin", "bearer "} {
		if strings.Contains(lower, marker) {
			return nil
		}
	}
	clean := rt.Trim(text)
	if len(clean) <= 240 {
		return new(clean)
	}
	end := 236
	for clean[end] >= 128 && clean[end] < 192 {
		end--
	}
	return new(rt.Trim(clean[:end]) + "\n...")
}

func capSignature(text string, limit int) string {
	var output strings.Builder
	space := false
	count := 0
	prefixValue := 0
	for c := range rt.Chars(rt.Trim(text)) {
		if c == 32 || c >= 9 && c <= 13 {
			space = true
			continue
		}
		if space {
			output.WriteString(" ")
			space = false
			count++
		}
		if count == limit-3 {
			prefixValue = len(output.String())
		}
		output.WriteRune(rune(c))
		count++
		if count == limit-3 {
			prefixValue = len(output.String())
		}
		if count > limit {
			return rt.Trim(output.String()[:prefixValue]) + "..."
		}
	}
	return output.String()
}

func symbolRule(key string) Pattern {
	var v string
	switch key {
	case "js_func":
		v = `^\s*(?:export\s+(?:default\s+)?)?(?:async\s+)?function\s*\*?\s+([A-Za-z_$][\w$]*)\s*(?:<[^>{]*>)?\s*\([^)]*\)`
	case "js_class":
		v = `^\s*(?:export\s+(?:default\s+)?)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`
	case "js_iface":
		v = `^\s*(?:export\s+)?interface\s+([A-Za-z_$][\w$]*)`
	case "js_type":
		v = `^\s*(?:export\s+)?type\s+([A-Za-z_$][\w$]*)\s*(?:<[^>]*>)?\s*=`
	case "js_enum":
		v = `^\s*(?:export\s+)?(?:const\s+)?enum\s+([A-Za-z_$][\w$]*)`
	case "js_arrow":
		v = `^\s*(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]{1,60})?=\s*(?:async\s*)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*=>`
	case "rs_fn":
		v = `^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(?:unsafe\s+)?(?:const\s+)?(?:extern\s+\u{22}[^\u{22}]*\u{22}\s+)?fn\s+([A-Za-z_]\w*)`
	case "rs_struct":
		v = `^\s*(?:pub(?:\([^)]*\))?\s+)?struct\s+([A-Za-z_]\w*)`
	case "rs_enum":
		v = `^\s*(?:pub(?:\([^)]*\))?\s+)?enum\s+([A-Za-z_]\w*)`
	case "rs_trait":
		v = `^\s*(?:pub(?:\([^)]*\))?\s+)?(?:unsafe\s+)?trait\s+([A-Za-z_]\w*)`
	case "rs_impl":
		v = `^\s*(?:unsafe\s+)?impl(?:<[^>]*>)?\s+([A-Za-z_][\w:<>,\s]*?)(?:\s+where\b|\s*\{|$)`
	case "rs_type":
		v = `^\s*(?:pub(?:\([^)]*\))?\s+)?type\s+([A-Za-z_]\w*)\b`
	case "go_func":
		v = `^func\s+(?:\(([^)]*)\)\s+)?([A-Za-z_]\w*)\s*\(`
	case "go_type":
		v = `^type\s+([A-Za-z_]\w*)\s+(struct|interface|\S+)`
	case "clan_type":
		v = `^\s*(?:(?:public|private|protected|internal|static|final|abstract|sealed|partial|readonly|export)\s+)*(class|struct|interface|enum|record)\s+([A-Za-z_]\w*)`
	case "clan_func":
		v = `^\s*(?:(?:public|private|protected|internal|static|virtual|override|async|inline|extern|constexpr|const|final|synchronized|abstract|native|unsafe)\s+)*(?:[\w:<>\[\],*&~]+\s+)+([A-Za-z_~]\w*)\s*\([^;{}]*\)\s*(?:const\s*)?(?:noexcept\s*)?(?:override\s*)?(?:throws\s+[\w.,\s]+)?(?:\{|=>|$)`
	case "md_fence":
		v = "^\\s*(`{3,}|~{3,})"
	case "md_heading":
		v = `^(#{1,2})\s+(.+?)\s*#*\s*$`
	case "py_class":
		v = `^\s*class\s+([A-Za-z_]\w*)\s*(?:\(([^)]*)\))?\s*:`
	case "py_def":
		v = `^\s*(async\s+)?def\s+([A-Za-z_]\w*)\s*\(([^)]*)\)\s*(?:->\s*([^:#]+?))?\s*:`
	default:
		if !false {
			panic("assert failed: !false")
		}
		v = ""
	}
	return compileRule(v)
}

func pythonSkip(raw, clean string, triple *string) bool {
	if !(*triple == "") {
		if len(rt.Split(raw, *triple))%2 == 0 {
			*triple = ""
		}
		return true
	}
	if clean == "" || strings.HasPrefix(clean, "#") || strings.HasPrefix(clean, "@") {
		return true
	}
	if strings.HasPrefix(clean, `"""`) || strings.HasPrefix(clean, "'''") {
		if len(rt.Split(raw, clean[:3]))%2 == 0 {
			*triple = clean[:3]
		}
		return true
	}
	return false
}

func pythonIndent(raw string) int {
	indent := 0
	for c := range rt.Chars(raw) {
		if c == 32 {
			indent++
		} else if c == 9 {
			indent += 4
		} else {
			break
		}
	}
	return indent
}

func pythonDef(defRule Pattern, clean, parent string, line int, out *[]IntelSymbol) {
	found := findRule(defRule, clean, 0)
	if found == nil {
		return
	}
	name := parent + found.Groups[2]
	var kind string
	if parent == "" {
		kind = "function"
	} else {
		kind = "method"
	}
	var prefixValue string
	if found.Groups[1] == "" {
		prefixValue = "def"
	} else {
		prefixValue = "async def"
	}
	args := rt.Trim(found.Groups[3])
	sig := prefixValue + " " + name + "(" + args + ")"
	if !(found.Groups[4] == "") {
		sig += (" -> " + rt.Trim(found.Groups[4]))
	}
	*out = append(*out, IntelSymbol{Name: name, Kind: kind, Line: line, Signature: capSignature(sig, 120)})
}

func pythonSymbols(text string) []IntelSymbol {
	var classes []string
	var levels []int
	var out []IntelSymbol
	classRule := symbolRule("py_class")
	defRule := symbolRule("py_def")
	triple := ""
	line := 0
	for _, raw := range rt.Split(text, "\n") {
		line++
		clean := rt.Trim(raw)
		if pythonSkip(raw, clean, &triple) {
			continue
		}
		indent := pythonIndent(raw)
		for !(len(levels) == 0) && levels[len(levels)-1] >= indent {
			_, _ = rt.Pop(&classes)
			_, _ = rt.Pop(&levels)
		}
		var parent string
		if len(classes) == 0 {
			parent = ""
		} else {
			parent = classes[len(classes)-1] + "."
		}
		if strings.HasPrefix(clean, "class") {
			found := findRule(classRule, clean, 0)
			if found == nil {
				continue
			}
			name := parent + found.Groups[1]
			bases := rt.Trim(found.Groups[2])
			var sig string
			if bases == "" {
				sig = "class " + name
			} else {
				sig = "class " + name + "(" + bases + ")"
			}
			levels = append(levels, indent)
			classes = append(classes, name)
			out = append(out, IntelSymbol{Name: name, Kind: "class", Line: line, Signature: capSignature(sig, 120)})
		} else if strings.HasPrefix(clean, "async") || strings.HasPrefix(clean, "def") {
			pythonDef(defRule, clean, parent, line, &out)
		}
	}
	return out
}

// Reject lines missing a mandatory literal before running an anchored pattern.
func symbolCandidate(key, line string) bool {
	switch key {
	case "js_func":
		return strings.Contains(line, "function")
	case "js_class":
		return strings.Contains(line, "class")
	case "js_iface":
		return strings.Contains(line, "interface")
	case "js_type", "rs_type", "go_type":
		return strings.Contains(line, "type")
	case "js_enum", "rs_enum":
		return strings.Contains(line, "enum")
	case "js_arrow":
		return strings.Contains(line, "=>")
	case "rs_fn":
		return strings.Contains(line, "fn")
	case "rs_struct":
		return strings.Contains(line, "struct")
	case "rs_trait":
		return strings.Contains(line, "trait")
	case "rs_impl":
		return strings.Contains(line, "impl")
	case "go_func":
		return strings.HasPrefix(line, "func")
	case "clan_func":
		return strings.Contains(line, "(")
	case "clan_type":
		return strings.Contains(line, "class") || strings.Contains(line, "struct") || strings.Contains(line, "interface") || strings.Contains(line, "record") || strings.Contains(line, "enum")
	case "md_fence":
		return strings.HasPrefix(line, "~~~") || strings.HasPrefix(line, "```")
	case "md_heading":
		return strings.HasPrefix(line, "#")
	default:
		return true
	}
}

// Both maps use the same declaration boundary. Ignore the initializer of a
// constant when recording signatures so workspace queries never expose it.
func bloodDeclaration(clean string) *rt.Tuple2[string, string] {
	if !strings.HasPrefix(clean, "pub") && !strings.HasPrefix(clean, "priv") && !strings.HasPrefix(clean, "fn") && !strings.HasPrefix(clean, "struct") && !strings.HasPrefix(clean, "enum") && !strings.HasPrefix(clean, "const") && !strings.HasPrefix(clean, "type") && !strings.HasPrefix(clean, "service") && !strings.HasPrefix(clean, "linear") && !strings.HasPrefix(clean, "extern") {
		return nil
	}
	words := rt.Fields(clean)
	i := 0
	if words[i] == "pub" || words[i] == "priv" {
		i++
	}
	if i < len(words) && (words[i] == "linear" || words[i] == "extern") {
		i++
	}
	if i+1 >= len(words) {
		return nil
	}
	var kind string
	subject := words[i]
	switch subject {
	case "fn":
		kind = "function"
	case "struct", "enum", "const", "type", "service":
		kind = words[i]
	default:
		return nil
	}
	raw := words[i+1]
	var start int
	if strings.HasPrefix(raw, "r#") {
		start = 2
	} else {
		start = 0
	}
	end := start
	for end < len(raw) && tokenIdent(raw[end]) {
		end++
	}
	if end == start || raw[start] >= 48 && raw[start] <= 57 {
		return nil
	}
	return new(rt.Tuple2[string, string]{A: kind, B: raw[start:end]})
}

// Only visit lines with actual source tokens. Multiline strings and block
// comments often contain example declarations in test and template files.
func bloodSymbols(text string) []IntelSymbol {
	lines := rt.Split(text, "\n")
	tokens := cqTokens(text, ".blood")
	var out []IntelSymbol
	last := 0
	for _, line := range tokens.Lines {
		if line == last {
			continue
		}
		last = line
		clean := rt.Trim(lines[line-1])
		found := bloodDeclaration(clean)
		if found == nil {
			continue
		}
		var sig string
		if found.A == "const" {
			sig = rt.Trim(rt.Split(clean, "=")[0])
		} else {
			sig = rt.Trim(rt.Split(clean, "{")[0])
		}
		out = append(out, IntelSymbol{Name: found.B, Kind: found.A, Line: line, Signature: capSignature(sig, 120)})
	}
	return out
}

func symbolHit(key string, hit Hit, clean, source string, line int, lang string, fence *string, out *[]IntelSymbol) {
	name := hit.Groups[1]
	sig := rt.Trim(rt.Split(clean, "{")[0])
	var kind string
	switch key {
	case "md_fence":
		if *fence == "" {
			*fence = name
		} else if strings.HasPrefix(name, *fence) {
			*fence = ""
		}
		return
	case "md_heading":
		sig = name + " " + rt.Trim(hit.Groups[2])
		name = capSignature(hit.Groups[2], 80)
		kind = "heading"
	case "go_func":
		method := rt.Trim(rt.Split(source, "(")[0]) == "func"
		name = hit.Groups[2]
		if method {
			kind = "method"
		} else {
			kind = "function"
		}
	case "go_type":
		subject := hit.Groups[2]
		switch subject {
		case "struct":
			kind = "struct"
		case "interface":
			kind = "interface"
		default:
			kind = "type"
		}
	case "clan_type":
		name = hit.Groups[2]
		kind = hit.Groups[1]
	case "clan_func":
		controlValue := []string{"if", "for", "while", "switch", "catch", "return", "else", "sizeof", "typeof", "delete", "new", "throw", "case", "do", "using", "lock", "fixed"}
		if slices.Contains(controlValue, rt.AsciiLower(name)) {
			return
		}
		sig = rt.Trim(rt.Split(sig, "=>")[0])
		kind = "function"
	case "js_type", "rs_type":
		kind = "type"
	case "js_class":
		kind = "class"
	case "js_iface":
		kind = "interface"
	case "js_enum", "rs_enum":
		kind = "enum"
	case "rs_struct":
		kind = "struct"
	case "rs_trait":
		kind = "trait"
	case "rs_impl":
		name = capSignature(name, len(name)+4)
		kind = "impl"
	default:
		kind = "function"
	}
	if lang == "rust" {
		for strings.HasSuffix(sig, ";") {
			sig = rt.Trim(sig[:len(sig)-1])
		}
	}
	*out = append(*out, IntelSymbol{Name: name, Kind: kind, Line: line, Signature: capSignature(sig, 120)})
}

func intelSymbols(path, text string) []IntelSymbol {
	lang := intelLang(path)
	var keys []string
	switch lang {
	case "python":
		return pythonSymbols(text)
	case "blood":
		return bloodSymbols(text)
	case "javascript", "typescript":
		keys = []string{"js_func", "js_class", "js_iface", "js_type", "js_enum", "js_arrow"}
	case "rust":
		keys = []string{"rs_fn", "rs_struct", "rs_enum", "rs_trait", "rs_impl", "rs_type"}
	case "go":
		keys = []string{"go_func", "go_type"}
	case "csharp", "java", "cpp", "c":
		keys = []string{"clan_type", "clan_func"}
	case "markdown":
		keys = []string{"md_fence", "md_heading"}
	default:
		return []IntelSymbol{}
	}
	var rules rt.Map[string, Pattern]
	for _, key := range keys {
		rules.Insert(key, symbolRule(key))
	}
	var out []IntelSymbol
	line := 0
	fence := ""
	for _, raw := range rt.Split(text, "\n") {
		line++
		clean := rt.Trim(raw)
		if clean == "" || strings.HasPrefix(clean, "//") || strings.HasPrefix(clean, "/*") || strings.HasPrefix(clean, "*") {
			continue
		}
		var source string
		if strings.HasSuffix(raw, "\r") {
			source = raw[:len(raw)-1]
		} else {
			source = raw
		}
		for _, key2 := range keys {
			if key2 == "md_heading" && !(fence == "") {
				break
			}
			if !symbolCandidate(key2, clean) {
				continue
			}
			found := rules.Lookup(key2)
			if found == nil {
				continue
			}
			found2 := findRule(*found, source, 0)
			if found2 == nil {
				continue
			}
			symbolHit(key2, *found2, clean, source, line, lang, &fence, &out)
			break
		}
	}
	return out
}

func codeExcerpts(path string, text, task string) []CodeExcerpt {
	symbols := intelSymbols(path, text)
	lower := rt.AsciiLower(task)
	var out []CodeExcerpt
	for _, priority := range []bool{true, false} {
		for _, item := range symbols {
			if strings.Contains(lower, rt.AsciiLower(item.Name)) != priority {
				continue
			}
			sig := rt.Trim(rt.Split(item.Signature, "{")[0])
			if sig == "" || strings.Contains(sig, "\"") || strings.Contains(sig, "'") {
				continue
			}
			found := safeExcerpt(sig)
			if found == nil {
				continue
			}
			out = append(out, CodeExcerpt{Excerpt: *found, Line: item.Line, Symbol: item.Name})
			if len(out) == 2 {
				return out
			}
		}
	}
	return out
}
