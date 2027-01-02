package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type LedgerContext struct {
	Root      string
	Sdir      string
	Slug      string
	Refs      rt.Map[string, string]
	Producers []string
	Keys      rt.Map[string, string]
}

type LedgerJudge struct {
	ArtifactPath     string
	ArtifactSha256   string
	JudgeModel       string
	TranscriptPath   string
	TranscriptSha256 string
	RendersJSON      string
	ComparedRefsJSON string
	Verdict          string
	OpenP0P1         int64
	IsShortcut       int64
	VerdictSigner    string
	VerdictSig       string
}

type LedgerProof struct {
	ArtifactSha256  string
	ReceiptPath     string
	ReceiptSha256   string
	SignatureScheme string
	InputsJSON      string
}

type LedgerSnapshot struct {
	Ctx        LedgerContext
	Goal       string
	VerifyCmd  string
	Gates      rt.Map[string, string]
	Thresholds rt.Map[string, float64]
	Artifacts  []string
	Proofs     rt.Map[string, LedgerProof]
	Judges     rt.Map[string, LedgerJudge]
}

func ledgerProofRows(db int, slug string) (rt.Map[string, LedgerProof], error) {
	sql := "SELECT artifact_path,artifact_sha256,receipt_path,receipt_sha256,signature_scheme,inputs_json FROM provenance_receipts WHERE slug=?1"
	stmt, err := prepareBound(db, sql, []Param{ParamText{slug}})
	if err != nil {
		return rt.Map[string, LedgerProof]{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows rt.Map[string, LedgerProof]
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return rt.Map[string, LedgerProof]{}, err
		}
		if !v {
			break
		}
		rows.Insert(columnText(stmt, 0), LedgerProof{
			ArtifactSha256:  columnText(stmt, 1),
			ReceiptPath:     columnText(stmt, 2),
			ReceiptSha256:   columnText(stmt, 3),
			SignatureScheme: columnText(stmt, 4),
			InputsJSON:      columnText(stmt, 5),
		})
	}
	return rows, nil
}

func ledgerJudgeRows(db int, slug string) (rt.Map[string, LedgerJudge], error) {
	sql := "SELECT artifact_path,artifact_sha256,judge_model,transcript_path,transcript_sha256,renders_json,compared_refs_json,verdict,open_p0_p1,is_shortcut,verdict_signer,verdict_sig FROM judge_verdicts WHERE slug=?1"
	stmt, err := prepareBound(db, sql, []Param{ParamText{slug}})
	if err != nil {
		return rt.Map[string, LedgerJudge]{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows rt.Map[string, LedgerJudge]
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return rt.Map[string, LedgerJudge]{}, err
		}
		if !v {
			break
		}
		path := columnText(stmt, 0)
		rows.Insert(path, LedgerJudge{
			ArtifactPath:     path,
			ArtifactSha256:   columnText(stmt, 1),
			JudgeModel:       columnText(stmt, 2),
			TranscriptPath:   columnText(stmt, 3),
			TranscriptSha256: columnText(stmt, 4),
			RendersJSON:      columnText(stmt, 5),
			ComparedRefsJSON: columnText(stmt, 6),
			Verdict:          columnText(stmt, 7),
			OpenP0P1:         SqliteNumber(stmt, 8),
			IsShortcut:       SqliteNumber(stmt, 9),
			VerdictSigner:    columnText(stmt, 10),
			VerdictSig:       columnText(stmt, 11),
		})
	}
	return rows, nil
}

