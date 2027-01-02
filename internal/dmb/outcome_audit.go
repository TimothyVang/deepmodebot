package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type OutcomeWorkspace struct {
	Windows bool
	Root    string
	Rules   rt.Map[string, Pattern]
}

func outcomeAuditRules() rt.Map[string, Pattern] {
	var rules rt.Map[string, Pattern]
	rules.Insert("url", compileRule("(?i)^[a-z][a-z0-9+.-]*://"))
	rules.Insert("env", compileRule(`(?i)^(?:\$\{?(?:HOME|TEMP|TMP|TMPDIR|USERPROFILE|APPDATA)\b|\$env:|%\w+%)`))
	rules.Insert("root", compileRule("(?i)^/(?:[a-z](?:/|$)|tmp|home|users|mnt|etc|var|usr|opt|root|private|proc)\\b"))
	rules.Insert("drive", compileRule("(?i)^[a-z]:[/\\\\]"))
	rules.Insert("msys", compileRule("(?i)^/([a-z])(?:/|$)(.*)$"))
	rules.Insert("selector", compileRule(`[^:/\\](?::(?:raw|conflicts|img|-?\d[\d,+\-]*))+$`))
	rules.Insert("query", compileRule("\\?.*$"))
	rules.Insert("edit", compileRule(`^\[(.+?)#[0-9A-Fa-f]{4}\]$|^MV\s+(.+)$`))
	rules.Insert("doc", compileRule(`<<-?\s*(?:'(\w+)'|"(\w+)"|(\w+))`))
	rules.Insert("redirect", compileRule(">(?:[^&]|$)"))
	rules.Insert("quote", compileRule(`"(?:\\[\s\S]|[^"\\])*"|'[^']*'`))
	rules.Insert("code", compileRule("[\\s()'\";,]"))
	rules.Insert("word", compileRule("[^\\s;&|()<>=,'\"`]+"))
	rules.Insert("mktemp", compileRule("\\bmktemp\\b([^;&|)\\n`]*)"))
	rules.Insert("local", compileRule(`(?:^|\s)(?:-p|--tmpdir)(?:[\s=]|$)|(?:^|\s)[^\s-]\S*/`))
	rules.Insert("tmpdir", compileRule("\\bTMPDIR="))
	rules.Insert("break", compileRule(`\r\n|[\n\r\u{b}\u{c}\u{1c}\u{1d}\u{1e}\u{85}\u{2028}\u{2029}]`))
	return rules
}

func outcomeWindowsDrive(path string) (string, string) {
	if strings.HasPrefix(path, "//") {
		var start int
		if strings.HasPrefix(httpCatalogLower(path), "//?/unc/") {
			start = 8
		} else {
			start = 2
		}
		seen := false
		end := len(path)
		for i := start; i < end; i++ {
			if path[i] != 47 {
				continue
			}
			if seen {
				return path[:i], path[i:]
			}
			seen = true
		}
		return path, ""
	}
	if len(path) >= 2 && path[1] == 58 {
		return path[:2], path[2:]
	}
	return "", path
}

func outcomeJoinWindows(w OutcomeWorkspace, token, cwd string) string {
	converted := token
	for _, hit := range captures(w.Rules, "msys", token) {
		converted = hit.Groups[1] + ":/" + hit.Groups[2]
	}
	path := httpCatalogLower(rt.Replace(converted, "\\", "/"))
	drive, rest := outcomeWindowsDrive(path)
	current, _ := outcomeWindowsDrive(cwd)
	if drive == "" && strings.HasPrefix(rest, "/") {
		return current + rest
	}
	if strings.HasPrefix(rest, "/") || cwd == "" || !(drive == "") && drive != current {
		return path
	}
	return cwd + "/" + rest
}

func outcomeComponents(rest, sep string) []string {
	var parts []string
	for _, part := range rt.Split(rest, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			if !(len(parts) == 0) && parts[len(parts)-1] != ".." {
				_, _ = rt.Pop(&parts)
				continue
			}
			if !(sep == "") {
				continue
			}
		}
		parts = append(parts, part)
	}
	return parts
}

func outcomeResolve(w OutcomeWorkspace, token, cwd string) string {
	var path string
	if w.Windows {
		path = outcomeJoinWindows(w, token, cwd)
	} else if strings.HasPrefix(token, "/") || cwd == "" {
		path = token
	} else if strings.HasSuffix(cwd, "/") {
		path = cwd + token
	} else {
		path = cwd + "/" + token
	}
	var drive string
	var rest string
	if w.Windows {
		drive, rest = outcomeWindowsDrive(path)
	} else {
		drive, rest = "", path
	}
	var sep string
	if !w.Windows && strings.HasPrefix(rest, "//") && !strings.HasPrefix(rest, "///") {
		sep = "//"
	} else if strings.HasPrefix(rest, "/") {
		sep = "/"
	} else {
		sep = ""
	}
	parts := outcomeComponents(rest, sep)
	if drive == "" && sep == "" && len(parts) == 0 {
		return "."
	}
	return drive + sep + strings.Join(parts, "/")
}

