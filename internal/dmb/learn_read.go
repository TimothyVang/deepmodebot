package dmb

import (
	"encoding/hex"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const learnChunk int = 1048576

const learnHead int = 600

type LearnSource struct {
	Harness, Path string
	Session, Cwd  string
	Unconfirmed   bool
}

type LearnPrompt struct {
	At    string
	Text  string
	Start int
}

type LearnScan struct {
	Harness string
	Path    string
	Session string
	Cwd     string
	Skip    bool
	Open    *LearnPrompt
	Answer  string
	Offset  int
	Added   int
}

type LearnRules struct {
	Rules rt.Map[string, Pattern]
}

func learnRules() LearnRules {
	var rules rt.Map[string, Pattern]
	rules.Insert("token", compileRule(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[0-9A-Z]{16}|xox[abprs]-[A-Za-z0-9-]{10,}|AIza[0-9A-Za-z_-]{30,}|eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{5,})`))
	rules.Insert("named", compileRule(`(?i)\b(?:password|passwd|secret|api[_-]?key|access[_-]?token)\b["']?\s*[:=]\s*["']?[^\s"',]{6,}`))
	rules.Insert("deep", compileRule(`(?i)deep\s?-?m(?:od|do|or|o)e|deepmd|deepmodebot|(?:^|\s)[/$]deep\b|\bdmb\b`))
	rules.Insert("program", compileRule("^(?:You are (?:the|verifier|a|an|now|one) |You have \\d+ orchestration|PM DIRECTIVE|First recover the objective|Read `?skill://deepmodebot/worker\\.md|Base directory for this skill)|Text inside <untrusted-|Auto-Prompt Loop|Goal Wave:|ROUTE CHECK ONLY|not a verifier grant"))
	return LearnRules{Rules: rules}
}

// The words the person typed. A slash command pastes its instructions in front of them, and programs write whole prompts.
func learnOwnWords(rules LearnRules, text string) string {
	if found := rules.Rules.Lookup("program"); found != nil && findRule(*found, text, 0) != nil {
		return ""
	}
	if !strings.HasPrefix(text, "Read `skill://deep") {
		return text
	}
	mark := "\nRequest:"
	at, ok := rt.Find(text, mark)
	if !ok {
		return ""
	}
	typed := rt.Trim(text[at+len(mark) : len(text)])
	if typed == "" {
		return ""
	}
	return "/deep " + typed
}

func learnRedact(rules LearnRules, text string) string {
	return replaceMatches(rules.Rules, "named", replaceMatches(rules.Rules, "token", text, "[secret]"), "[secret]")
}

func learnIsDeep(rules LearnRules, cwd, text string) bool {
	if strings.Contains(rt.AsciiLower(cwd), "deepmodebot") {
		return true
	}
	found := rules.Rules.Lookup("deep")
	if found == nil {
		return false
	}
	return findRule(*found, text, 0) != nil
}

// Sessions that programs start in scratch folders and job worktrees hold no typed prompts.
func learnBotPlace(cwd string) bool {
	place := rt.Replace(cwd, "\\", "/")
	return strings.Contains(place, "/.scratch/") || strings.HasSuffix(place, "/.scratch") || strings.Contains(place, "/.worktrees/") || strings.Contains(place, "/.deepmodebot/learn")
}

func learnBotText(text string) bool {
	for _, start := range []string{"<", "[Orca:", "# AGENTS.md instructions", "Name this chat", "This session is being continued", "Caveat:", "[Request interrupted"} {
		if strings.HasPrefix(text, start) {
			return true
		}
	}
	return false
}

func learnFolder(h *Host, path string) []sys.DirEntry {
	v, _ := h.Fs.List(path)
	return v
}

func learnCollect(h *Host, harness, dir string, depth int, out *[]LearnSource) {
	for _, entry := range learnFolder(h, dir) {
		path := nativeJoin(dir, entry.Name)
		if entry.Kind == sys.KindDir {
			if depth > 0 {
				learnCollect(h, harness, path, depth-1, out)
			}
		} else if depth == 0 && strings.HasSuffix(entry.Name, ".jsonl") {
			*out = append(*out, LearnSource{Harness: harness, Path: path})
		}
	}
}

func learnAgySources(h *Host) []LearnSource {
	root := nativeJoin(homeDir(h), ".gemini")
	index := nativeJoin(root, "antigravity-cli/conversation_summaries.db")
	if _, err := h.Fs.Stat(index); err != nil {
		return nil
	}
	db, err := openDB(index, true)
	if err != nil {
		return nil
	}
	defer SqliteClose(db)
	rows, err := learnRows(db, "SELECT conversation_id,workspace_uris,app_data_dir FROM conversation_summaries", nil, 3)
	if err != nil {
		return nil
	}
	history, _ := h.Fs.ReadText(nativeJoin(root, "antigravity-cli/history.jsonl"))
	typed := make(map[string]bool)
	for line := range strings.SplitSeq(history, "\n") {
		if row, err := jsonx.Parse(line); err == nil {
			if id := boardDisplay(row, "conversationId", ""); id != "" {
				typed[id] = true
			}
		}
	}
	var sources []LearnSource
	for _, row := range rows {
		id, app := row[0], row[2]
		if app == "" {
			app = "antigravity-cli"
		}
		if id == "" || id == "." || id == ".." || app == "." || app == ".." || strings.ContainsAny(app+id, `/\:`) {
			continue
		}
		path := nativeJoin(root, app+"/brain/"+id+"/.system_generated/logs/transcript.jsonl")
		if _, err := h.Fs.Stat(path); err == nil {
			sources = append(sources, LearnSource{Harness: "antigravity", Path: path, Session: id, Cwd: learnAgyFolder(row[1]), Unconfirmed: !typed[id]})
		}
	}
	return sources
}

func learnAgyFolder(uris string) string {
	list, err := jsonx.Decode[[]string](uris)
	if err != nil || len(list) == 0 {
		return ""
	}
	path, ok := strings.CutPrefix(list[0], "file://")
	if !ok {
		return ""
	}
	if decoded, err := url.PathUnescape(path); err == nil {
		path = decoded
	}
	if len(path) > 2 && path[0] == '/' && path[2] == ':' {
		return path[1:]
	}
	return path
}

func learnSources(h *Host) []LearnSource {
	out := learnAgySources(h)
	learnCollect(h, "omp", nativeJoin(homeDir(h), ".omp/agent/sessions"), 1, &out)
	learnCollect(h, "claude", nativeJoin(homeDir(h), ".claude/projects"), 1, &out)
	learnCollect(h, "codex", nativeJoin(homeDir(h), ".codex/sessions"), 3, &out)
	return out
}

func learnContent(value jsonx.Value) string {
	if found := value.AsString(); found != nil {
		return *found
	}
	var parts []string
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			var item jsonx.Value = items[i]
			kind := boardDisplay(item, "type", "")
			if ciIn([]string{"text", "input_text", "output_text"}, kind) {
				parts = append(parts, boardDisplay(item, "text", ""))
			}
		}
	}
	return rt.Trim(strings.Join(parts, "\n"))
}

