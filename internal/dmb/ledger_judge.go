package dmb

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const codeDiffSentinel string = "__code_diff__"

var meshN3dExts []string = []string{"glb", "gltf", "fbx", "blend", "obj"}

func ledgerStopReason(reply jsonx.Value) string {
	reason, ok := reply.Get("stopReason")
	if !ok {
		return "None"
	}
	if found := reason.AsString(); found != nil {
		return "Some(String(" + simDebug(*found) + "))"
	}
	if reason.IsNull() {
		return "Some(Null)"
	}
	if found2 := reason.AsBool(); found2 != nil {
		return "Some(Bool(" + strconv.FormatBool(*found2) + "))"
	}
	if reason.IsNumber() {
		return "Some(Number(" + reason.Encode() + "))"
	}
	return "Some(" + reason.Encode() + ")"
}

func ledgerSealedReply(raw string) (jsonx.Value, error) {
	count := 0
	var reply jsonx.Value = jsonx.Value{}
	for _, line := range rt.Lines(raw) {
		text := rt.Trim(line)
		if text == "" {
			continue
		}
		event, err := jsonx.Parse(text)
		if err != nil {
			continue
		}
		kind := boardDisplay(event, "type", "")
		if strings.HasPrefix(kind, "tool_execution") {
			return jsonx.Value{}, DbError{Message: "tool execution detected inside sealed judge run"}
		}
		if kind != "message_end" {
			continue
		}
		msg, ok := event.Get("message")
		if !ok {
			continue
		}
		if boardDisplay(msg, "role", "") == "assistant" {
			reply = msg
			count++
		}
	}
	if count != 1 {
		return jsonx.Value{}, DbError{Message: "expected exactly 1 sealed assistant reply, got " + strconv.Itoa(count)}
	}
	return reply, nil
}

func ledgerUnfence(body string) string {
	text := rt.Trim(body)
	if strings.HasPrefix(text, "```") {
		v, v2 := rt.Find(text, "\n")
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			end := len(text)
			for end >= result.Value+4 && text[end-3] == 96 && text[end-2] == 96 && text[end-1] == 96 {
				end -= 3
			}
			text = rt.Trim(text[result.Value+1 : end])
		}
	}
	return text
}

func ledgerParseSealedNdjson(raw, model string) (string, string, error) {
	reply, err := ledgerSealedReply(raw)
	if err != nil {
		return "", "", err
	}
	if strings.Contains(model, "/") && !strings.HasPrefix(model, "@") {
		pair := rt.SplitN(model, "/", 2)
		expected := rt.SplitN(pair[1], ":", 2)
		v, _ := reply.Get("provider")
		ok3 := !rt.Equal(v.AsString(), new(pair[0]))
		if !ok3 {
			v2, _ := reply.Get("model")
			ok3 = !rt.Equal(v2.AsString(), new(expected[0]))
		}
		if ok3 {
			return "", "", DbError{Message: "sealed reply model mismatch: expected " + model}
		}
	}
	if boardDisplay(reply, "stopReason", "") != "stop" {
		return "", "", DbError{Message: "sealed judge stopped abnormally: " + ledgerStopReason(reply)}
	}
	var body strings.Builder
	for _, part := range rulesRows(reply, "content") {
		kind := boardDisplay(part, "type", "")
		if kind == "toolCall" {
			return "", "", DbError{Message: "toolCall emitted in sealed judge run"}
		}
		if kind == "text" {
			body.WriteString(boardDisplay(part, "text", ""))
		}
	}
	text := ledgerUnfence(body.String())
	id := boardDisplay(reply, "credentialId", "")
	var v2 string
	if id == "" {
		v2 = "verified-runner"
	} else {
		v2 = id
	}
	return text, v2, nil
}

type ParsedJudge struct {
	Verdict        string
	OpenP0P1       int64
	IsShortcut     int64
	GoalMatchNotes string
	ShortcutAudit  string
}

func ledgerObservations(obj jsonx.Value, key, field string, expected []string) bool {
	var seen rt.Set[string]
	for _, row := range rulesRows(obj, key) {
		v, _ := row.Get(field)
		if found := v.AsString(); found != nil {
			if !slices.Contains(expected, *found) {
				return false
			}
			seen.Insert(*found)
		}
	}
	for _, name := range expected {
		if !seen.Has(name) {
			return false
		}
	}
	return true
}