func outcomeInside(w OutcomeWorkspace, path string) bool {
	return path == w.Root || strings.HasPrefix(path, gapTrimEnd(w.Root, "/")+"/")
}

func outcomeEscapes(w OutcomeWorkspace, raw, cwd string, field bool) bool {
	unquoted := mdTrim(rt.Trim(raw), "'\"`")
	start := 0
	for start < len(unquoted) && unquoted[start] == 33 {
		start++
	}
	token := unquoted[start:]
	devices := []string{"/dev/null", "/dev/stdout", "/dev/stderr", "nul"}
	if token == "" || matches(w.Rules, "url", token) || slices.Contains(devices, httpCatalogLower(token)) {
		return false
	}
	if strings.HasPrefix(token, "~") || matches(w.Rules, "env", token) {
		return true
	}
	if !field && strings.HasPrefix(token, "/") && !matches(w.Rules, "root", token) {
		return false
	}
	if !field && !strings.HasPrefix(token, "/") && !matches(w.Rules, "drive", token) {
		normalized := rt.Replace(token, "\\", "/")
		if !slices.Contains(rt.Split(normalized, "/"), "..") {
			return strings.Contains(normalized, "/") && !outcomeInside(w, cwd)
		}
	}
	return !outcomeInside(w, outcomeResolve(w, token, cwd))
}

func outcomeVisible(w OutcomeWorkspace, text string) string {
	var kept []string
	skip := ""
	normalized := replaceMatches(w.Rules, "break", text, "\n")
	lines := rt.Split(normalized, "\n")
	for i := range len(lines) {
		line := lines[i]
		if i+1 == len(lines) && line == "" {
			break
		}
		if !(skip == "") {
			if rt.Trim(line) == skip {
				skip = ""
			}
			continue
		}
		kept = append(kept, line)
		docs := captures(w.Rules, "doc", line)
		if !(len(docs) == 0) && matches(w.Rules, "redirect", replaceMatches(w.Rules, "doc", line, "")) {
			for n := 1; n < 4; n++ {
				if !(docs[0].Groups[n] == "") {
					skip = docs[0].Groups[n]
					break
				}
			}
		}
	}
	return strings.Join(kept, "\n")
}

func outcomeWords(w OutcomeWorkspace, text string, shell bool) []rt.Tuple2[string, bool] {
	visible := outcomeVisible(w, text)
	var out []rt.Tuple2[string, bool]
	at := 0
	if shell {
		for _, hit := range captures(w.Rules, "quote", visible) {
			for _, word := range captures(w.Rules, "word", visible[at:hit.Start]) {
				out = append(out, rt.Tuple2[string, bool]{A: word.Groups[0], B: false})
			}
			inner := visible[hit.Start+1 : hit.End-1]
			code := matches(w.Rules, "code", rt.Trim(inner))
			for _, word2 := range captures(w.Rules, "word", inner) {
				out = append(out, rt.Tuple2[string, bool]{A: word2.Groups[0], B: code})
			}
			at = hit.End
		}
	}
	for _, word := range captures(w.Rules, "word", visible[at:]) {
		out = append(out, rt.Tuple2[string, bool]{A: word.Groups[0], B: false})
	}
	return out
}

func outcomeTempHits(w OutcomeWorkspace, text string, hits *[]string) {
	for _, call := range captures(w.Rules, "mktemp", text) {
		options := call.Groups[1]
		if !matches(w.Rules, "local", options) && !matches(w.Rules, "tmpdir", text[:call.Start]) {
			*hits = append(*hits, "mktemp"+rt.TrimEnd(options)+" (system temp)")
		}
	}
}

func outcomeScanText(h *Host, w OutcomeWorkspace, cwd, text string, shell bool, hits *[]string) {
	if shell {
		outcomeTempHits(w, text, hits)
	}
	here := cwd
	words := outcomeWords(w, text, shell)
	i := 0
	for i < len(words) {
		pair := words[i]
		word, code := pair.A, pair.B
		i++
		relative := !strings.HasPrefix(word, "/") && !strings.HasPrefix(word, "~") && !matches(w.Rules, "drive", word) && !matches(w.Rules, "env", word)
		if !(code && relative) && outcomeEscapes(w, word, here, false) {
			*hits = append(*hits, word)
		}
		if !code && (word == "cd" || word == "pushd") && i < len(words) {
			pair2 := words[i]
			target, _ := pair2.A, pair2.B
			if target == "-" {
				continue
			}
			i++
			if outcomeEscapes(w, target, here, false) {
				*hits = append(*hits, target)
			}
			here = outcomeResolve(w, expandHome(h, target), here)
		}
	}
}