// Opens the message row of any supported chat log, or None when it is not a message a person or model wrote.
func learnAgyMessage(row jsonx.Value, kind string) *rt.Tuple2[string, string] {
	text := rt.Or(hookString(row, "content"), "")
	switch kind {
	case "PLANNER_RESPONSE":
		if text = strings.TrimSpace(text); text != "" {
			return new(rt.Tuple2[string, string]{A: "assistant", B: text})
		}
	case "USER_INPUT":
		if boardDisplay(row, "source", "") != "USER_EXPLICIT" {
			return nil
		}
		_, request, ok := strings.Cut(text, "<USER_REQUEST>")
		if !ok {
			return nil
		}
		request, _, _ = strings.Cut(request, "</USER_REQUEST>")
		if request = strings.TrimSpace(request); request != "" && !learnBotText(request) {
			return new(rt.Tuple2[string, string]{A: "user", B: request})
		}
	}
	return nil
}

func learnMessage(harness string, row jsonx.Value) *rt.Tuple2[string, string] {
	kind := boardDisplay(row, "type", "")
	if harness == "antigravity" {
		return learnAgyMessage(row, kind)
	}
	var message jsonx.Value
	switch harness {
	case "codex":
		v, _ := row.Get("payload")
		message = v
	default:
		v, _ := row.Get("message")
		message = v
	}
	role := boardDisplay(message, "role", "")
	v2, _ := message.Get("content")
	text := learnContent(v2)
	if text == "" {
		return nil
	}
	if harness == "omp" && (kind != "message" || boardDisplay(message, "attribution", "") == "agent") {
		return nil
	}
	if harness == "claude" && !learnClaudeRow(row, role) {
		return nil
	}
	if harness == "codex" && !learnCodexRow(kind, message, role) {
		return nil
	}
	if role != "user" && role != "assistant" {
		return nil
	}
	if role == "user" && learnBotText(text) {
		return nil
	}
	return new(rt.Tuple2[string, string]{A: role, B: text})
}

