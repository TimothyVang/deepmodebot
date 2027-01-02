package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type WorkerSlice struct {
	SchemaVersion int64    `json:"schema_version"`
	WorkerID      string   `json:"worker_id,required"`
	OwnedGlobs    []string `json:"owned_globs,required"`
	BuildOwner    bool     `json:"build_owner,required"`
	BaseHead      *string  `json:"base_head"`
	CreatedAt     string   `json:"created_at"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WorkerSlice) SetDefaults() {
	v.SchemaVersion = 1
}

func workerRelative(path string) bool {
	if path == "" || strings.Contains(path, "\x00") {
		return false
	}
	if len(path) >= 2 && rt.IsASCIIAlpha(path[0]) && path[1] == 58 {
		return false
	}
	for _, part := range rt.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

func workerTrimPath(raw string) string {
	path := rt.Replace(raw, "\\", "/")
	end := len(path)
	for end > 0 && path[end-1] == 47 {
		end--
	}
	return path[:end]
}

func workerGlobs(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, UsageError{Message: "owned_globs must be a non-empty list of repo-relative glob patterns"}
	}
	var globs []string
	for _, value := range raw {
		glob := workerTrimPath(rt.Trim(value))
		if !workerRelative(glob) {
			return nil, UsageError{Message: "owned_globs must contain only repo-relative glob patterns"}
		}
		globs = append(globs, glob)
	}
	return globs, nil
}

func workerOwns(relative string, globs []string) bool {
	windows := sys.Target() == sys.Windows
	var path string
	if windows {
		path = rt.AsciiLower(relative)
	} else {
		path = relative
	}
	for _, raw := range globs {
		var glob string
		if windows {
			glob = rt.AsciiLower(raw)
		} else {
			glob = raw
		}
		if strings.Contains(glob, "*") || strings.Contains(glob, "?") {
			if slopGlob(glob, path) {
				return true
			}
		} else if path == glob || strings.HasPrefix(path, glob+"/") {
			return true
		}
	}
	return false
}

func workerScratch(path string) bool {
	norm := rt.AsciiLower(rt.Replace(path, "\\", "/"))
	return norm == ".scratch" || strings.HasPrefix(norm, ".scratch/")
}

func workerProtected(path string) bool {
	norm := rt.AsciiLower(workerTrimPath(path))
	if strings.HasPrefix(norm, "./") {
		norm = norm[2:len(norm)]
	}
	for _, dir := range []string{"slices", "ui-gate", "spec-rubric", "code-quality", "f2p", "reward-guard", "sim"} {
		if norm == ".scratch/"+dir || strings.HasPrefix(norm, ".scratch/"+dir+"/") {
			return true
		}
	}
	paths := []string{".scratch/dmb-ci-cache.kv", ".scratch/deepmode-memory.db", ".scratch/deepmode-memory.db-wal", ".scratch/deepmode-memory.db-shm"}
	return slices.Contains(paths, norm)
}

func workerSlicePath(root, worker string) (string, error) {
	if findRule(compileRule("^[A-Za-z0-9._-]+$"), worker, 0) == nil {
		return "", UsageError{Message: "worker ID must match ^[A-Za-z0-9._-]+$"}
	}
	return nativeJoin(root, ".scratch/slices/"+worker+".json"), nil
}

func workerLoad(h *Host, root, worker string) (*WorkerSlice, error) {
	path, err := workerSlicePath(root, worker)
	if err != nil {
		return nil, err
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, UsageError{Message: "cannot read " + path + ": " + gateMapError(failure2.Kind)}
		}
		return nil, UsageError{Message: "cannot read " + path + ": stream did not contain valid UTF-8"}
	}
	bad := "invalid slice manifest: " + path
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return nil, UsageError{Message: bad}
	}
	v, _ := doc.Get("build_owner")
	found := v.AsBool()
	if found == nil {
		return nil, UsageError{Message: bad}
	}
	owner := *found
	v2, _ := doc.Get("schema_version")
	ok4 := !rt.Equal(v2.AsInt64(), new(int64(1))) || wsStateText(doc, "worker_id") != worker
	if !ok4 {
		v3, _ := doc.Get("owned_globs")
		ok4 = !v3.IsList()
	}
	if ok4 {
		return nil, UsageError{Message: bad}
	}
	base, _ := doc.Get("base_head")
	head := base.AsString()
	if !base.IsNull() && findRule(compileRule("^(?:[0-9a-f]{40}|[0-9a-f]{64})$"), rt.Or(head, ""), 0) == nil {
		return nil, UsageError{Message: "invalid base_head in " + path}
	}
	var globs []string
	for _, item := range rulesRows(doc, "owned_globs") {
		found2 := item.AsString()
		if found2 == nil {
			return nil, UsageError{Message: "owned_globs must contain only strings"}
		}
		globs = append(globs, *found2)
	}
	v4, err := workerGlobs(globs)
	if err != nil {
		return nil, err
	}
	return new(WorkerSlice{
		WorkerID:      worker,
		OwnedGlobs:    v4,
		BuildOwner:    owner,
		BaseHead:      head,
		CreatedAt:     wsStateText(doc, "created_at"),
		SchemaVersion: 1,
	}), nil
}

func workerRel(h *Host, root, candidate string) string {
	path := workerTrimPath(candidate)
	base := workerTrimPath(root)
	if path == base {
		return ""
	}
	if strings.HasPrefix(path, base+"/") {
		return path[len(base)+1 : len(path)]
	}
	rk, err := normCompareKey(h, root)
	if err != nil {
		return path
	}
	ck, err := normCompareKey(h, candidate)
	if err != nil {
		return path
	}
	if ck == rk {
		return ""
	}
	var prefixValue string
	if strings.HasSuffix(rk, "/") {
		prefixValue = rk
	} else {
		prefixValue = rk + "/"
	}
	if strings.HasPrefix(ck, prefixValue) {
		return ck[len(prefixValue):len(ck)]
	}
	return path
}

func workerCheckWriteIssue(h *Host, root string, worker, target string) (*string, error) {
	base, err := realPath(h, root)
	if err != nil {
		return nil, UsageError{Message: "cannot resolve project root: " + root}
	}
	v, err := workerLoad(h, base, worker)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return new("no slice manifest for worker \"" + worker + "\""), nil
	}
	expanded := expandHome(h, target)
	v3 := rt.HostFlavor()
	var v2 string
	if rt.IsAbsolute(expanded) {
		v2 = expanded
	} else {
		v2 = nativeJoin(base, expanded)
	}
	lexical := rt.NormalizePathIn(v3, v2)
	outside := target + " is outside project root " + base
	realValue, err := realPath(h, lexical)
	if err != nil {
		return new(outside), nil
	}
	for _, candidate := range []string{lexical, realValue} {
		v4, _ := inside(h, candidate, base)
		if !v4 {
			return new(outside), nil
		}
		rel := workerRel(h, base, candidate)
		if workerProtected(rel) {
			return new(target + " targets a protected control-plane path (" + rel + ") and cannot be modified by worker \"" + worker + "\""), nil
		}
		if !workerScratch(rel) && !workerOwns(rel, v.OwnedGlobs) {
			return new(target + " is outside the owned slice for \"" + worker + "\" (" + rel + ")"), nil
		}
	}
	return nil, nil
}

func workerInit(h *Host, root string, worker, owned string, owner, force bool) (jsonx.Value, error) {
	path, err := workerSlicePath(root, worker)
	if err != nil {
		return jsonx.Value{}, err
	}
	globs, err := workerGlobs(rt.Split(owned, ","))
	if err != nil {
		return jsonx.Value{}, err
	}
	if cqSymlink(h, path) {
		return jsonx.Value{}, UsageError{Message: "refusing to write a symlinked slice path: " + path}
	}
	if err := h.Fs.MakeDirAll(nativeJoin(root, ".scratch/slices")); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	slice := WorkerSlice{
		WorkerID:      worker,
		OwnedGlobs:    globs,
		BuildOwner:    owner,
		BaseHead:      gitText(h, root, []string{"rev-parse", "--verify", "HEAD"}),
		CreatedAt:     cqIso(h),
		SchemaVersion: 1,
	}
	raw := jsonx.Encode(slice)
	encoded := prettyJSON(raw) + "\n"
	if force {
		if err := h.Fs.WriteAtomic(path, []byte(encoded)); err != nil {
			failure := err.(sys.IoError)
			return jsonx.Value{}, UsageError{Message: gateMapError(failure.Kind)}
		}
	} else {
		err := func() (err error) {
			fd, err := h.Fs.Open(path, sys.OpenCreateNew)
			if err != nil {
				if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Exists {
					return UsageError{Message: "slice already exists: " + path + "; use --force to replace it"}
				}
				if failure2, ok2 := err.(sys.IoError); ok2 {
					return UsageError{Message: gateMapError(failure2.Kind)}
				}
			}
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte(encoded)); err != nil {
				failure := err.(sys.IoError)
				return UsageError{Message: gateMapError(failure.Kind)}
			}
			return nil
		}()
		if err != nil {
			return jsonx.Value{}, err
		}
	}
	v, err := jsonx.Parse(`{"ok":true,"path":` + jsonx.Encode(path) + "," + raw[1:len(raw)])
	if err != nil {
		v = jsonx.Value{}
	}
	return v, nil
}

func workerChanges(h *Host, root string, base *string) ([]string, error) {
	var first []string
	if base != nil {
		first = []string{"diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "--cached", *base, "--"}
	} else {
		first = []string{"ls-files", "--cached", "--full-name", "-z"}
	}
	var files rt.Map[string, bool]
	for _, args := range [][]string{first, []string{"diff", "--no-ext-diff", "--no-renames", "--name-only", "-z", "--"}, []string{"ls-files", "--others", "--exclude-standard", "--full-name", "-z"}} {
		cmd := sys.NewCommand("git")
		cmd.Args = []string{"-C", root}
		for _, arg := range args {
			cmd.Args = append(cmd.Args, arg)
		}
		output, err := h.Process.Run(cmd)
		if err != nil {
			switch failure := err.(type) {
			case sys.Nonzero:
				return nil, UsageError{Message: "git " + strings.Join(args, " ") + " failed: " + rt.Trim(failure.Output.Stderr)}
			case sys.IoError:
				return nil, UsageError{Message: "git failed: " + gateMapError(failure.Kind)}
			default:
				panic("unreachable")
			}
		}
		for _, file := range rt.Split(output.Stdout, "\x00") {
			if !(file == "") && !workerScratch(file) {
				files.Insert(file, true)
			}
		}
	}
	paths := slices.Clone(files.Keys())
	rt.Sort(paths)
	return paths, nil
}

func workerExtract(text string) (jsonx.Value, error) {
	if result := rt.Try(jsonx.Parse(text)); result.Err == nil {
		if !result.Value.IsObject() {
			return jsonx.Value{}, UsageError{Message: "Worker Receipt must be a JSON object"}
		}
		return result.Value, nil
	}
	open := false
	var body strings.Builder
	var found []jsonx.Value
	for _, line := range rt.Split(text, "\n") {
		if !open {
			if receiptFence(line, "```json") {
				open = true
				body.Reset()
			}
		} else if receiptFence(line, "```") {
			open = false
			doc, err := jsonx.Parse(body.String())
			if err != nil {
				continue
			}
			if doc.Lookup("status") != nil || doc.Lookup("files_touched") != nil || doc.Lookup("checks_ran") != nil {
				found = append(found, doc)
			}
		} else {
			body.WriteString(line)
			body.WriteString("\n")
		}
	}
	if len(found) != 1 {
		return jsonx.Value{}, UsageError{Message: "expected exactly one Worker Receipt JSON block"}
	}
	return found[0], nil
}

