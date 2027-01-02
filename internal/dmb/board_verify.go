package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type BoardProof struct {
	Passed  bool
	Score   int64
	Detail  string
	Receipt string
	Result  string
	Now     float64
}

func boardDemote(h *Host, row BoardSpec, reason string) BoardProof {
	var score int64
	if row.Score < 100 {
		score = min(row.Score, 75)
	} else {
		score = 50
	}
	detail := firstChars(reason, 200)
	result := `{"exit_code":1,"id":` + jsonx.Encode(row.ID) + ",\"output_tail\":" + jsonx.Encode(detail) + `,"passed":false,"score":` + strconv.FormatInt(score, 10) + "}"
	return BoardProof{Passed: false, Score: score, Detail: detail, Result: result, Now: boardNow(h)}
}

func proofTail(output string) string {
	if output == "" {
		return "(no output)"
	}
	i := len(output)
	n := 0
	for i > 0 && n < 600 {
		i--
		if output[i]&192 != 128 {
			n++
		}
	}
	return output[i:len(output)]
}

func boardRunProof(h *Host, root string, row BoardSpec, timeout int, evidence string, cache BoardCache) (BoardProof, error) {
	now := boardNow(h)
	if _, err := boardValidateCmd(row.ProofCmd); err != nil {
		return BoardProof{}, err
	}
	rc, output := boardEvidence(h, root, row.ProofKind, row.ProofCmd, timeout, cache)
	if rc == 0 && !cache.Cached && boardStamp(boardSnapshot(h, root, true), row) != row.CurrentProofSha {
		return boardDemote(h, row, "proof command failed (exit 1): tree changed during proof execution"), nil
	}
	tail := proofTail(output)
	if rc != 0 {
		return boardDemote(h, row, "proof command failed (exit "+strconv.Itoa(int(rc))+"): "+tail), nil
	}
	digest := hex.EncodeToString(rt.SHA256([]byte(output)))
	var scope string
	if row.CurrentProofSha == row.VerifiedTreeSha {
		scope = ""
	} else {
		scope = "\"proof_input_sha\":" + jsonx.Encode(row.CurrentProofSha) + ","
	}
	receipt := "{\"cmd\":" + jsonx.Encode(row.ProofCmd) + `,"exit_code":0,"kind":` + jsonx.Encode(row.ProofKind) + `,"output_sha256":"` + digest + `","output_tail":` + jsonx.Encode(tail) + "," + scope + "\"subchecks\":" + evidence + ",\"verified_at\":" + rt.ShowFloat(now) + "}"
	result := `{"exit_code":0,"id":` + jsonx.Encode(row.ID) + ",\"output_tail\":" + jsonx.Encode(tail) + `,"passed":true,"score":100}`
	return BoardProof{Passed: true, Score: 100, Detail: digest[:16], Receipt: receipt, Result: result, Now: now}, nil
}

