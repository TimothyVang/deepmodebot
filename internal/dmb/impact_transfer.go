package dmb

import (
	"encoding/hex"
	"math"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const transferTtl int = 604800

func transferLane(lane string) bool {
	return ciIn([]string{"general", "backend", "frontend", "data", "infrastructure", "security"}, lane)
}

func transferTaxonomy(lesson string) (string, int, string, error) {
	switch lesson {
	case "boundary-validation":
		return "invalid_inputs_rejected", 1, "Validate untrusted inputs at the boundary and test rejected inputs.", nil
	case "state-invariants":
		return "invalid_transitions_rejected", 1, "State explicit invariants and test invalid state transitions.", nil
	case "regression-oracle":
		return "counterexamples_detected", 1, "Preserve a failing counterexample and run its independent regression oracle.", nil
	case "resource-lifecycle":
		return "resources_outstanding", 0, "Bound resource use and test cleanup on failure paths.", nil
	case "deterministic-replay":
		return "replay_mismatches", 0, "Use deterministic inputs and replay the regression before accepting changes.", nil
	default:
		return "", 0, "", UsageError{Message: "ValueError"}
	}
}

func transferProject(h *Host, path string) (string, error) {
	resolved, err := h.Fs.Resolve(path)
	if err != nil {
		return "", UsageError{Message: "FileNotFoundError"}
	}
	if !wsIsDir(h, path) {
		return "", UsageError{Message: "ValueError"}
	}
	canonical := stripWinNamespace(resolved)
	if sys.Target() == sys.Windows {
		canonical = httpCatalogLower(rt.Replace(canonical, "/", "\\"))
	}
	return hex.EncodeToString(rt.SHA256([]byte(canonical))), nil
}

func transferBytes(h *Host, path string, limit int) ([]byte, error) {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return nil, UsageError{Message: "FileNotFoundError"}
	}
	if meta.Kind != sys.KindFile || meta.Len > limit {
		return nil, UsageError{Message: "ValueError"}
	}
	fd, err := h.Fs.Open(path, sys.OpenReadNonBlockNoFollow)
	if err != nil {
		return nil, UsageError{Message: "OSError"}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	data := []byte(nil)
	for len(data) <= limit {
		n, err := h.Fs.ReadSomeMax(fd, &data, limit+1-len(data))
		if err != nil {
			return nil, UsageError{Message: "OSError"}
		}
		if n == 0 {
			return data, nil
		}
	}
	return nil, UsageError{Message: "ValueError"}
}

func transferFile(h *Host, path string, limit int) (jsonx.Value, error) {
	raw, err := transferBytes(h, path, limit)
	if err != nil {
		return jsonx.Value{}, err
	}
	text, err := rt.Text(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "UnicodeDecodeError"}
	}
	v, err := jsonx.Parse(text)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "JSONDecodeError"}
	}
	return v, nil
}

func transferKey(h *Host, store string) ([]byte, error) {
	key, err := transferBytes(h, wsReal(h, store)+".key", 32)
	if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, UsageError{Message: "ValueError"}
	}
	return key, nil
}

func transferValidate(bundle jsonx.Value, now int) error {
	if !bundle.IsObject() {
		return UsageError{Message: "ValueError"}
	}
	keys := bundle.Keys()
	if len(keys) != 11 {
		return UsageError{Message: "ValueError"}
	}
	for _, field := range []string{"version", "confirmed", "green", "threshold"} {
		v, _ := bundle.Get(field)
		if !rt.Equal(v.AsInt(), new(1)) {
			return UsageError{Message: "ValueError"}
		}
	}
	for _, field2 := range []string{"receipt", "signature"} {
		if !e2eHex64(rt.Or(hookString(bundle, field2), "")) {
			return UsageError{Message: "ValueError"}
		}
	}
	if _, _, _, err := transferTaxonomy(rt.Or(hookString(bundle, "lesson"), "")); err != nil {
		return err
	}
	v, _ := bundle.Get("assertions")
	count := rt.Or(v.AsInt(), 0)
	if !transferLane(rt.Or(hookString(bundle, "lane"), "")) || count < 1 || count > 64 {
		return UsageError{Message: "ValueError"}
	}
	v2, _ := bundle.Get("issued")
	issued := rt.Or(v2.AsInt(), math.MaxInt)
	v3, _ := bundle.Get("expires")
	expires := rt.Or(v3.AsInt(), 0)
	if issued > now || expires <= now || expires-issued != transferTtl {
		return UsageError{Message: "ValueError"}
	}
	return nil
}

func transferAuthenticated(key []byte, packet jsonx.Value, seal string) bool {
	if !e2eHex64(seal) {
		return false
	}
	tag, err := rt.HexDecode(seal)
	if err != nil {
		return false
	}
	return rt.HMACVerify(key, []byte(impactCanonical(packet, false, false)), tag)
}

func transferAdvice(db int, key []byte, recipient, lane string, now int) ([]string, error) {
	v, err := scalar(db, "PRAGMA user_version")
	if err != nil {
		return nil, err
	}
	if v != 1 {
		return nil, UsageError{Message: "ValueError"}
	}
	stmt, err := prepareBound(db, "SELECT receipt,payload,seal FROM accepted WHERE project=?", []Param{ParamText{recipient}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var lessons []string
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v2 {
			break
		}
		bundle, err := jsonx.Parse(columnText(stmt, 1))
		if err != nil {
			continue
		}
		if rt.TryUnit(transferValidate(bundle, now)).Err != nil {
			continue
		}
		if columnText(stmt, 0) != boardDisplay(bundle, "receipt", "") || !ciIn([]string{"general", lane}, boardDisplay(bundle, "lane", "")) {
			continue
		}
		signed := tourRows([]jsonx.Value{cockpitStr(recipient), bundle})
		if !transferAuthenticated(key, signed, columnText(stmt, 2)) {
			continue
		}
		name := boardDisplay(bundle, "lesson", "")
		_, _, text, err := transferTaxonomy(name)
		if err != nil {
			return nil, err
		}
		advice := name + ": " + text
		if !slices.Contains(lessons, advice) {
			lessons = append(lessons, advice)
		}
	}
	rt.Sort(lessons)
	return lessons, nil
}

func transferRecommend(h *Host, store string, project, lane string) ([]string, error) {
	if !transferLane(lane) {
		return nil, UsageError{Message: "ValueError"}
	}
	if rt.Try(h.Fs.Lstat(store)).Err != nil {
		return []string{}, nil
	}
	recipient, err := transferProject(h, project)
	if err != nil {
		return nil, err
	}
	now := int(h.Clock.Wall().Ns / 1000000000)
	v3, err := func() ([]string, error) {
		db, err := openDB(store, true)
		if err != nil {
			return nil, err
		}
		defer func() {
			SqliteClose(db)
		}()
		v, err := transferKey(h, store)
		if err != nil {
			return nil, err
		}
		v2, err := transferAdvice(db, v, recipient, lane, now)
		if err != nil {
			return nil, err
		}
		return v2, nil
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			return nil, UsageError{Message: impactFailureError(failure.Message)}
		default:
			return nil, err
		}
	}
	return v3, nil
}