// Finish the database reads before scanning the worktree and independently
// checking the evidence on disk.
func ledgerSnapshot(h *Host, root string, sdir, slug string) (*LedgerSnapshot, error) {
	path := nativeJoin(sdir, "reward-guard.db")
	if !fileExists(h, path) {
		return nil, nil
	}
	db, err := ledgerDB(h, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteClose(db)
	}()
	sql := "SELECT goal_text,verify_cmd,gates_json,references_json,thresholds_json,required_producers_json,trusted_pubkeys_json,required_artifacts_json FROM contracts WHERE slug=?1"
	stmt, err := prepareBound(db, sql, []Param{ParamText{slug}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return nil, err
	}
	if !v {
		return nil, nil
	}
	found := ledgerStrMap(columnText(stmt, 3))
	if found == nil {
		found = new(rt.Map[string, string]{})
	}
	v2, _ := jsonx.Decode[[]string](columnText(stmt, 5))
	found2 := ledgerStrMap(columnText(stmt, 6))
	if found2 == nil {
		found2 = new(rt.Map[string, string]{})
	}
	ctx := LedgerContext{Root: root, Sdir: sdir, Slug: slug, Refs: *found, Producers: v2, Keys: *found2}
	v3 := columnText(stmt, 0)
	v4 := columnText(stmt, 1)
	found3 := ledgerStrMap(columnText(stmt, 2))
	if found3 == nil {
		found3 = new(rt.Map[string, string]{})
	}
	v5, _ := jsonx.Decode[rt.Map[string, float64]](columnText(stmt, 4))
	v6, _ := jsonx.Decode[[]string](columnText(stmt, 7))
	v7, err := ledgerProofRows(db, slug)
	if err != nil {
		return nil, err
	}
	v8, err := ledgerJudgeRows(db, slug)
	if err != nil {
		return nil, err
	}
	return new(LedgerSnapshot{Ctx: ctx, Goal: v3, VerifyCmd: v4, Gates: *found3, Thresholds: v5, Artifacts: v6, Proofs: v7, Judges: v8}), nil
}

func ledgerIncludes(inputs, required rt.Map[string, string]) bool {
	for _, key := range required.Keys() {
		found, ok := inputs.Get(key)
		if !ok {
			return false
		}
		v, ok2 := required.Get(key)
		if !ok2 {
			return false
		}
		if found != v {
			return false
		}
	}
	return true
}

func ledgerLockedMap(doc jsonx.Value, key string, expected rt.Map[string, string]) bool {
	raw, ok := doc.Get(key)
	if !ok {
		return false
	}
	found := ledgerStrMap(raw.Encode())
	if found == nil {
		return false
	}
	actual := *found
	return actual.Len() == expected.Len() && ledgerIncludes(actual, expected)
}

func ledgerLockMatches(doc jsonx.Value, state LedgerSnapshot) bool {
	if wsStateText(doc, "goal") != state.Goal || wsStateText(doc, "verify_cmd") != state.VerifyCmd {
		return false
	}
	if !ledgerLockedMap(doc, "gates", state.Gates) || !ledgerLockedMap(doc, "references", state.Ctx.Refs) || !ledgerLockedMap(doc, "trusted_pubkeys", state.Ctx.Keys) {
		return false
	}
	v, _ := doc.Get("thresholds")
	thresholds, err := jsonx.Decode[rt.Map[string, float64]](v.Encode())
	if err != nil {
		return false
	}
	if thresholds.Len() != state.Thresholds.Len() {
		return false
	}
	for _, key := range thresholds.Keys() {
		value, ok2 := thresholds.Get(key)
		if !ok2 {
			return false
		}
		v2, ok3 := state.Thresholds.Get(key)
		if !ok3 {
			return false
		}
		if value != v2 {
			return false
		}
	}
	v2, _ := doc.Get("required_producers")
	producers, err := jsonx.Decode[[]string](v2.Encode())
	if err != nil {
		return false
	}
	v3, _ := doc.Get("required_artifacts")
	artifacts, err := jsonx.Decode[[]string](v3.Encode())
	if err != nil {
		return false
	}
	return rt.Equal(producers, state.Ctx.Producers) && rt.Equal(artifacts, state.Artifacts)
}

func ledgerLockIntact(h *Host, state LedgerSnapshot) bool {
	path := nativeJoin(state.Ctx.Sdir, "contract-lock.json")
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return false
	}
	if info.Kind != sys.KindFile {
		return false
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return false
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return false
	}
	if !ledgerLockMatches(doc, state) {
		return false
	}
	for _, files := range []rt.Map[string, string]{rt.Clone(state.Gates), rt.Clone(state.Ctx.Refs)} {
		for _, rel := range files.Keys() {
			live, err := ledgerHash(h, state.Ctx.Root, rel)
			if err != nil {
				return false
			}
			v, _ := files.Get(rel)
			if live.Sha != v {
				return false
			}
		}
	}
	return true
}