func learnClaudeRow(row jsonx.Value, role string) bool {
	for _, key := range []string{"isSidechain", "isMeta"} {
		v, _ := row.Get(key)
		if rt.Or(v.AsBool(), false) {
			return false
		}
	}
	if role != "user" {
		return true
	}
	origin, _ := row.Get("turnOrigin")
	if origin.IsNull() {
		return boardDisplay(row, "promptSource", "") != "sdk"
	}
	return strings.Contains(origin.Encode(), "human")
}

func learnCodexRow(kind string, message jsonx.Value, role string) bool {
	if kind != "response_item" || boardDisplay(message, "type", "") != "message" {
		return false
	}
	if role != "user" {
		return true
	}
	meta, _ := message.Get("internal_chat_message_metadata_passthrough")
	for _, item := range visualStrings(meta, "content_item_kinds") {
		if item != "user.text" {
			return false
		}
	}
	return true
}

func learnHeader(scan *LearnScan, row jsonx.Value) {
	var source jsonx.Value
	if scan.Harness == "codex" {
		v, _ := row.Get("payload")
		source = v
	} else {
		source = row
	}
	var v string
	if scan.Harness == "claude" {
		v = "sessionId"
	} else {
		v = "id"
	}
	id := boardDisplay(source, v, "")
	if scan.Session == "" {
		scan.Session = id
	}
	if scan.Cwd == "" {
		scan.Cwd = boardDisplay(source, "cwd", "")
	}
	if scan.Harness == "codex" {
		origin, _ := source.Get("source")
		if origin.IsObject() || strings.Contains(boardDisplay(source, "thread_source", ""), "guardian") {
			scan.Skip = true
		}
	}
	if learnBotPlace(scan.Cwd) {
		scan.Skip = true
	}
}

func learnHas(line []byte, needle string) bool {
	var end int
	if len(line) < learnHead {
		end = len(line)
	} else {
		end = learnHead
	}
	return rt.FindBytes(line, 0, end, []byte(needle)) < end
}

func learnAntigravityLine(db int, rules LearnRules, scan *LearnScan, line []byte, at int) error {
	if scan.Skip || !(learnHas(line, `"USER_INPUT"`) || learnHas(line, `"PLANNER_RESPONSE"`)) {
		return nil
	}
	raw := rt.Lossy(line)
	row, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	found := learnMessage(scan.Harness, row)
	switch {
	case found == nil:
		return nil
	case found.A != "assistant":
		return learnNextPrompt(db, rules, scan, found.B, boardDisplay(row, "created_at", ""), at)
	case scan.Open != nil:
		scan.Answer = raw
	}
	return nil
}

func learnLine(db int, rules LearnRules, scan *LearnScan, line []byte, at int) error {
	if scan.Harness == "antigravity" {
		return learnAntigravityLine(db, rules, scan, line, at)
	}
	return learnRoleLine(db, rules, scan, line, at)
}

// Reads only the rows that can matter. Most of a log is tool output and is skipped by its first bytes.
func learnRoleLine(db int, rules LearnRules, scan *LearnScan, line []byte, at int) error {
	header := scan.Session == "" && (learnHas(line, "\"session") || learnHas(line, "\"cwd\""))
	user := learnHas(line, `"role":"user"`)
	model := !user && learnHas(line, `"role":"assistant"`)
	if !header && !user && !model {
		return nil
	}
	if model && !header {
		spoken := rt.FindBytes(line, 0, len(line), []byte(`"text":"`)) < len(line)
		if spoken && scan.Open != nil {
			scan.Answer = rt.Lossy(line)
		}
		return nil
	}
	row, err := jsonx.Parse(rt.Lossy(line))
	if err != nil {
		return nil
	}
	if header {
		learnHeader(scan, row)
	}
	if scan.Skip || !user {
		return nil
	}
	found := learnMessage(scan.Harness, row)
	if found == nil || found.A != "user" {
		return nil
	}
	return learnNextPrompt(db, rules, scan, found.B, boardDisplay(row, "timestamp", ""), at)
}