func ledgerValidateJudgeJSON(raw, expectedArtSha string, refNames, renderNames []string) (ParsedJudge, error) {
	var obj jsonx.Value
	subject := rt.Try(jsonx.Parse(raw))
	if subject.Err == nil {
		obj = subject.Value
	} else {
		bad := subject.Err.(jsonx.Bad)
		return ParsedJudge{}, DbError{Message: "sealed judge did not return valid JSON: " + guardJSONError(raw, bad)}
	}
	if !obj.IsObject() {
		return ParsedJudge{}, DbError{Message: "sealed judge response must be a JSON object"}
	}
	var missing []string
	for _, key := range []string{"schema_version", "artifact_sha256", "vision_available", "verdict", "open_p0_p1", "is_primitive_or_shortcut", "reference_observations", "render_observations", "goal_match_notes", "shortcut_audit"} {
		if obj.Lookup(key) == nil {
			missing = append(missing, key)
		}
	}
	if !(len(missing) == 0) {
		return ParsedJudge{}, DbError{Message: "sealed judge JSON missing required keys: " + simDebugList(missing)}
	}
	v, _ := obj.Get("artifact_sha256")
	if !rt.Equal(v.AsString(), new(expectedArtSha)) {
		return ParsedJudge{}, DbError{Message: "sealed judge response artifact_sha256 mismatch"}
	}
	v2, _ := obj.Get("vision_available")
	if !rt.Equal(v2.AsBool(), new(true)) {
		return ParsedJudge{}, DbError{Message: "sealed judge reported vision_available != true"}
	}
	verdict := boardDisplay(obj, "verdict", "")
	if verdict != "approve" && verdict != "reject" {
		return ParsedJudge{}, DbError{Message: "invalid judge verdict " + simDebug(verdict)}
	}
	if !ledgerObservations(obj, "reference_observations", "ref", refNames) {
		return ParsedJudge{}, DbError{Message: "sealed judge did not report observations on every locked reference image"}
	}
	if !ledgerObservations(obj, "render_observations", "render", renderNames) {
		return ParsedJudge{}, DbError{Message: "sealed judge did not report observations on every candidate render image"}
	}
	notes := rt.Trim(boardDisplay(obj, "goal_match_notes", ""))
	audit := rt.Trim(boardDisplay(obj, "shortcut_audit", ""))
	if len(notes) < 20 || len(audit) < 20 {
		return ParsedJudge{}, DbError{Message: "sealed judge notes/shortcut_audit must each be >= 20 chars"}
	}
	count, _ := obj.Get("open_p0_p1")
	var open int64
	if evalInteger(count) {
		open = rt.Or(count.AsInt64(), 1)
	} else {
		open = 1
	}
	v3, _ := obj.Get("is_primitive_or_shortcut")
	shortcut := rt.Or(v3.AsBool(), true)
	var effective string
	if verdict == "approve" && open == 0 && !shortcut {
		effective = "approve"
	} else {
		effective = "reject"
	}
	var v4 int64
	if shortcut {
		v4 = 1
	} else {
		v4 = 0
	}
	return ParsedJudge{Verdict: effective, OpenP0P1: open, IsShortcut: v4, GoalMatchNotes: notes, ShortcutAudit: audit}, nil
}

func ledgerGit(h *Host, root string, args []string, requireSuccess bool) *string {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root, "-c", "core.quotePath=false"}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	env := []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0"}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childKey(key) == childKey("REWARD_GUARD_SIGNING_SEED") {
			continue
		}
		if childKey(key) == childKey("GIT_OPTIONAL_LOCKS") || childKey(key) == childKey("GIT_TERMINAL_PROMPT") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	out, err := f2pCapture(h, cmd)
	if err != nil {
		return nil
	}
	if requireSuccess && out.Status != sys.ExitCode(0) {
		return nil
	}
	return new(rt.Lossy(out.Stdout))
}