func boardArtifactProof(h *Host, root string, row BoardSpec, args []string, evidence string) (BoardProof, error) {
	now := boardNow(h)
	if boardTree(h, root) != row.VerifiedTreeSha {
		return BoardProof{}, DbError{Message: "tree changed during proof execution"}
	}
	kind := row.ProofKind
	artifact := rt.Or(boardOption(args, "--artifact"), "")
	if kind == "artifact" && !(rt.Trim(artifact) == "") {
		return BoardProof{}, DbError{Message: "refusing --artifact override for locked artifact spec " + jsonx.Encode(row.ID) + " (locked target: " + jsonx.Encode(row.ProofCmd) + ")"}
	}
	var target string
	if rt.Trim(artifact) == "" {
		target = row.ProofCmd
	} else {
		target = artifact
	}
	path, err := boardContained(h, root, target)
	if err != nil {
		return BoardProof{}, err
	}
	missing := "artifact " + jsonx.Encode(target) + " does not exist or is empty"
	info, err := h.Fs.Stat(path)
	if err != nil {
		return BoardProof{}, DbError{Message: missing}
	}
	if info.Kind != sys.KindFile || info.Len == 0 {
		return BoardProof{}, DbError{Message: missing}
	}
	if rt.AsciiLower(rt.Trim(rt.Or(boardOption(args, "--critic-verdict"), ""))) != "approve" {
		return BoardProof{}, DbError{Message: kind + " proof requires --critic-verdict approve from a fresh verifier"}
	}
	notes := rt.Trim(rt.Or(boardOption(args, "--critic-notes"), ""))
	if len(notes) < 20 {
		return BoardProof{}, DbError{Message: kind + " proof requires --critic-notes of at least 20 chars"}
	}
	digest := boardDigest(h, path)
	if len(digest) != 64 {
		return BoardProof{}, DbError{Message: missing}
	}
	relative := boardNormalizeTarget(h, root, path)
	receipt := "{\"artifact\":" + jsonx.Encode(relative) + `,"artifact_sha256":"` + digest + `","critic_notes":` + jsonx.Encode(notes) + `,"critic_verdict":"approve","kind":` + jsonx.Encode(kind) + ",\"subchecks\":" + evidence + ",\"verified_at\":" + rt.ShowFloat(now) + "}"
	result := `{"artifact_sha256":"` + digest + `","id":` + jsonx.Encode(row.ID) + `,"passed":true,"score":100}`
	return BoardProof{Passed: true, Score: 100, Detail: digest[:16], Receipt: receipt, Result: result, Now: now}, nil
}

func boardProveRow(h *Host, root string, row BoardSpec, args []string, checks *[]BoardCheck, cache BoardCache) (BoardProof, error) {
	timeout, err := rt.ParseCount(rt.Or(boardOption(args, "--timeout"), ""))
	if err != nil {
		timeout = 1800
	}
	evidence, err := boardSubchecks(h, root, row, checks, timeout, cache)
	if err != nil {
		failure := err.(DbError)
		return boardDemote(h, row, failure.Message), nil
	}
	if row.ProofKind == "cmd" || row.ProofKind == "test" {
		v, err := boardRunProof(h, root, row, timeout, evidence, cache)
		if err != nil {
			return BoardProof{}, err
		}
		return v, nil
	}
	v2, err := boardArtifactProof(h, root, row, args, evidence)
	if err != nil {
		return BoardProof{}, err
	}
	return v2, nil
}

func boardStoreProof(db int, slug string, row BoardSpec, checks []BoardCheck, proof BoardProof) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	var action string
	if proof.Passed {
		action = "verify-pass"
	} else {
		action = "verify-fail"
	}
	var status string
	if proof.Passed {
		status = "verified"
	} else {
		status = "open"
	}
	var gap string
	if proof.Passed {
		gap = ""
	} else {
		gap = proof.Detail
	}
	var next string
	if proof.Passed {
		next = ""
	} else {
		next = "Fix failing proof for " + row.ID + " and re-run verify"
	}
	var hash string
	if proof.Passed {
		hash = boardReceiptDigest(slug, row, proof.Receipt)
	} else {
		hash = ""
	}
	var tree string
	if proof.Passed {
		tree = row.VerifiedTreeSha
	} else {
		tree = ""
	}
	sql := "UPDATE specs SET score=?1,status=?2,gap_to_100=?3,next_action=?4,proof_receipt=?5,receipt_sha256=?6,verified_tree_sha=?7,rounds=rounds+1,subchecks_json=?8,updated_at=?9 WHERE id=?10 AND proof_kind=?11 AND proof_cmd=?12 AND rounds=?13"
	if err := executeBound(db, sql, []Param{ParamInteger{proof.Score}, ParamText{status}, ParamText{gap}, ParamText{next}, ParamText{proof.Receipt}, ParamText{hash}, ParamText{tree}, ParamText{jsonx.Encode(checks)}, ParamReal{proof.Now}, ParamText{row.ID}, ParamText{row.ProofKind}, ParamText{row.ProofCmd}, ParamInteger{row.Rounds}}); err != nil {
		return err
	}
	if SqliteChanges(db) != 1 {
		return DbError{Message: "spec changed during proof execution"}
	}
	if err := executeBound(db, "INSERT INTO events (spec_id,action,score,detail,created_at) VALUES (?1,?2,?3,?4,?5)", []Param{ParamText{row.ID}, ParamText{action}, ParamInteger{proof.Score}, ParamText{proof.Detail}, ParamReal{proof.Now}}); err != nil {
		return err
	}
	if err := executeBound(db, "UPDATE boards SET updated_at=?1 WHERE slug=?2", []Param{ParamReal{proof.Now}, ParamText{slug}}); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func boardLock(h *Host, root string, wait int) (_ *sys.File, err error) {
	found := boardExistingDir(h, root)
	if found == nil {
		return nil, DbError{Message: "missing spec-rubric directory"}
	}
	dir := *found
	path := nativeJoin(dir, "verification.lock")
	canonical, _ := boardContained(h, root, path)
	if canonical != path {
		return nil, DbError{Message: "verification lock identity changed; restore the canonical lock path"}
	}
	fd, err := h.Fs.Open(path, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, DbError{Message: gateMapError(failure.Kind)}
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Close(fd)
		}
	}()
	start := h.Clock.Now()
	for {
		subject := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive))
		if subject.Err == nil {
			return fd, nil
		}
		errValue := subject.Err.(sys.IoError)
		elapsed := (h.Clock.Now() - start) / 1000000
		if errValue.Kind != sys.WouldBlock || elapsed >= wait*1000 {
			return nil, DbError{Message: "verification already active or lock unavailable: " + gateMapError(errValue.Kind)}
		}
		h.Clock.Sleep(time.Duration(int64(min(250, wait*1000-elapsed))) * time.Millisecond)
	}
}

