package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ledgerDefaultKey string = "dfeb0e4e0f02ac7131d185f46299751d92f91aceb850e246fcd4a69d6d249bad"

var ledgerFakeProducers []string = []string{"local", "mock", "fake", "stub", "none", "todo", "manual", "primitive", "primitives", "blender-primitives", "synthetic-box"}

func ledgerCsv(items []string) []string {
	var out []string
	for _, item := range items {
		for _, raw := range rt.Split(item, ",") {
			part := rt.Trim(raw)
			if !(part == "") {
				out = append(out, part)
			}
		}
	}
	return out
}

func ledgerThresholds(items []string) (rt.Map[string, float64], error) {
	var out rt.Map[string, float64]
	for _, part := range ledgerCsv(items) {
		pair := rt.SplitN(part, "=", 2)
		if len(pair) != 2 {
			return rt.Map[string, float64]{}, DbError{Message: "threshold must be key=value, got " + simDebug(part)}
		}
		key := rt.Replace(rt.AsciiLower(rt.Trim(pair[0])), "-", "_")
		raw := rt.Trim(pair[1])
		value, err := rt.ParseFloat(raw)
		if err != nil {
			return rt.Map[string, float64]{}, DbError{Message: "invalid threshold number `" + key + "=" + raw + "`"}
		}
		if !rt.IsFinite(value) {
			return rt.Map[string, float64]{}, DbError{Message: "refusing non-finite threshold `" + key + "=" + raw + "` (reward-hacking guard)"}
		}
		// Only explicit minimums and the named lower-bound metrics have floors.
		// A bare upper bound, e.g. loss=0, remains legal.
		floor := rewardMetricFloor(key)
		minimum := strings.HasPrefix(key, "min_") || strings.HasPrefix(key, "minimum_") || strings.HasPrefix(key, "gate_min_")
		if (minimum || floor > 0.0001) && value < floor {
			return rt.Map[string, float64]{}, DbError{Message: "refusing sub-floor minimum threshold `" + key + "=" + rewardMetricText(value) + "` (< " + rewardMetricText(floor) + "; reward-hacking guard)"}
		}
		out.Insert(key, value)
	}
	return out, nil
}

func ledgerPubkeys(items []string) (rt.Map[string, string], error) {
	var out rt.Map[string, string]
	out.Insert("dgx-spark", ledgerDefaultKey)
	for _, part := range ledgerCsv(items) {
		pair := rt.SplitN(part, "=", 2)
		if len(pair) != 2 {
			return rt.Map[string, string]{}, DbError{Message: "trusted pubkey must be producer=hex64, got " + simDebug(part)}
		}
		producer := rt.Trim(pair[0])
		key := rt.AsciiLower(rt.Trim(pair[1]))
		if producer == "" || len(key) != 64 || !ledgerValidKey(key) {
			return rt.Map[string, string]{}, DbError{Message: "invalid or small-order Ed25519 pubkey for `" + producer + "`"}
		}
		out.Insert(producer, key)
	}
	return out, nil
}

func ledgerRequired(items []string, producers bool) ([]string, error) {
	var seen rt.Set[string]
	var out []string
	for _, part := range ledgerCsv(items) {
		if producers && slices.Contains(ledgerFakeProducers, rt.AsciiLower(part)) {
			return nil, DbError{Message: "required producer `" + part + "` cannot be a mock/primitive placeholder"}
		}
		var name string
		if producers {
			name = part
		} else {
			name = ledgerNorm(part)
		}
		if name == "" || seen.Has(name) {
			continue
		}
		seen.Insert(name)
		out = append(out, name)
	}
	rt.Sort(out)
	return out, nil
}

func ledgerContractHashes(h *Host, root string, items []string) (rt.Map[string, string], error) {
	var out rt.Map[string, string]
	for _, item := range ledgerCsv(items) {
		hash, err := ledgerHash(h, root, item)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		out.Insert(hash.Path, hash.Sha)
	}
	return out, nil
}

type LockedContract struct {
	Slug              string                  `json:"slug,required"`
	Goal              string                  `json:"goal,required"`
	VerifyCmd         string                  `json:"verify_cmd,required"`
	Gates             rt.Map[string, string]  `json:"gates,required"`
	References        rt.Map[string, string]  `json:"references,required"`
	Thresholds        rt.Map[string, float64] `json:"thresholds,required"`
	RequiredProducers []string                `json:"required_producers,required"`
	TrustedPubkeys    rt.Map[string, string]  `json:"trusted_pubkeys,required"`
	RequiredArtifacts []string                `json:"required_artifacts,required"`
	LockedAt          float64                 `json:"locked_at,required"`
}