type WorkerEvent struct {
	Command string
	Exit    *int64
	Digest  string
}

type WorkerSegment struct {
	Tokens   []string
	Sep      string
	Pipefail bool
}

type WorkerMatch int

const (
	WorkerMatchTerminal WorkerMatch = iota
	WorkerMatchMasked
	WorkerMatchNonterminal
)

var workerMatchNames = [...]string{"Terminal", "Masked", "Nonterminal"}

func (v WorkerMatch) String() string      { return "WorkerMatch." + workerMatchNames[v] }
func (v WorkerMatch) EnumNames() []string { return workerMatchNames[:] }

func workerNorm(s string) string {
	return strings.Join(rt.Fields(s), " ")
}

func workerClip(s string) string {
	if len(s) <= 200 {
		return s
	}
	pos := 0
	cut := 0
	for n := range 200 {
		if pos == len(s) {
			return s
		}
		if n == 197 {
			cut = pos
		}
		pos += rt.DecodeChar(s, pos).Len
	}
	if pos == len(s) {
		return s
	}
	return s[:cut] + "..."
}

// Preserve quoting through the separator pass. A bare ampersand backgrounds
// a command, but the ampersands in shell redirections are part of a word.
func workerQuoted(command string, c byte, i *int, quote *byte) bool {
	if c == 92 && *quote != 39 && *i < len(command) {
		*i += rt.DecodeChar(command, *i).Len
		return true
	}
	if *quote != 0 {
		if c == *quote {
			*quote = 0
		}
		return true
	}
	if c == 34 || c == 39 {
		*quote = c
		return true
	}
	return false
}