func ledgerStatic(h *Host, root string) []SlopFinding {
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	opts := RewardOptions{Root: v, Primitives: true, Scratch: true}
	scripts, warnings := rewardScratch(h, opts.Root, true)
	changes := rewardChanges(h, opts, scripts)
	groups := rt.ParMap(h.Tasks, movedFiles(h, changes, changes.Changed), func(change MovedFile) []SlopFinding { return rewardFile(h, changes, change, opts) })
	var rows []SlopFinding
	for _, group := range groups {
		slopCollect(&rows, group)
	}
	slopCollect(&rows, rewardContracts(h, opts.Root))
	slopCollect(&rows, warnings)
	return rows
}

func ledgerStaticFailures(intact bool, findings []SlopFinding) []string {
	tampered := !intact
	serious := false
	for _, f := range findings {
		if f.Rule == "reward-hack-contract-tampered" {
			tampered = true
		}
		if f.Severity == "P0" || f.Severity == "P1" {
			serious = true
		}
	}
	var failed []string
	if tampered {
		failed = append(failed, "contract-locked-and-intact")
	}
	if serious {
		failed = append(failed, "zero-static-reward-hacks")
	}
	return failed
}

func ledgerTargets(state LedgerSnapshot) []string {
	if !(len(state.Artifacts) == 0) {
		return slices.Clone(state.Artifacts)
	}
	names := slices.Clone(state.Proofs.Keys())
	for _, key := range state.Judges.Keys() {
		if key != codeDiffSentinel && state.Proofs.Lookup(key) == nil {
			names = append(names, key)
		}
	}
	rt.Sort(names)
	return names
}

func ledgerProofOK(h *Host, ctx LedgerContext, proof LedgerProof, sha string) bool {
	if proof.ArtifactSha256 != sha || proof.SignatureScheme != "ed25519" {
		return false
	}
	receipt, err := ledgerHash(h, ctx.Root, proof.ReceiptPath)
	if err != nil {
		return false
	}
	if receipt.Sha != proof.ReceiptSha256 {
		return false
	}
	root, err := realPath(h, ctx.Root)
	if err != nil {
		return false
	}
	raw, err := h.Fs.ReadText(nativeJoin(root, proof.ReceiptPath))
	if err != nil {
		return false
	}
	if hex.EncodeToString(rt.SHA256([]byte(raw))) != receipt.Sha {
		return false
	}
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return false
	}
	if _, _, _, err := ledgerVerifyReceiptBound(doc, sha, ctx.Producers, ctx.Keys, new(ctx.Slug), new(rt.Clone(ctx.Refs))); err != nil {
		return false
	}
	found := ledgerStrMap(proof.InputsJSON)
	if found == nil {
		found = new(rt.Map[string, string]{})
	}
	inputs := *found
	return ledgerIncludes(inputs, ctx.Refs)
}

func ledgerCheckEvidence(h *Host, state LedgerSnapshot, targets *[]string) (bool, bool) {
	ctx := state.Ctx
	if len(*targets) == 0 {
		judge := state.Judges.Lookup(codeDiffSentinel)
		if state.Goal == "" && state.VerifyCmd == "" && judge == nil {
			return false, false
		}
		*targets = append(*targets, codeDiffSentinel)
		digest := ledgerCollectRepoCodeDiffDigest(h, ctx.Root)
		var approved bool
		if judge != nil {
			approved = ledgerReverify(h, ctx, *judge, digest)
		} else {
			approved = false
		}
		return len(ctx.Producers) == 0, approved
	}
	provenance := true
	approved := true
	for _, artifact := range *targets {
		live, err := ledgerHash(h, ctx.Root, artifact)
		if err != nil {
			provenance = false
			approved = false
			continue
		}
		if found := state.Proofs.Lookup(artifact); found != nil {
			if !ledgerProofOK(h, ctx, *found, live.Sha) {
				provenance = false
			}
		} else if !(len(ctx.Producers) == 0) {
			provenance = false
		}
		if found2 := state.Judges.Lookup(artifact); found2 != nil {
			if !ledgerReverify(h, ctx, *found2, live.Sha) {
				approved = false
			}
		} else {
			approved = false
		}
	}
	return provenance, approved
}

