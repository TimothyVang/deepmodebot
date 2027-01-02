package dmb

import (
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ledgerReceiptProducer(job jsonx.Value, allowed []string) (string, error) {
	host := rt.Trim(wsStateText(job, "host"))
	producer := rt.Trim(wsStateText(job, "producer"))
	if !(host == "") && !(producer == "") && host != producer {
		return "", DbError{Message: "receipt `host` (" + simDebug(host) + ") disagrees with `producer` (" + simDebug(producer) + ")"}
	}
	var name string
	if host == "" {
		name = producer
	} else {
		name = host
	}
	if name == "" || slices.Contains(ledgerFakeProducers, rt.AsciiLower(name)) {
		return "", DbError{Message: "receipt producer " + simDebug(name) + " is missing or a local/mock placeholder"}
	}
	if !(len(allowed) == 0) && !slices.Contains(allowed, name) {
		return "", DbError{Message: "receipt producer `" + name + "` is not in contract required_producers " + simDebugList(allowed)}
	}
	return name, nil
}

func ledgerReceiptBindings(job jsonx.Value, expected *string, locked *rt.Map[string, string]) error {
	slug := rt.Trim(wsStateText(job, "slug"))
	if expected != nil && !(slug == "") && slug != *expected {
		return DbError{Message: "receipt slug `" + slug + "` does not match contract slug `" + *expected + "`"}
	}
	if locked == nil {
		return nil
	}
	provided, _ := job.Get("input_refs_sha256")
	if !provided.IsObject() {
		return nil
	}
	keys := provided.Keys()
	if len(keys) == 0 {
		return nil
	}
	paths := slices.Clone(locked.Keys())
	rt.Sort(paths)
	for _, path := range paths {
		v2 := rt.AsciiLower(wsStateText(provided, path))
		v, _ := locked.Get(path)
		if v2 != rt.AsciiLower(v) {
			return DbError{Message: "receipt `input_refs_sha256` mismatches locked reference `" + path + "`"}
		}
	}
	return nil
}

func ledgerNonemptyArray(job jsonx.Value, key string) bool {
	v, _ := job.Get(key)
	if !v.IsList() {
		return false
	}
	items := v.Items()
	return len(items) > 0
}

func ledgerReceiptOutput(job jsonx.Value, sha string) (bool, error) {
	if !ledgerNonemptyArray(job, "comfy_prompt_ids") && wsStateText(job, "studio_runner") == "" {
		return false, DbError{Message: "receipt has neither comfy_prompt_ids nor studio_runner"}
	}
	v, _ := job.Get("raw_spark_outputs")
	outputs := simShardValues(v)
	if !ledgerNonemptyArray(job, "model_checkpoints") || len(outputs) == 0 {
		return false, DbError{Message: "receipt is missing model_checkpoints or raw_spark_outputs"}
	}
	wanted := rt.AsciiLower(sha)
	for _, output := range outputs {
		v2, _ := output.Get("sha256")
		if found := v2.AsString(); found != nil && rt.AsciiLower(*found) == wanted {
			return true, nil
		}
	}
	return false, nil
}

func ledgerReceiptSignature(job jsonx.Value, producer, id string, pubkeys rt.Map[string, string]) error {
	signature := rt.Trim(wsStateText(job, "receipt_ed25519_sig"))
	if signature == "" {
		return DbError{Message: "receipt job `" + id + "` lacks a verifiable Ed25519 signature (unauthenticated provenance rejected)"}
	}
	key, ok := pubkeys.Get(producer)
	if !ok {
		return DbError{Message: "no trusted Ed25519 public key configured for producer `" + producer + "`"}
	}
	if ledgerVerify(key, ledgerReceiptPayload(job, false), signature) {
		return nil
	}
	// Legacy signatures are eligible only if all binding fields are absent.
	v, v2 := job.Get("producer")
	ok2 := rt.TryOK(v, v2, rt.NotFound{}).Err == nil
	if !ok2 {
		v3, v4 := job.Get("slug")
		ok2 = rt.TryOK(v3, v4, rt.NotFound{}).Err == nil
	}
	ok3 := ok2
	if !ok3 {
		v5, v6 := job.Get("input_refs_sha256")
		ok3 = rt.TryOK(v5, v6, rt.NotFound{}).Err == nil
	}
	bound := ok3
	if !bound && ledgerVerify(key, ledgerReceiptPayload(job, true), signature) {
		return nil
	}
	return DbError{Message: "Ed25519 signature verification FAILED for receipt job `" + id + "`"}
}

func ledgerVerifyReceiptBound(data jsonx.Value, sha string, allowed []string, pubkeys rt.Map[string, string], expected *string, locked *rt.Map[string, string]) (string, string, string, error) {
	list, _ := data.Get("jobs")
	var jobs []jsonx.Value
	if list.IsList() {
		jobs = simShardValues(list)
	} else {
		jobs = []jsonx.Value{data}
	}
	malformed := DbError{Message: "receipt JSON contains no valid job entries"}
	if len(jobs) == 0 {
		return "", "", "", malformed
	}
	for _, job := range jobs {
		if !job.IsObject() {
			return "", "", "", malformed
		}
	}
	first := ""
	firstID := ""
	matched := false
	for _, job2 := range jobs {
		producer, err := ledgerReceiptProducer(job2, allowed)
		if err != nil {
			return "", "", "", err
		}
		if err := ledgerReceiptBindings(job2, expected, locked); err != nil {
			return "", "", "", err
		}
		id := rt.Trim(wsStateText(job2, "job_id"))
		if len(id) < 4 {
			return "", "", "", DbError{Message: "receipt job_id is missing or malformed"}
		}
		v, err := ledgerReceiptOutput(job2, sha)
		if err != nil {
			return "", "", "", err
		}
		if v {
			matched = true
		}
		if err := ledgerReceiptSignature(job2, producer, id, pubkeys); err != nil {
			return "", "", "", err
		}
		if first == "" {
			first = producer
			firstID = id
		}
	}
	if !matched {
		prefixValue := sha[:rt.FloorCharBoundary(sha, min(len(sha), 12))]
		return "", "", "", DbError{Message: "artifact SHA-256 `" + prefixValue + "...` does not match any `raw_spark_outputs[*].sha256` in receipt"}
	}
	return first, firstID, "ed25519", nil
}

func ledgerVerifyReceipt(data jsonx.Value, sha string, allowed []string, pubkeys rt.Map[string, string]) (string, string, string, error) {
	v, v2, v3, err := ledgerVerifyReceiptBound(data, sha, allowed, pubkeys, nil, nil)
	if err != nil {
		return "", "", "", err
	}
	return v, v2, v3, nil
}

func ledgerReceiptContract(db int, slug string, inputs rt.Map[string, string]) ([]string, rt.Map[string, string], rt.Map[string, string], error) {
	stmt, err := prepareBound(db, "SELECT required_producers_json, trusted_pubkeys_json, references_json FROM contracts WHERE slug = ?1", []Param{ParamText{slug}})
	if err != nil {
		return nil, rt.Map[string, string]{}, rt.Map[string, string]{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return nil, rt.Map[string, string]{}, rt.Map[string, string]{}, err
	}
	if !v {
		return nil, rt.Map[string, string]{}, rt.Map[string, string]{}, DbError{Message: "contract `" + slug + "` not found; run lock-contract first"}
	}
	producers, _ := jsonx.Decode[[]string](columnText(stmt, 0))
	pubkeys, _ := jsonx.Decode[rt.Map[string, string]](columnText(stmt, 1))
	locked, _ := jsonx.Decode[rt.Map[string, string]](columnText(stmt, 2))
	var missing []string
	for _, path := range slices.Clone(locked.Keys()) {
		ok3 := !inputs.Has(path)
		if !ok3 {
			v2, _ := inputs.Get(path)
			v3, _ := locked.Get(path)
			ok3 = v2 != v3
		}
		if ok3 {
			missing = append(missing, path)
		}
	}
	if !(len(missing) == 0) {
		rt.Sort(missing)
		return nil, rt.Map[string, string]{}, rt.Map[string, string]{}, DbError{Message: "provenance receipt skipped or mismatched locked reference inputs: " + simDebugList(missing)}
	}
	return producers, pubkeys, locked, nil
}

const ledgerUpsertReceipt string = "INSERT INTO provenance_receipts(slug,artifact_path,artifact_sha256,artifact_bytes,raw_sha256,producer,job_id,receipt_path,receipt_sha256,signature_scheme,inputs_json,notes,created_at) VALUES (?1,?2,?3,?4,?3,?5,?6,?7,?8,?9,?10,?11,?12) ON CONFLICT(slug,artifact_path) DO UPDATE SET artifact_sha256=excluded.artifact_sha256,artifact_bytes=excluded.artifact_bytes,raw_sha256=excluded.raw_sha256,producer=excluded.producer,job_id=excluded.job_id,receipt_path=excluded.receipt_path,receipt_sha256=excluded.receipt_sha256,signature_scheme=excluded.signature_scheme,inputs_json=excluded.inputs_json,notes=excluded.notes,created_at=excluded.created_at"

func ledgerProvenance(h *Host, a LedgerArgs) (_ jsonx.Value, err error) {
	dir, err := ledgerDir(h, a.Root, a.Slug, a.StateDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	artifact, err := ledgerHash(h, a.Root, a.Artifact)
	if err != nil {
		return jsonx.Value{}, err
	}
	receipt, err := ledgerHash(h, a.Root, a.Receipt)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := realPath(h, a.Root)
	if err != nil {
		v = a.Root
	}
	path := nativeJoin(v, receipt.Path)
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "read receipt `" + receipt.Path + "`: cannot read UTF-8 text"}
	}
	if hex.EncodeToString(rt.SHA256([]byte(text))) != receipt.Sha {
		return jsonx.Value{}, DbError{Message: "receipt `" + receipt.Path + "` changed while reading"}
	}
	data, err := jsonx.Parse(text)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid JSON in receipt `" + receipt.Path + "`: invalid JSON"}
	}
	inputs, err := ledgerContractHashes(h, a.Root, a.Inputs)
	if err != nil {
		return jsonx.Value{}, err
	}
	var result rt.Map[string, string]
	{
		err := func() (err error) {
			db, err := ledgerDB(h, nativeJoin(dir, "reward-guard.db"))
			if err != nil {
				return err
			}
			defer func() {
				SqliteClose(db)
			}()
			// Keep the producer policy and the provenance update in one transaction.
			if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					_ = execute(db, "ROLLBACK")
				}
			}()
			allowed, pubkeys, locked, err := ledgerReceiptContract(db, a.Slug, inputs)
			if err != nil {
				return err
			}
			producer, id, scheme, err := ledgerVerifyReceiptBound(data, artifact.Sha, allowed, pubkeys, new(a.Slug), new(locked))
			if err != nil {
				return err
			}
			refs, err := jsonx.Parse(jsonx.Encode(inputs))
			if err != nil {
				return DbError{Message: "invalid inputs JSON"}
			}
			if err := executeBound(db, ledgerUpsertReceipt, []Param{ParamText{a.Slug}, ParamText{artifact.Path}, ParamText{artifact.Sha}, ParamInteger{int64(artifact.Size)}, ParamText{producer}, ParamText{id}, ParamText{receipt.Path}, ParamText{receipt.Sha}, ParamText{scheme}, ParamText{orderedJSON(refs)}, ParamText{rt.Trim(a.Notes)}, ParamReal{float64(h.Clock.Wall().Ns / 1000000000)}}); err != nil {
				return err
			}
			if err := execute(db, "COMMIT"); err != nil {
				return err
			}
			result.Insert("producer", producer)
			result.Insert("job_id", id)
			result.Insert("signature_scheme", scheme)
			return nil
		}()
		if err != nil {
			return jsonx.Value{}, err
		}
	}
	if _, err := ledgerRender(h, a.Root, a.Slug, a.StateDir); err != nil {
		return jsonx.Value{}, err
	}
	result.Insert("slug", a.Slug)
	result.Insert("artifact", artifact.Path)
	result.Insert("artifact_sha256", artifact.Sha)
	result.Insert("receipt", receipt.Path)
	v2, err := jsonx.Parse(jsonx.Encode(result))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid provenance JSON"}
	}
	return v2, nil
}