func workerSeparator(c byte, prev, next byte) bool {
	return c == 59 || c == 10 || c == 124 || c == 38 && (next == 38 || prev != 62 && prev != 60 && next != 62)
}

func workerSpace(command string, start, i int, c byte) bool {
	var at int
	if c == 92 && i > start+1 {
		at = start + 1
	} else {
		at = start
	}
	return rt.IsSpace(rt.DecodeChar(command, at).C)
}

func workerSplit(command string) []rt.Tuple2[string, string] {
	var out []rt.Tuple2[string, string]
	var word strings.Builder
	sep := ""
	var quote byte
	i := 0
	space := true
	for i < len(command) {
		start := i
		c := command[i]
		var next byte
		if i+1 < len(command) {
			next = command[i+1]
		} else {
			next = 0
		}
		var prev byte
		if i > 0 {
			prev = command[i-1]
		} else {
			prev = 0
		}
		i += rt.DecodeChar(command, i).Len
		quoted := workerQuoted(command, c, &i, &quote)
		if !quoted && c == 35 && space {
			for i < len(command) && command[i] != 10 {
				i++
			}
			continue
		}
		if !quoted && workerSeparator(c, prev, next) {
			if boardDoubleSeparator(command, i, c) {
				i++
			}
			if !(rt.Trim(word.String()) == "") {
				out = append(out, rt.Tuple2[string, string]{A: rt.Trim(word.String()), B: sep})
			}
			sep = command[start:i]
			word.Reset()
			space = true
			continue
		}
		word.WriteString(command[start:i])
		space = workerSpace(command, start, i, c)
	}
	return workerSplitLast(out, word, sep)
}

func workerSplitLast(out []rt.Tuple2[string, string], word strings.Builder, sep string) []rt.Tuple2[string, string] {
	if !(rt.Trim(word.String()) == "") {
		out = append(out, rt.Tuple2[string, string]{A: rt.Trim(word.String()), B: sep})
	} else if sep == "&" {
		out = append(out, rt.Tuple2[string, string]{A: "&", B: "&"})
	}
	return out
}

func workerProtectPaths(text string) string {
	var protected strings.Builder
	for i := range len(text) {
		c := text[i]
		if c >= 128 && c < 192 {
			continue
		}
		if c == 92 && i+1 < len(text) {
			subject := text[i+1]
			switch subject {
			case 92, 34, 39, 32, 9, 13, 10:
			default:
				protected.WriteString("/")
				continue
			}
		}
		protected.WriteRune(rune(rt.DecodeChar(text, i).C))
	}
	return protected.String()
}

func workerStripPrefix(tokens []string) []string {
	first := 0
	for first < len(tokens) {
		tValue := tokens[first]
		if tValue == "time" || tValue == "sudo" || tValue == "env" || receiptAssignment(tValue) {
			first++
		} else if tValue == "cd" && first+1 < len(tokens) {
			first += 2
		} else {
			break
		}
	}
	return slices.Clone(tokens[first:len(tokens)])
}