func ledgerContract(h *Host, a LedgerArgs) (LockedContract, error) {
	gates, err := ledgerContractHashes(h, a.Root, a.Gates)
	if err != nil {
		return LockedContract{}, err
	}
	refs, err := ledgerContractHashes(h, a.Root, a.References)
	if err != nil {
		return LockedContract{}, err
	}
	thresholds, err := ledgerThresholds(a.Thresholds)
	if err != nil {
		return LockedContract{}, err
	}
	producers, err := ledgerRequired(a.RequiredProducers, true)
	if err != nil {
		return LockedContract{}, err
	}
	pubkeys, err := ledgerPubkeys(a.TrustedPubkeys)
	if err != nil {
		return LockedContract{}, err
	}
	artifacts, err := ledgerRequired(a.Artifacts, false)
	if err != nil {
		return LockedContract{}, err
	}
	now := float64(max(0, h.Clock.Wall().Ns/1000000000))
	return LockedContract{
		Slug:              a.Slug,
		Goal:              rt.Trim(a.Goal),
		VerifyCmd:         rt.Trim(a.VerifyCmd),
		Gates:             gates,
		References:        refs,
		Thresholds:        thresholds,
		RequiredProducers: producers,
		TrustedPubkeys:    pubkeys,
		RequiredArtifacts: artifacts,
		LockedAt:          now,
	}, nil
}

func ledgerLockJSON(raw string) (jsonx.Value, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "failed to encode contract"}
	}
	return v, nil
}

func ledgerStoreContract(db int, lock LockedContract, alreadyLocked, force bool) error {
	message := "contract `" + lock.Slug + "` is already locked; pass --force only with operator approval"
	if alreadyLocked && !force {
		return DbError{Message: message}
	}
	// Enforce first-writer wins in the insert itself. A preflight SELECT alone
	// leaves a race between concurrent lock-contract commands.
	sql := "INSERT INTO contracts(slug,goal_text,verify_cmd,gates_json,references_json,thresholds_json,required_producers_json,trusted_pubkeys_json,required_artifacts_json,created_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10) ON CONFLICT(slug) DO "
	if force {
		sql += "UPDATE SET goal_text=excluded.goal_text,verify_cmd=excluded.verify_cmd,gates_json=excluded.gates_json,references_json=excluded.references_json,thresholds_json=excluded.thresholds_json,required_producers_json=excluded.required_producers_json,trusted_pubkeys_json=excluded.trusted_pubkeys_json,required_artifacts_json=excluded.required_artifacts_json,created_at=excluded.created_at"
	} else {
		sql += "NOTHING"
	}
	v2 := ParamText{lock.Slug}
	v3 := ParamText{lock.Goal}
	v4 := ParamText{lock.VerifyCmd}
	v, err := ledgerLockJSON(jsonx.Encode(lock.Gates))
	if err != nil {
		return err
	}
	v6 := ParamText{orderedJSON(v)}
	v5, err := ledgerLockJSON(jsonx.Encode(lock.References))
	if err != nil {
		return err
	}
	v8 := ParamText{orderedJSON(v5)}
	v7, err := ledgerLockJSON(jsonx.Encode(lock.Thresholds))
	if err != nil {
		return err
	}
	v10 := ParamText{orderedJSON(v7)}
	v11 := ParamText{jsonx.Encode(lock.RequiredProducers)}
	v9, err := ledgerLockJSON(jsonx.Encode(lock.TrustedPubkeys))
	if err != nil {
		return err
	}
	if err := executeBound(db, sql, []Param{v2, v3, v4, v6, v8, v10, v11, ParamText{orderedJSON(v9)}, ParamText{jsonx.Encode(lock.RequiredArtifacts)}, ParamReal{lock.LockedAt}}); err != nil {
		return err
	}
	if SqliteChanges(db) == 0 {
		return DbError{Message: message}
	}
	return nil
}

func ledgerLock(h *Host, a LedgerArgs) (jsonx.Value, error) {
	dir, err := ledgerDir(h, a.Root, a.Slug, a.StateDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	dbPath := nativeJoin(dir, "reward-guard.db")
	path := nativeJoin(dir, "contract-lock.json")
	lock, err := ledgerContract(h, a)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := ledgerLockJSON(jsonx.Encode(lock))
	if err != nil {
		return jsonx.Value{}, err
	}
	payload := orderedJSON(v)
	db, err := ledgerDB(h, dbPath)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, _ := h.Fs.Exists(path)
	if err := ledgerStoreContract(db, lock, v2, a.Force); err != nil {
		failure := err.(DbError)
		SqliteClose(db)
		return jsonx.Value{}, DbError{Message: failure.Message}
	}
	SqliteClose(db)
	if err := h.Fs.WriteAtomic(path, []byte(prettyJSON(payload)+"\n")); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: gateMapError(failure.Kind)}
	}
	md, err := ledgerRender(h, a.Root, a.Slug, a.StateDir)
	if err != nil {
		return jsonx.Value{}, err
	}
	fields := payload[:len(payload)-1]
	v3, err := ledgerLockJSON(fields + ",\"db\":" + jsonx.Encode(dbPath) + ",\"lock_file\":" + jsonx.Encode(path) + ",\"report_md\":" + jsonx.Encode(md) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}