func ledgerCollectRepoCodeDiffDigest(h *Host, root string) string {
	resolved, err := realPath(h, root)
	if err != nil {
		resolved = root
	}
	head := ledgerGit(h, resolved, []string{"rev-parse", "--verify", "HEAD"}, true) != nil
	var diff string
	if head {
		diff = rt.Or(ledgerGit(h, resolved, []string{"diff", "HEAD"}, false), "")
	} else {
		staged := rt.Or(ledgerGit(h, resolved, []string{"diff", "--cached"}, false), "")
		unstaged := rt.Or(ledgerGit(h, resolved, []string{"diff"}, false), "")
		diff = rt.Trim(staged + "\n" + unstaged)
	}
	untracked := rt.Or(ledgerGit(h, resolved, []string{"ls-files", "--others", "--exclude-standard"}, false), "")
	hash := sha256.New()
	if head {
		hash.Write([]byte(rt.Trim(rt.Or(ledgerGit(h, resolved, []string{"rev-parse", "HEAD"}, false), ""))))
	}
	hash.Write([]byte("\x00diff\x00"))
	hash.Write([]byte(diff))
	var extras []string
	for _, line := range rt.Lines(untracked) {
		rel := ledgerNorm(line)
		if rel == "" || strings.HasPrefix(rel, ".scratch/") || strings.HasPrefix(rel, ".worktrees/") {
			continue
		}
		extras = append(extras, rel)
	}
	rt.Sort(extras)
	for _, rel := range extras {
		path := nativeJoin(resolved, rel)
		info, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if info.Kind != sys.KindFile {
			continue
		}
		data, err := h.Fs.Read(path)
		if err != nil {
			continue
		}
		digest := rt.SHA256(data)
		hash.Write([]byte("\x00file:" + rel + "\x00"))
		hash.Write(digest)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func ledgerHashStateOrRepoFile(h *Host, root string, sdir, storedPath string) (string, string, error) {
	if strings.HasPrefix(storedPath, "state:") {
		base, err := realPath(h, sdir)
		if err != nil {
			return "", "", DbError{Message: "missing state file: " + storedPath}
		}
		path, err := realPath(h, nativeJoin(base, storedPath[6:len(storedPath)]))
		if err != nil {
			return "", "", DbError{Message: "missing state file: " + storedPath}
		}
		v, _ := inside(h, path, base)
		if !v || !fileExists(h, path) {
			return "", "", DbError{Message: "missing state file: " + storedPath}
		}
		data, err := h.Fs.Read(path)
		if err != nil {
			failure := err.(sys.IoError)
			return "", "", DbError{Message: gateMapError(failure.Kind)}
		}
		return path, hex.EncodeToString(rt.SHA256(data)), nil
	}
	file, err := ledgerHash(h, root, storedPath)
	if err != nil {
		return "", "", err
	}
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	return nativeJoin(v, file.Path), file.Sha, nil
}

func ledgerJudgeContract(db int, slug string) (bool, rt.Map[string, string], error) {
	stmt, err := prepareBound(db, "SELECT goal_text,verify_cmd,references_json FROM contracts WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return false, rt.Map[string, string]{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, rt.Map[string, string]{}, err
	}
	if !v {
		return false, rt.Map[string, string]{}, DbError{Message: "contract `" + slug + "` not found; run lock-contract first"}
	}
	codeAllowed := !(rt.Trim(columnText(stmt, 0)) == "") || !(rt.Trim(columnText(stmt, 1)) == "")
	found := ledgerStrMap(columnText(stmt, 2))
	if found == nil {
		found = new(rt.Map[string, string]{})
	}
	return codeAllowed, *found, nil
}

func ledgerTranscript(h *Host, sdir, path string) (string, string, string, error) {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", "", "", DbError{Message: "cannot read sealed judge transcript " + path + ": " + gateMapError(failure.Kind)}
		default:
			return "", "", "", DbError{Message: "cannot read sealed judge transcript " + path + ": stream did not contain valid UTF-8"}
		}
	}
	name := "judge-" + strconv.FormatInt(h.Clock.Wall().Ns/1000000, 10)
	dir := nativeJoin(sdir, name)
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return "", "", "", DbError{Message: gateMapError(failure.Kind)}
	}
	v, _ := inside(h, dir, sdir)
	if !v {
		return "", "", "", DbError{Message: "judge transcript path escapes state directory"}
	}
	if err := h.Fs.WriteAtomic(nativeJoin(dir, "events.ndjson"), []byte(raw)); err != nil {
		failure := err.(sys.IoError)
		return "", "", "", DbError{Message: gateMapError(failure.Kind)}
	}
	sha := hex.EncodeToString(rt.SHA256([]byte(raw)))
	return raw, "state:" + name + "/events.ndjson", sha, nil
}

func ledgerJudgeNames(renders rt.Map[string, string]) []string {
	var names []string
	for _, key := range renders.Keys() {
		if strings.HasPrefix(key, "state:") {
			v, v2 := rt.FindLast(key, "/")
			if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
				names = append(names, key[result.Value+1:])
				continue
			}
		}
		names = append(names, key)
	}
	return names
}

const ledgerJudgeSQL string = `INSERT INTO judge_verdicts(
    slug,artifact_path,artifact_sha256,judge_model,credential_id,
    transcript_path,transcript_sha256,renders_json,compared_refs_json,
    verdict,open_p0_p1,is_shortcut,goal_match_notes,shortcut_audit,
    verdict_signer,verdict_sig,created_at
) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10,?11,?12,?13,?14,?15,?16,?17)
ON CONFLICT(slug,artifact_path) DO UPDATE SET
    artifact_sha256=excluded.artifact_sha256,
    judge_model=excluded.judge_model,
    credential_id=excluded.credential_id,
    transcript_path=excluded.transcript_path,
    transcript_sha256=excluded.transcript_sha256,
    renders_json=excluded.renders_json,
    compared_refs_json=excluded.compared_refs_json,
    verdict=excluded.verdict,
    open_p0_p1=excluded.open_p0_p1,
    is_shortcut=excluded.is_shortcut,
    goal_match_notes=excluded.goal_match_notes,
    shortcut_audit=excluded.shortcut_audit,
    verdict_signer=excluded.verdict_signer,
    verdict_sig=excluded.verdict_sig,
    created_at=excluded.created_at`