func workerTokens(text string) []string {
	protected := workerProtectPaths(text)
	var tokens []string
	var word strings.Builder
	started := false
	var quote uint32
	escape := false
	for c := range rt.Chars(protected) {
		if escape {
			word.WriteRune(rune(c))
			escape = false
			continue
		}
		if c == 92 && quote != 39 {
			escape = true
			started = true
			continue
		}
		if shellQuote(c, &quote) {
			started = true
			continue
		}
		if quote == 0 && rt.IsSpace(c) {
			if started {
				tokens = append(tokens, word.String())
				word.Reset()
				started = false
			}
		} else {
			started = true
			word.WriteRune(rune(c))
		}
	}
	if quote != 0 {
		return []string{}
	}
	if escape {
		word.WriteString("\\")
	}
	if started {
		tokens = append(tokens, word.String())
	}
	return workerStripPrefix(tokens)
}

func workerCanonical(tokens []string) []string {
	parts := rt.Split(rt.Replace(tokens[0], "\\", "/"), "/")
	base := parts[len(parts)-1]
	low := rt.AsciiLower(base)
	var head string
	if strings.HasSuffix(low, ".exe") {
		head = low[:len(low)-4]
	} else {
		head = low
	}
	i := 1
	if head == "py" {
		if i < len(tokens) && findRule(compileRule("^-3(?:\\.\\d+)?$"), tokens[i], 0) != nil {
			i++
		}
		head = "python"
	} else if strings.HasPrefix(head, "python") && findRule(compileRule(`^python(?:\d+(?:\.\d+)?)?$`), head, 0) != nil {
		head = "python"
	} else if !strings.HasSuffix(low, ".exe") {
		head = base
	}
	if head == "python" {
		benign := []string{"-B", "-u", "-s", "-S", "-E", "-I", "-O", "-OO"}
		for i < len(tokens) && slices.Contains(benign, tokens[i]) {
			i++
		}
	}
	out := []string{head}
	for i < len(tokens) {
		arg := rt.Replace(tokens[i], "\\", "/")
		start := 0
		for start+2 < len(arg) && arg[start] == 46 && arg[start+1] == 47 {
			start += 2
		}
		out = append(out, arg[start:len(arg)])
		i++
	}
	return out
}

func workerSegments(command string) []WorkerSegment {
	var out []WorkerSegment
	for _, item := range workerSplit(command) {
		tokens := workerTokens(item.A)
		if len(tokens) == 0 {
			continue
		}
		pipefail := false
		if tokens[0] == "set" {
			end := len(tokens)
			for i := 1; i < end; i++ {
				arg := tokens[i]
				ok3 := arg == "-opipefail"
				if !ok3 {
					ok2 := strings.HasPrefix(arg, "-") && strings.Contains(arg, "o")
					if ok2 {
						v, _ := rt.At(tokens, i+1)
						ok2 = v == "pipefail"
					}
					ok3 = ok2
				}
				if ok3 {
					pipefail = true
					break
				}
			}
		}
		out = append(out, WorkerSegment{Tokens: workerCanonical(tokens), Sep: item.B, Pipefail: pipefail})
	}
	return out
}

func workerRuns(actual, wanted []string) bool {
	if len(wanted) == 0 || len(actual) < len(wanted) {
		return false
	}
	for i := range len(wanted) {
		if actual[i] != wanted[i] {
			return false
		}
	}
	dry := []string{"--version", "-V", "--help", "-h", "--list", "--no-run", "--collect-only", "--co", "--dry-run"}
	end := len(actual)
	for i := len(wanted); i < end; i++ {
		if slices.Contains(dry, actual[i]) && !slices.Contains(wanted, actual[i]) {
			return false
		}
	}
	return true
}

func workerMatch(wanted, ran []WorkerSegment) *WorkerMatch {
	if len(wanted) == 0 || len(ran) == 0 {
		return nil
	}
	last := 0
	for _, want := range wanted {
		i := len(ran)
		for {
			if i == 0 {
				return nil
			}
			i--
			if workerRuns(ran[i].Tokens, want.Tokens) {
				last = i
				break
			}
		}
	}
	if last+1 == len(ran) {
		return new(WorkerMatchTerminal)
	}
	var pipefail bool
	found := false
	for i := range last {
		if ran[i].Pipefail {
			pipefail = true
			found = true
			break
		}
	}
	if !found {
		pipefail = false
	}
	pipeline := ran[last+1].Sep == "|"
	end := len(ran)
	for i := last + 1; i < end; i++ {
		sep := ran[i].Sep
		if sep == "||" || sep == ";" || sep == "\n" || sep == "&" || sep == "|" && !pipefail || pipeline && sep != "|" {
			return new(WorkerMatchMasked)
		}
	}
	if pipeline {
		return new(WorkerMatchTerminal)
	}
	return new(WorkerMatchNonterminal)
}

func workerDigest(text string) string {
	var pats rt.Map[string, Pattern]
	pats.Insert("ansi", compileRule("\\u{1b}\\[[0-9;?]*[ -/]*[@-~]"))
	pats.Insert("volatile", compileRule(`\b\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?|\b\d+(?:\.\d+)?\s?(?:ms|sec|secs|seconds|s)\b|\b0x[0-9a-fA-F]+\b`))
	stable := workerNorm(replaceMatches(pats, "volatile", replaceMatches(pats, "ansi", text, ""), "#"))
	hash := hex.EncodeToString(rt.SHA256([]byte(stable)))
	return hash[:16]
}