func ledgerVerdict(h *Host, root, slug string, stateDir *string) (jsonx.Value, error) {
	dir, err := ledgerDir(h, root, slug, stateDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := ledgerSnapshot(h, root, dir, slug)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v == nil {
		v2, err := jsonx.Parse(`{"verdict":"REWARD_GUARD_BLOCKED","slug":` + jsonx.Encode(slug) + `,"failed_gates":["contract-not-locked"]}`)
		if err != nil {
			v2 = jsonx.Value{}
		}
		return v2, nil
	}
	intact := ledgerLockIntact(h, *v)
	findings := ledgerStatic(h, root)
	failed := ledgerStaticFailures(intact, findings)
	targets := ledgerTargets(*v)
	provenance, approved := ledgerCheckEvidence(h, *v, &targets)
	if !provenance {
		failed = append(failed, "provenance-verified")
	}
	if !approved {
		failed = append(failed, "independent-judge-approved")
	}
	var verdict string
	if len(failed) == 0 {
		verdict = "REWARD_GUARD_PASSED"
	} else {
		verdict = "REWARD_GUARD_BLOCKED"
	}
	report := nativeJoin(dir, "REWARD_GUARD.md")
	body := `{"verdict":"` + verdict + `","slug":` + jsonx.Encode(slug) + ",\"artifacts_checked\":" + jsonx.Encode(targets) + ",\"static_findings\":" + strconv.Itoa(len(findings)) + ",\"failed_gates\":" + jsonx.Encode(failed) + ",\"report_md\":" + jsonx.Encode(report) + "}"
	v3, err := jsonx.Parse(body)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "could not encode reward verdict"}
	}
	return v3, nil
}

func ledgerReportFields(db int, slug string) (string, string, string, error) {
	stmt, err := prepareBound(db, "SELECT gates_json,references_json,thresholds_json FROM contracts WHERE slug=?1", []Param{ParamText{slug}})
	if err != nil {
		return "", "", "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return "", "", "", err
	}
	if !v {
		return "{}", "{}", "{}", nil
	}
	return columnText(stmt, 0), columnText(stmt, 1), columnText(stmt, 2), nil
}

func ledgerReportFiles(raw string) (int, string) {
	found := ledgerStrMap(raw)
	if found == nil {
		found = new(rt.Map[string, string]{})
	}
	files := *found
	if files.Len() == 0 {
		return 0, "(none)"
	}
	paths := slices.Clone(files.Keys())
	rt.Sort(paths)
	var parts []string
	for _, path := range paths {
		v, _ := files.Get(path)
		digest := firstChars(v, 10)
		parts = append(parts, "`"+path+"` (`"+digest+"`)")
	}
	return files.Len(), strings.Join(parts, ", ")
}

func ledgerReportText(slug string, verdict jsonx.Value, gates string, refs, thresholds string) string {
	ng, gateText := ledgerReportFiles(gates)
	nr, refText := ledgerReportFiles(refs)
	v, _ := verdict.Get("verdict")
	status := rt.Or(v.AsString(), "REWARD_GUARD_BLOCKED")
	text := "# Anti-Reward-Hacking Ledger (`" + slug + "`)\n\n- **Verdict:** `" + status + "`\n- **Locked gates (" + strconv.Itoa(ng) + "):** " + gateText + "\n- **Locked references (" + strconv.Itoa(nr) + "):** " + refText + "\n- **Locked thresholds:** `" + thresholds + "`\n"
	failures := rulesRows(verdict, "failed_gates")
	if !(len(failures) == 0) {
		var names []string
		for _, item := range failures {
			if found := item.AsString(); found != nil {
				names = append(names, *found)
			}
		}
		text += ("- **Blocking gates:** " + strings.Join(names, ", ") + "\n")
	}
	text += "\n"
	return text
}

func ledgerRender(h *Host, root, slug string, stateDir *string) (string, error) {
	dir, err := ledgerDir(h, root, slug, stateDir)
	if err != nil {
		return "", err
	}
	path := nativeJoin(dir, "REWARD_GUARD.md")
	verdict, err := ledgerVerdict(h, root, slug, stateDir)
	if err != nil {
		return "", err
	}
	db, err := ledgerDB(h, nativeJoin(dir, "reward-guard.db"))
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	gates, refs, thresholds, err := ledgerReportFields(db, slug)
	if err != nil {
		gates, refs, thresholds = "{}", "{}", "{}"
	}
	text := ledgerReportText(slug, verdict, gates, refs, thresholds)
	if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
		failure := err.(sys.IoError)
		return "", DbError{Message: gateMapError(failure.Kind)}
	}
	return path, nil
}