func learnNextPrompt(db int, rules LearnRules, scan *LearnScan, text, timeValue string, at int) error {
	if err := learnFlush(db, rules, scan); err != nil {
		return err
	}
	typed := learnOwnWords(rules, text)
	if typed == "" || timeValue == "" {
		return nil
	}
	scan.Open = new(LearnPrompt{At: timeValue, Text: typed, Start: at})
	return nil
}

func learnAnswer(scan LearnScan) string {
	if scan.Answer == "" {
		return ""
	}
	row, err := jsonx.Parse(scan.Answer)
	if err != nil {
		return ""
	}
	found := learnMessage(scan.Harness, row)
	if found == nil {
		return ""
	}
	return found.B
}

// Stores the open prompt with the last reply so far. Forked chats copy rows with their times, so the key finds them again.
func learnFlush(db int, rules LearnRules, scan *LearnScan) error {
	found := rt.Swap(&scan.Open, nil)
	if found == nil {
		return nil
	}
	reply := learnRedact(rules, learnTail(learnAnswer(*scan), 3000))
	text := learnRedact(rules, learnClip(found.Text, 6000))
	body := hex.EncodeToString(rt.SHA256([]byte(learnSquash(text))))
	key := hex.EncodeToString(rt.SHA256([]byte(found.At + "|" + body)))
	scan.Answer = ""
	v, err := learnCount(db, "SELECT count(*) FROM turns WHERE key=?1", []Param{ParamText{key}})
	if err != nil {
		return err
	}
	if v > 0 {
		if !(reply == "") {
			if err := executeBound(db, "UPDATE turns SET reply=?2 WHERE key=?1", []Param{ParamText{key}, ParamText{reply}}); err != nil {
				return err
			}
		}
		return nil
	}
	v2, err := learnCount(db, "SELECT count(*) FROM turns WHERE body=?1 AND cwd=?2 AND state!='resent' AND at<=?3 AND julianday(?3)-julianday(at)<1", []Param{ParamText{body}, ParamText{scan.Cwd}, ParamText{found.At}})
	if err != nil {
		return err
	}
	again := v2 > 0
	var state string
	if again && len(text) >= 12 {
		state = "resent"
	} else {
		state = "new"
	}
	var deep int64
	if learnIsDeep(rules, scan.Cwd, text) {
		deep = 1
	} else {
		deep = 0
	}
	if err := executeBound(db, "INSERT INTO turns(key,harness,session,cwd,at,prompt,reply,body,deep,state) VALUES(?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)", []Param{ParamText{key}, ParamText{scan.Harness}, ParamText{scan.Session}, ParamText{scan.Cwd}, ParamText{found.At}, ParamText{text}, ParamText{reply}, ParamText{body}, ParamInteger{deep}, ParamText{state}}); err != nil {
		return err
	}
	scan.Added++
	return nil
}

func learnResume(db int, source LearnSource, size int) (LearnScan, error) {
	scan := LearnScan{Harness: source.Harness, Path: source.Path, Session: source.Session, Cwd: source.Cwd, Skip: learnBotPlace(source.Cwd)}
	rows, err := learnRows(db, "SELECT offset,session,cwd,skip FROM files WHERE path=?1", []Param{ParamText{source.Path}}, 4)
	if err != nil {
		return LearnScan{}, err
	}
	if len(rows) == 0 {
		return scan, nil
	}
	offset, _ := rt.ParseCount(rows[0][0])
	if offset > size {
		return scan, nil
	}
	scan.Offset = offset
	scan.Session = rows[0][1]
	scan.Cwd = rows[0][2]
	scan.Skip = rows[0][3] == "1"
	return scan, nil
}

func learnTailUnchanged(db int, source LearnSource, size int) (bool, error) {
	const check = "SELECT count(*) FROM files WHERE path=?1 AND size=?2"
	args := []Param{ParamText{source.Path}, ParamInteger{int64(size)}}
	count, err := learnCount(db, check, args)
	if err == nil && count == 0 && source.Unconfirmed {
		args[1] = ParamInteger{-int64(size) - 1}
		count, err = learnCount(db, check, args)
	}
	return count > 0, err
}