func workerContent(row jsonx.Value) string {
	v, _ := row.Get("content")
	if found := v.AsString(); found != nil {
		return *found
	}
	var lines []string
	for _, item := range rulesRows(row, "content") {
		v2, _ := item.Get("text")
		if found2 := v2.AsString(); found2 != nil {
			lines = append(lines, *found2)
		}
	}
	return strings.Join(lines, "\n")
}

func workerFormat(rows []jsonx.Value, fmtValue string) (string, error) {
	names := []string{"omp", "claude", "antigravity"}
	if slices.Contains(names, fmtValue) {
		return fmtValue, nil
	}
	if fmtValue != "auto" {
		return "", UsageError{Message: "unknown transcript format: " + fmtValue}
	}
	scores := []int{0, 0, 0}
	for _, row := range rows {
		kind := wsStateText(row, "type")
		v, _ := row.Get("message")
		msg := v.IsObject()
		if kind == "session" || kind == "message" && msg {
			scores[0]++
		} else if (kind == "assistant" || kind == "user") && msg {
			scores[1]++
		}
		ok3 := row.Lookup("step_index") != nil
		if !ok3 {
			v2, _ := row.Get("tool_calls")
			ok3 = v2.IsList()
		}
		if ok3 {
			scores[2]++
		}
	}
	best := 0
	for i := 1; i < 3; i++ {
		if scores[i] > scores[best] {
			best = i
		}
	}
	if scores[best] == 0 {
		return "", UsageError{Message: "unrecognized transcript format"}
	}
	for i := range 3 {
		if i != best && scores[i] == scores[best] {
			return "", UsageError{Message: "ambiguous transcript format; pass --transcript-format"}
		}
	}
	return names[best], nil
}

func workerAgResult(content string) *rt.Tuple2[int64, string] {
	pat := compileRule(`^Command exited with code (-?\d+)\.?[ \t]*$`)
	marker := compileRule("^Command output:[ \\t]*\\r?$")
	lines := rt.Split(content, "\n")
	for i := range len(lines) {
		found := findRule(pat, lines[i], 0)
		if found == nil {
			continue
		}
		code, err := rt.ParseInt(found.Groups[1], int64(math.MaxInt64))
		if err != nil {
			code = 1
		}
		var start int
		end := len(lines)
		found2 := false
		for j := i + 1; j < end; j++ {
			if j+1 < len(lines) && findRule(marker, lines[j], 0) != nil {
				start = j + 1
				found2 = true
				break
			}
		}
		if !found2 {
			start = i + 1
		}
		return new(rt.Tuple2[int64, string]{A: code, B: workerDigest(strings.Join(slices.Clone(lines[start:len(lines)]), "\n"))})
	}
	return nil
}

func workerAgResults(rows []jsonx.Value, i *int) []rt.Tuple2[int64, string] {
	var results []rt.Tuple2[int64, string]
	for *i < len(rows) {
		var row jsonx.Value = rows[*i]
		v, _ := row.Get("tool_calls")
		if v.IsList() || wsStateText(row, "source") == "MODEL" && wsStateText(row, "type") == "PLANNER_RESPONSE" {
			break
		}
		v2, _ := row.Get("content")
		if found := v2.AsString(); found != nil {
			if found2 := workerAgResult(*found); found2 != nil {
				results = append(results, *found2)
			}
		}
		*i++
	}
	return results
}

func workerAntigravity(rows []jsonx.Value) []WorkerEvent {
	var events []WorkerEvent
	i := 0
	for i < len(rows) {
		var planner jsonx.Value = rows[i]
		i++
		v, _ := planner.Get("tool_calls")
		if !v.IsList() {
			continue
		}
		start := len(events)
		for _, call := range rulesRows(planner, "tool_calls") {
			if wsStateText(call, "name") != "run_command" {
				continue
			}
			args, _ := call.Get("args")
			v2, _ := args.Get("CommandLine")
			found := v2.AsString()
			if found == nil {
				continue
			}
			command := *found
			events = append(events, WorkerEvent{Command: command})
		}
		results := workerAgResults(rows, &i)
		if len(results) == len(events)-start {
			for j := range len(results) {
				pair := results[j]
				code, digest := pair.A, pair.B
				events[start+j].Exit = new(code)
				events[start+j].Digest = digest
			}
		}
	}
	return events
}

func workerExit(omp bool, block jsonx.Value, text string) *int64 {
	details, _ := block.Get("details")
	if omp {
		v, _ := details.Get("exitCode")
		if found := v.AsInt64(); found != nil {
			return new(*found)
		}
	}
	var key string
	if omp {
		key = "isError"
	} else {
		key = "is_error"
	}
	v2, _ := block.Get(key)
	found := v2.AsBool()
	if found == nil {
		return nil
	}
	errorValue := *found
	if errorValue {
		var v3 string
		if omp {
			v3 = "exited with code (-?\\d+)"
		} else {
			v3 = "^Exit code (-?\\d+)"
		}
		pat := compileRule(v3)
		found2 := findRule(pat, text, 0)
		if found2 == nil {
			return nil
		}
		hit := *found2
		code := rt.Try(rt.ParseInt(hit.Groups[1], int64(math.MaxInt64))).Option()
		return code
	}
	if omp {
		v4, _ := details.Get("async")
		if rt.Or(v4.AsBool(), false) {
			return nil
		}
	}
	return new(int64(0))
}

func workerMessages(rows []jsonx.Value, omp bool) []WorkerEvent {
	var events []WorkerEvent
	log := messageLog(rows, omp)
	for _, call := range log.Calls {
		events = append(events, call.Event)
	}
	return events
}