func boardVerify(h *Host, root string, args []string) (byte, string, error) {
	slug, err := boardTarget(h, root, args)
	if err != nil {
		return 0, "", err
	}
	found := boardOption(args, "--id")
	if found == nil {
		return 0, "", DbError{Message: "--id is required"}
	}
	id := *found
	fd, err := boardLock(h, root, 0)
	if err != nil {
		return 0, "", err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	state, err := boardEvaluate(h, root, slug, false)
	if err != nil {
		return 0, "", err
	}
	if !state.LockOK {
		return 0, "", DbError{Message: "spec lock hash mismatch (specs were altered outside CLI)"}
	}
	for _, spec := range state.Specs {
		if spec.ID != id {
			continue
		}
		row := spec
		row.VerifiedTreeSha = state.CurrentTreeSha
		checks, err := jsonx.Decode[[]BoardCheck](row.Subchecks.Encode())
		if err != nil {
			return 0, "", DbError{Message: "invalid subchecks for " + id}
		}
		var seen *TestIntegrity
		v, err := boardProveRow(h, root, row, args, &checks, BoardCache{Cached: false})
		if err != nil {
			return 0, "", err
		}
		proof, err := boardHold(h, root, slug, row, v, &seen)
		if err != nil {
			return 0, "", err
		}
		{
			err := func() (err error) {
				db, err := boardOpen(h, root, slug)
				if err != nil {
					return err
				}
				defer func() {
					SqliteClose(db)
				}()
				if err := boardStoreProof(db, slug, row, checks, proof); err != nil {
					return err
				}
				return nil
			}()
			if err != nil {
				return 0, "", err
			}
		}
		v2, err := boardSync(h, root, slug)
		if err != nil {
			return 0, "", err
		}
		result, err := boardJSON(v2)
		if err != nil {
			return 0, "", err
		}
		var text string
		if slices.Contains(args, "--json") {
			text = prettyJSON("{\"board\":" + orderedJSON(result) + ",\"ok\":" + strconv.FormatBool(proof.Passed) + ",\"verify\":" + proof.Result + "}")
		} else {
			text = boardMarkdown(result)
		}
		var v3 byte
		if proof.Passed {
			v3 = 0
		} else {
			v3 = 1
		}
		return v3, text, nil
	}
	return 0, "", DbError{Message: "unknown spec id " + jsonx.Encode(id) + " in board " + jsonx.Encode(slug)}
}