func ledgerStoreJudge(h *Host, a LedgerArgs, dir, transcript string, seed []byte) error {
	db, err := ledgerDB(h, nativeJoin(dir, "reward-guard.db"))
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	codeAllowed, refs, err := ledgerJudgeContract(db, a.Slug)
	if err != nil {
		return err
	}
	codeMode := rt.Trim(a.Artifact) == ""
	var artifact string
	var sha string
	if codeMode {
		if !codeAllowed {
			return DbError{Message: "run-judge requires --artifact or a contract with --goal/--verify-cmd"}
		}
		artifact, sha = codeDiffSentinel, ledgerCollectRepoCodeDiffDigest(h, a.Root)
	} else {
		file, err := ledgerHash(h, a.Root, a.Artifact)
		if err != nil {
			return err
		}
		artifact, sha = file.Path, file.Sha
	}
	renders, err := ledgerContractHashes(h, a.Root, a.Renders)
	if err != nil {
		return err
	}
	if renders.Len() == 0 {
		return DbError{Message: "run-judge requires at least one render/evidence file in --renders"}
	}
	raw, path, transcriptSha, err := ledgerTranscript(h, dir, transcript)
	if err != nil {
		return err
	}
	reply, id, err := ledgerParseSealedNdjson(raw, a.Model)
	if err != nil {
		return err
	}
	var expected []string
	if codeMode || refs.Len() == 0 {
		expected = []string{"contract:goal"}
	} else {
		expected = slices.Clone(refs.Keys())
	}
	parsed, err := ledgerValidateJudgeJSON(reply, sha, expected, ledgerJudgeNames(renders))
	if err != nil {
		return err
	}
	signer := ""
	signature := ""
	if parsed.Verdict == "approve" && len(seed) == 32 {
		payload := ledgerVerdictPayload(a.Slug, sha, transcriptSha, renders, refs, "approve")
		v, err := ledgerSign(seed, payload)
		if err != nil {
			return err
		}
		signature = v
		signer = rt.Trim(a.SignerName)
		if signer == "" {
			signer = "supervisor"
		}
	}
	timestamp := float64(max(0, h.Clock.Wall().Ns/1000000000))
	v3 := ParamText{a.Slug}
	v4 := ParamText{artifact}
	v5 := ParamText{sha}
	v6 := ParamText{a.Model}
	v7 := ParamText{id}
	v8 := ParamText{path}
	v9 := ParamText{transcriptSha}
	v2, err := ledgerLockJSON(jsonx.Encode(renders))
	if err != nil {
		return err
	}
	v11 := ParamText{orderedJSON(v2)}
	v10, err := ledgerLockJSON(jsonx.Encode(refs))
	if err != nil {
		return err
	}
	if err := executeBound(db, ledgerJudgeSQL, []Param{v3, v4, v5, v6, v7, v8, v9, v11, ParamText{orderedJSON(v10)}, ParamText{parsed.Verdict}, ParamInteger{parsed.OpenP0P1}, ParamInteger{parsed.IsShortcut}, ParamText{parsed.GoalMatchNotes}, ParamText{parsed.ShortcutAudit}, ParamText{signer}, ParamText{signature}, ParamReal{timestamp}}); err != nil {
		return err
	}
	return nil
}

func ledgerJudgeSigned(h *Host, a LedgerArgs, seed []byte) (jsonx.Value, error) {
	if a.Transcript == nil {
		return jsonx.Value{}, DbError{Message: "run-judge requires --transcript <sealed-ndjson> (spawning external model tokens from gate binary is disabled)"}
	}
	transcript := *a.Transcript
	dir, err := ledgerDir(h, a.Root, a.Slug, a.StateDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := ledgerStoreJudge(h, a, dir, transcript, seed); err != nil {
		return jsonx.Value{}, err
	}
	if _, err := ledgerRender(h, a.Root, a.Slug, a.StateDir); err != nil {
		return jsonx.Value{}, err
	}
	v, err := ledgerVerdict(h, a.Root, a.Slug, a.StateDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func ledgerJudge(h *Host, a LedgerArgs) (jsonx.Value, error) {
	raw := rt.Trim(rt.Or(h.Env.Var("REWARD_GUARD_SIGNING_SEED"), ""))
	var seed []byte
	if len(raw) == 64 {
		seed = ledgerUnhex(raw)
	} else {
		seed = []byte{}
	}
	v, err := ledgerJudgeSigned(h, a, seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