func workerTranscript(raw, fmtValue string) ([]WorkerEvent, error) {
	var rows []jsonx.Value
	n := 0
	var text string
	if strings.HasPrefix(raw, "\ufeff") {
		text = raw[3:len(raw)]
	} else {
		text = raw
	}
	for _, line := range rt.Lines(text) {
		n++
		if rt.Trim(line) == "" {
			continue
		}
		row, err := jsonx.Parse(line)
		if err != nil {
			return nil, UsageError{Message: "transcript line " + strconv.Itoa(n) + " is not valid JSON"}
		}
		if !row.IsObject() {
			return nil, UsageError{Message: "transcript line " + strconv.Itoa(n) + " is not a JSON object"}
		}
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return nil, UsageError{Message: "transcript is empty"}
	}
	format, err := workerFormat(rows, fmtValue)
	if err != nil {
		return nil, err
	}
	if format == "antigravity" {
		return workerAntigravity(rows), nil
	}
	return workerMessages(rows, format == "omp"), nil
}

func workerClaim(events []WorkerEvent, cmd string, claimed int64) *string {
	wanted := workerSegments(cmd)
	claim := workerClip(workerNorm(cmd))
	hit := false
	masked := false
	lastMask := false
	var terminal *int
	for i := range len(events) {
		found := workerMatch(wanted, workerSegments(events[i].Command))
		if found == nil {
			continue
		}
		result := *found
		hit = true
		lastMask = result == WorkerMatchMasked
		if lastMask {
			masked = true
		}
		if result == WorkerMatchTerminal {
			terminal = new(i)
		}
	}
	if !hit {
		return new("receipt-check-not-run: " + claim)
	}
	if lastMask {
		return new("receipt-exit-masked: " + claim + " claimed " + strconv.FormatInt(claimed, 10) + " but last matching run masks its exit code")
	}
	if terminal == nil {
		if masked {
			return new("receipt-exit-masked: " + claim + " claimed " + strconv.FormatInt(claimed, 10) + " but every matching run masks its exit code")
		}
		return new("receipt-check-non-terminal: " + claim + " never ran as a terminal unmasked command")
	}
	index := *terminal
	found := events[index].Exit
	if found == nil {
		return new("receipt-exit-unknown: " + claim + " claimed " + strconv.FormatInt(claimed, 10) + " but last matching run has no recorded exit code")
	}
	if *found != claimed {
		return new("receipt-exit-mismatch: " + claim + " claimed " + strconv.FormatInt(claimed, 10) + " saw " + strconv.FormatInt(*found, 10))
	}
	return nil
}

type WorkerLoop struct {
	Command  string
	Failures int
	Resolved bool
}

func workerLoops(events []WorkerEvent) []WorkerLoop {
	var active rt.Map[string, int]
	var items []WorkerLoop
	var reported []int
	for _, event := range events {
		if event.Exit == nil {
			continue
		}
		code := *event.Exit
		if code == 0 {
			ran := workerSegments(event.Command)
			active = workerCloseLoops(active, items, ran)
		} else {
			command := workerNorm(event.Command)
			key := event.Digest + "\x00" + command
			slot, ok := active.Get(key)
			if !ok {
				slot = len(items)
			}
			if slot == len(items) {
				active.Insert(key, slot)
				items = append(items, WorkerLoop{Command: command})
			}
			items[slot].Failures++
			if items[slot].Failures == 3 {
				reported = append(reported, slot)
			}
		}
	}
	var out []WorkerLoop
	for _, slot := range reported {
		out = append(out, items[slot])
	}
	return out
}

func workerCloseLoops(active rt.Map[string, int], items []WorkerLoop, ran []WorkerSegment) rt.Map[string, int] {
	for _, key := range slices.Clone(active.Keys()) {
		slot, ok := active.Get(key)
		if !ok {
			continue
		}
		found := workerMatch(workerSegments(items[slot].Command), ran)
		if found == nil {
			continue
		}
		hit := *found
		if hit == WorkerMatchMasked {
			continue
		}
		_ = rt.Or(active.Remove(key), 0)
		items[slot].Resolved = true

	}
	return active
}

func workerDeclared(doc jsonx.Value) *[]string {
	v, _ := doc.Get("files_touched")
	if !v.IsList() {
		return nil
	}
	var paths rt.Map[string, bool]
	for _, item := range rulesRows(doc, "files_touched") {
		found := item.AsString()
		if found == nil {
			return nil
		}
		path := *found
		if !workerRelative(path) {
			return nil
		}
		if !workerScratch(path) {
			paths.Insert(path, true)
		}
	}
	files := slices.Clone(paths.Keys())
	rt.Sort(files)
	return new(files)
}

func workerChecks(doc jsonx.Value) *[]rt.Tuple2[string, int64] {
	v, _ := doc.Get("checks_ran")
	if !v.IsList() {
		return nil
	}
	var checks []rt.Tuple2[string, int64]
	for _, entry := range rulesRows(doc, "checks_ran") {
		cmd := wsStateText(entry, "cmd")
		v2, _ := entry.Get("exit_code")
		found := v2.AsInt64()
		if found == nil {
			return nil
		}
		code := *found
		if rt.Trim(cmd) == "" {
			return nil
		}
		checks = append(checks, rt.Tuple2[string, int64]{A: cmd, B: code})
	}
	return new(checks)
}