func outcomePathToken(w OutcomeWorkspace, part string) string {
	for _, hit := range captures(w.Rules, "query", part) {
		return part[:hit.Start]
	}
	for _, hit2 := range captures(w.Rules, "selector", part) {
		end := hit2.Start + rt.DecodeChar(part, hit2.Start).Len
		return part[:end]
	}
	return part
}

func outcomePathHits(w OutcomeWorkspace, args jsonx.Value, hits *[]string) {
	for _, field := range []string{"path", "paths", "file", "files", "cwd", "dir", "directory", "output", "destination", "source", "target"} {
		values := visualStrings(args, field)
		v, _ := args.Get(field)
		if found := v.AsString(); found != nil {
			values = append(values, *found)
		}
		for _, value := range values {
			for _, raw := range rt.Split(value, ";") {
				part := rt.Trim(raw)
				if outcomeEscapes(w, outcomePathToken(w, part), w.Root, true) {
					*hits = append(*hits, part)
				}
			}
		}
	}
}

func outcomeCallHits(h *Host, w OutcomeWorkspace, args jsonx.Value) []string {
	var hits []string
	outcomePathHits(w, args, &hits)
	for _, line := range rt.Split(boardDisplay(args, "input", ""), "\n") {
		for _, hit := range captures(w.Rules, "edit", line) {
			var path string
			if hit.Groups[1] == "" {
				path = hit.Groups[2]
			} else {
				path = hit.Groups[1]
			}
			if outcomeEscapes(w, path, w.Root, true) {
				hits = append(hits, path)
			}
		}
	}
	cwd := w.Root
	v, _ := args.Get("cwd")
	if found := v.AsString(); found != nil {
		cwd = outcomeResolve(w, *found, w.Root)
	}
	for _, key := range []string{"command", "code"} {
		v2, _ := args.Get(key)
		if found2 := v2.AsString(); found2 != nil {
			outcomeScanText(h, w, cwd, *found2, key == "command", &hits)
		}
	}
	return hits
}

func outcomeOutsidePaths(h *Host, calls []jsonx.Value, folder string) []string {
	drive, _ := outcomeWindowsDrive(rt.Replace(folder, "\\", "/"))
	w := OutcomeWorkspace{Windows: !(drive == ""), Root: "", Rules: outcomeAuditRules()}
	w.Root = outcomeResolve(w, folder, "")
	var hits []string
	for _, call := range calls {
		v, _ := call.Get("args")
		paths := outcomeCallHits(h, w, v)
		if len(paths) == 0 {
			continue
		}
		helper := boardDisplay(call, "helper", "main")
		v2, _ := call.Get("name")
		name := outcomeDisplayScalar(v2)
		var seen rt.Set[string]
		for _, path := range paths {
			if seen.Has(path) {
				continue
			}
			seen.Insert(path)
			hits = append(hits, helper+" "+name+": "+path)
		}
	}
	return hits
}

func outcomeAuditPacket(h *Host, packet jsonx.Value) (jsonx.Value, error) {
	ok2 := !e2eFields(packet, []string{"calls", "folder"})
	if !ok2 {
		v, _ := packet.Get("calls")
		ok2 = !v.IsList()
	}
	if ok2 {
		return jsonx.Value{}, UsageError{Message: "invalid audit packet: expected calls array and folder string"}
	}
	v2, _ := packet.Get("folder")
	found := v2.AsString()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "invalid audit packet: expected folder string"}
	}
	folder := *found
	if folder == "" {
		return jsonx.Value{}, UsageError{Message: "expected a workspace path"}
	}
	return modelList(outcomeOutsidePaths(h, rulesRows(packet, "calls"), folder)), nil
}

func outcomeAudit(h *Host, args []string) (jsonx.Value, error) {
	if !(len(args) == 0) {
		return jsonx.Value{}, UsageError{Message: "expected an audit packet on stdin"}
	}
	packet, err := controlPacket(h)
	if err != nil {
		failure := err.(UsageError)
		return jsonx.Value{}, UsageError{Message: "invalid audit packet: " + failure.Message}
	}
	v, err := outcomeAuditPacket(h, packet)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