// The saved place is the last prompt, so its reply is read again once it is complete.
func learnTailFile(h *Host, db int, rules LearnRules, source LearnSource) (int, error) {
	info, err := h.Fs.Stat(source.Path)
	if err != nil {
		return 0, nil
	}
	size := info.Len
	if unchanged, err := learnTailUnchanged(db, source, size); err != nil || unchanged {
		return 0, err
	}
	fd, err := h.Fs.Open(source.Path, sys.OpenRead)
	if err != nil {
		return 0, nil
	}
	defer func() { _ = h.Fs.Close(fd) }()
	scan, err := learnResume(db, source, size)
	if err != nil {
		return 0, err
	}
	if scan.Skip || scan.Offset >= size {
		return 0, nil
	}
	start, err := learnScanTail(h, db, rules, &scan, fd, size)
	if err != nil {
		return 0, err
	}
	if err := learnSaveTail(db, rules, &scan, source.Unconfirmed, start, size); err != nil {
		return 0, err
	}
	return scan.Added, nil
}

func learnScanTail(h *Host, db int, rules LearnRules, scan *LearnScan, fd *sys.File, size int) (int, error) {
	place := scan.Offset
	start := place
	pending := []byte(nil)
	chunk := []byte(nil)
	for place < size && !scan.Skip {
		chunk = chunk[:0]
		n, err := h.Fs.ReadAt(fd, place, learnChunk, &chunk)
		if err != nil {
			break
		}
		if n == 0 {
			break
		}
		scanned := len(pending)
		pending = append(pending, chunk...)
		place += n
		used := 0
		for {
			end := rt.FindByte(pending, scanned, len(pending), 10)
			if end >= len(pending) {
				break
			}
			if err := learnLine(db, rules, scan, pending[used:end], start+used); err != nil {
				return 0, err
			}
			used = end + 1
			scanned = used
		}
		pending = slices.Delete(pending, 0, used)
		start += used
		if place/learnChunk%32 == 0 {
			h.Clock.Sleep(time.Duration(5) * time.Millisecond)
		}
	}
	return start, nil
}

func learnConfirmTail(db int, scan *LearnScan) (bool, error) {
	args := []Param{ParamText{scan.Harness}, ParamText{scan.Session}}
	turns, err := learnCount(db, "SELECT count(*) FROM turns WHERE harness=?1 AND session=?2", args)
	if err != nil || turns >= 2 {
		return turns >= 2, err
	}
	return false, executeBound(db, "DELETE FROM turns WHERE harness=?1 AND session=?2 AND state='new'", args)
}

func learnSaveTail(db int, rules LearnRules, scan *LearnScan, unconfirmed bool, saved, size int) error {
	if scan.Open != nil {
		saved = scan.Open.Start
	}
	var skip int64
	if scan.Skip {
		saved, skip = size, 1
	}
	if err := learnFlush(db, rules, scan); err != nil {
		return err
	}
	if unconfirmed && !scan.Skip {
		confirmed, err := learnConfirmTail(db, scan)
		if err != nil {
			return err
		}
		if !confirmed {
			saved, scan.Added, size = 0, 0, -size-1
		}
	}
	const upsert = "INSERT INTO files(path,offset,session,cwd,skip,size) VALUES(?1,?2,?3,?4,?5,?6) ON CONFLICT(path) DO UPDATE SET offset=excluded.offset,session=excluded.session,cwd=excluded.cwd,skip=excluded.skip,size=excluded.size"
	return executeBound(db, upsert, []Param{ParamText{scan.Path}, ParamInteger{int64(saved)}, ParamText{scan.Session}, ParamText{scan.Cwd}, ParamInteger{skip}, ParamInteger{int64(size)}})
}

func learnSync(h *Host, db int) (int, error) {
	rules := learnRules()
	added := 0
	for _, source := range learnSources(h) {
		if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
			return 0, err
		}
		subject := rt.Try(learnTailFile(h, db, rules, source))
		if subject.Err == nil {
			if err := execute(db, "COMMIT"); err != nil {
				return 0, err
			}
			added += subject.Value
		} else {
			errorValue := subject.Err.(DbError)
			if err := execute(db, "ROLLBACK"); err != nil {
				return 0, err
			}
			return 0, errorValue
		}
	}
	return added, nil
}

func learnFixtureRow(role, at string, text, who string) string {
	return `{"type":"message","timestamp":"` + at + `","message":{"role":"` + role + `","content":[{"type":"text","text":` + jsonx.Encode(text) + `}],"attribution":"` + who + "\"}}\n"
}

const learnFixtureHead string = "{\"type\":\"session\",\"id\":\"s1\",\"cwd\":\"/home/deepmodebot\"}\n"