func workerPaths(actual, declared []string, strict bool, manifest *WorkerSlice, issues *[]string) {
	var files rt.Map[string, byte]
	for _, path := range actual {
		files.Insert(path, 1)
	}
	for _, path2 := range declared {
		var v byte
		if files.Lookup(path2) != nil {
			v = 3
		} else {
			v = 2
		}
		files.Insert(path2, v)
	}
	all := slices.Clone(files.Keys())
	rt.Sort(all)
	for _, path3 := range all {
		v, _ := files.Get(path3)
		if v == 1 {
			*issues = append(*issues, "undeclared dirty file: "+path3)
		}
	}
	if strict {
		for _, path4 := range all {
			v, _ := files.Get(path4)
			if v == 2 {
				*issues = append(*issues, "declared file has no Git change: "+path4)
			}
		}
	}
	if manifest != nil {
		for _, path4 := range all {
			if !workerOwns(path4, manifest.OwnedGlobs) {
				*issues = append(*issues, "out-of-slice file: "+path4)
			}
		}
	}
}

func workerCheckTrace(events *[]WorkerEvent, checks []rt.Tuple2[string, int64], done bool, issues, warnings *[]string) {
	if events != nil {
		for _, item := range checks {
			if found := workerClaim(*events, item.A, item.B); found != nil {
				*issues = append(*issues, *found)
			}
		}
		for _, item2 := range workerLoops(*events) {
			msg := "loop-detected: " + workerClip(item2.Command) + " failed " + strconv.Itoa(item2.Failures) + " times identically"
			if done && !item2.Resolved {
				*issues = append(*issues, msg)
			} else {
				*warnings = append(*warnings, msg)
			}
		}
	}
}

func workerValidateChecks(doc jsonx.Value, manifest *WorkerSlice, events *[]WorkerEvent, done bool, issues, warnings *[]string) {
	found := workerChecks(doc)
	if found == nil {
		*issues = append(*issues, "checks_ran must be a list of {cmd, exit_code} entries")
		return
	}
	checks := *found
	var deferred *bool
	if doc.Lookup("deferred_to_build_owner") != nil {
		v, _ := doc.Get("deferred_to_build_owner")
		deferred = v.AsBool()
	} else {
		deferred = new(false)
	}
	var owner bool
	if manifest != nil {
		owner = manifest.BuildOwner
	} else {
		owner = true
	}
	if deferred == nil || rt.Or(deferred, false) && owner {
		*issues = append(*issues, "only a registered non-build-owner may set deferred_to_build_owner")
	} else if done {
		for _, item := range checks {
			if item.B != 0 {
				*issues = append(*issues, "failed check ("+strconv.FormatInt(item.B, 10)+"): "+item.A)
			}
		}
		if len(checks) == 0 && !rt.Or(deferred, false) {
			*issues = append(*issues, "DONE requires a passing check or deferral to the build owner")
		}
	}
	workerCheckTrace(events, checks, done, issues, warnings)
}

func workerVerify(doc jsonx.Value, manifest *WorkerSlice, actual []string, events *[]WorkerEvent, strict bool) jsonx.Value {
	var issues []string
	var warnings []string
	status := wsStateText(doc, "status")
	if status != "DONE" && status != "BLOCKED" && status != "NEEDS_CONTRACT_CHANGE" {
		issues = append(issues, "status must be DONE, BLOCKED, or NEEDS_CONTRACT_CHANGE")
	}
	files := workerDeclared(doc)
	if files == nil {
		issues = append(issues, "files_touched must be a list of repo-relative paths")
	}
	found := files
	if found == nil {
		found = new([]string{})
	}
	workerPaths(actual, *found, strict, manifest, &issues)
	workerValidateChecks(doc, manifest, events, status == "DONE", &issues, &warnings)
	var tail string
	if events != nil {
		tail = ",\"warnings\":" + jsonx.Encode(warnings)
	} else {
		tail = ""
	}
	raw := "{\"ok\":" + strconv.FormatBool(len(issues) == 0) + ",\"violations\":" + jsonx.Encode(issues) + ",\"actual_files\":" + jsonx.Encode(actual) + tail + "}"
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func workerResult(ok bool, reason string) jsonx.Value {
	v, err := jsonx.Parse("{\"ok\":" + strconv.FormatBool(ok) + ",\"reason\":" + jsonx.Encode(reason) + "}")
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func workerRead(h *Host, path, label string) (string, error) {
	v, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", UsageError{Message: "cannot read " + label + ": " + gateMapError(failure.Kind)}
		default:
			return "", UsageError{Message: "cannot read " + label + ": stream did not contain valid UTF-8"}
		}
	}
	return v, nil
}

func workerAction(h *Host, action string, options rt.Map[string, string], args []string) (jsonx.Value, error) {
	rawRoot, ok := options.Get("--root")
	if !ok {
		rawRoot = "."
	}
	root, err := realPath(h, rawRoot)
	if err != nil {
		root = rawRoot
	}
	if !wsIsDir(h, root) {
		return jsonx.Value{}, UsageError{Message: "project root is not a directory: " + root}
	}
	if action == "init-slice" || action == "check-write" {
		return workerSliceAction(h, action, options, args, root)
	}
	if action != "verify-receipt" {
		return jsonx.Value{}, UsageError{Message: "unknown worker action '" + action + "'"}
	}
	var manifest *WorkerSlice
	var head *string
	v, v2 := options.Get("--worker")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		v3, err := workerLoad(h, root, result.Value)
		if err != nil {
			return jsonx.Value{}, err
		}
		if v3 == nil {
			return jsonx.Value{}, UsageError{Message: "no slice manifest for worker \"" + result.Value + "\""}
		}
		head = v3.BaseHead
		manifest = new(rt.Clone(*v3))
	}
	var text string
	if slices.Contains(args, "--receipt-stdin") {
		data, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "cannot read stdin"}
		}
		v4, err := rt.Text(data)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "stream did not contain valid UTF-8"}
		}
		text = v4
	} else {
		path, ok3 := options.Get("--receipt-file")
		if !ok3 {
			v4, ok5 := options.Get("--from-text")
			if !ok5 {
				return jsonx.Value{}, UsageError{Message: "verify-receipt requires --receipt-file, --from-text, or --receipt-stdin"}
			}
			path = v4
		}
		v5, err := workerRead(h, path, path)
		if err != nil {
			return jsonx.Value{}, err
		}
		text = v5
	}
	doc, err := workerExtract(text)
	if err != nil {
		return jsonx.Value{}, err
	}
	var events *[]WorkerEvent
	v6, v7 := options.Get("--transcript")
	if result2 := rt.TryOK(v6, v7, rt.NotFound{}); result2.Err == nil {
		v8, err := workerRead(h, result2.Value, "transcript")
		if err != nil {
			return jsonx.Value{}, err
		}
		v9, ok6 := options.Get("--transcript-format")
		if !ok6 {
			v9 = "auto"
		}
		v10, err := workerTranscript(v8, v9)
		if err != nil {
			return jsonx.Value{}, err
		}
		events = new(v10)
	}
	if head == nil {
		head = gitText(h, root, []string{"rev-parse", "--verify", "HEAD"})
	}
	v11, err := workerChanges(h, root, head)
	if err != nil {
		return jsonx.Value{}, err
	}
	return workerVerify(doc, manifest, v11, events, slices.Contains(args, "--strict")), nil
}

func workerSliceAction(h *Host, action string, options rt.Map[string, string], args []string, root string) (jsonx.Value, error) {
	worker, ok2 := options.Get("--worker")
	if !ok2 {
		return jsonx.Value{}, UsageError{Message: action + " requires --worker"}
	}
	if action == "init-slice" {
		owned, ok3 := options.Get("--owned")
		if !ok3 {
			return jsonx.Value{}, UsageError{Message: "init-slice requires --owned"}
		}
		v, err := workerInit(h, root, worker, owned, slices.Contains(args, "--build-owner"), slices.Contains(args, "--force"))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	target, ok4 := options.Get("--path")
	if !ok4 {
		return jsonx.Value{}, UsageError{Message: "check-write requires --path"}
	}
	issue, err := workerCheckWriteIssue(h, root, worker, target)
	if err != nil {
		return jsonx.Value{}, err
	}
	return workerResult(issue == nil, rt.Or(issue, "write is inside the slice")), nil
}

func workerCLI(h *Host, args []string) byte {
	flags := []string{"--build-owner", "--force", "--receipt-stdin", "--strict", "--json"}
	values := []string{"--root", "--worker", "--owned", "--path", "--receipt-file", "--from-text", "--transcript", "--transcript-format"}
	usage := "<init-slice|check-write|verify-receipt> [--root DIR] [--worker ID] [--owned GLOBS] [--path PATH] [--receipt-file FILE] [--from-text FILE] [--transcript FILE] [--transcript-format FORMAT] [--build-owner] [--force] [--receipt-stdin] [--strict] [--json]"
	action, _ := rt.At(args, 0)
	var options []string
	if action == "init-slice" || action == "check-write" || action == "verify-receipt" {
		options = slices.Clone(args[1:len(args)])
	} else {
		options = slices.Clone(args)
	}
	v, err := gateUsage(h, "worker", options, usage, flags, values)
	if err != nil {
		v = new(byte(2))
	}
	if v != nil {
		return *v
	}
	if len(args) == 0 {
		h.Stdio.Eprintln("Usage: dmb-gate worker <init-slice|check-write|verify-receipt> --root DIR ...")
		return 2
	}
	var parsed rt.Map[string, string]
	end := len(args)
	for i := 1; i < end; i++ {
		if slices.Contains(values, args[i]) && i+1 < len(args) {
			parsed.Insert(args[i], args[i+1])
		}
	}
	result, err := workerAction(h, action, parsed, args)
	if err != nil {
		switch failure := err.(type) {
		case UsageError:
			result = workerResult(false, failure.Message)
		}
	}
	v2, _ := result.Get("ok")
	ok3 := rt.Or(v2.AsBool(), false)
	if slices.Contains(args, "--json") {
		rulesPrint(h, jsonx.Encode(result))
	} else {
		workerPrintViolations(h, result)
	}
	if ok3 {
		return 0
	}
	if action == "check-write" {
		return 2
	}
	return 1
}

func workerPrintViolations(h *Host, result jsonx.Value) {
	violations := rulesRows(result, "violations")
	if len(violations) == 0 {
		v3, ok4 := result.Get("reason")
		if !ok4 {
			v4, _ := result.Get("path")
			v3 = v4
		}
		rulesPrint(h, rt.Or(v3.AsString(), "Worker Receipt verified"))
	} else {
		for _, issue := range violations {
			rulesPrint(h, rt.Or(issue.AsString(), ""))
		}
	}
	for _, warning := range rulesRows(result, "warnings") {
		h.Stdio.Eprintln("warning: " + rt.Or(warning.AsString(), ""))
	}
}
