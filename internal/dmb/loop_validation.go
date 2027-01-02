package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var loopInventoryStatuses []string = []string{"included", "duplicate", "non_target", "blocked", "pending"}

var loopSeedStatuses []string = []string{"adopted", "superseded", "reference_only"}

var loopCoverageStatuses []string = []string{"exhausted", "blocked", "pending"}

var loopSmeGateValues []string = []string{"none", "required", "cleared"}

func loopLoadManifest(h *Host, arg string, root, label string) (string, jsonx.Value, error) {
	full := wsAbsolute(h, nativeJoin(root, arg))
	context := label + ": manifest path " + simDebug(arg)
	found := loopRelInsideRoot(h, full, root)
	if found == nil {
		return "", jsonx.Value{}, DbError{Message: context + " must live inside the project root"}
	}
	rel := *found
	if !fileExists(h, full) {
		return "", jsonx.Value{}, DbError{Message: context + " does not exist"}
	}
	if !loopAtOrInside(h, full, root) {
		return "", jsonx.Value{}, DbError{Message: context + " must live inside the project root"}
	}
	raw, err := loopReadText(h, full, label+": cannot read manifest "+simDebug(rel))
	if err != nil {
		return "", jsonx.Value{}, err
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return "", jsonx.Value{}, DbError{Message: label + ": invalid JSON in manifest " + simDebug(rel) + ": " + guardJSONError(raw, bad)}
	}
	if err := loopValidateManifestValue(data, label); err != nil {
		return "", jsonx.Value{}, err
	}
	return rel, data, nil
}

func loopTrim(item jsonx.Value, key string) string {
	return rt.Trim(boardDisplay(item, key, ""))
}

func loopValidateSeedLedger(ledger jsonx.Value, slicesValue rt.Set[string], label string) error {
	if loopTrim(ledger, "underlying_job") == "" {
		return DbError{Message: label + ": manifest 'seed_ledger' requires a non-empty 'underlying_job' string"}
	}
	v, _ := ledger.Get("candidates")
	if !v.IsList() {
		return DbError{Message: label + ": seed_ledger requires a 'candidates' array"}
	}
	rows := rulesRows(ledger, "candidates")
	var seen rt.Set[string]
	for i := range len(rows) {
		var item jsonx.Value = rows[i]
		id := loopTrim(item, "id")
		context := label + ": seed_ledger candidate #" + strconv.Itoa(i+1)
		if id == "" || loopTrim(item, "ref") == "" {
			return DbError{Message: context + " requires non-empty 'id' and 'ref' strings"}
		}
		if !slices.Contains(loopSeedStatuses, loopTrim(item, "status")) {
			return DbError{Message: context + " (" + id + ") 'status' must be one of " + strings.Join(loopSeedStatuses, ", ")}
		}
		if item.Lookup("pinned") != nil {
			v2, _ := item.Get("pinned")
			if v2.AsBool() == nil {
				return DbError{Message: context + " (" + id + ") 'pinned' must be a boolean"}
			}
		}
		if !seen.Insert(id) {
			return DbError{Message: label + ": duplicate seed_ledger candidate id " + simDebug(id)}
		}
	}
	for _, item := range rows {
		if err := loopValidateSuperseded(slicesValue, label, seen, item); err != nil {
			return err
		}
	}
	return nil
}

func loopValidateSuperseded(slicesValue rt.Set[string], label string, seen rt.Set[string], item jsonx.Value) error {
	if loopTrim(item, "status") != "superseded" {
		return nil
	}
	id := loopTrim(item, "id")
	quoted := simDebug(id)
	v2, _ := item.Get("pinned")
	if rt.Or(v2.AsBool(), false) {
		return DbError{Message: label + ": seed_ledger candidate " + quoted + " is pinned by the user and cannot be 'superseded'"}
	}
	target := loopTrim(item, "replaced_by")
	context := label + ": superseded seed_ledger candidate " + quoted
	if target == id || !(seen.Has(target) || slicesValue.Has(target)) {
		return DbError{Message: context + " requires 'replaced_by' naming another candidate or slice id"}
	}
	if loopTrim(item, "evidence") == "" {
		return DbError{Message: context + " requires non-empty 'evidence'"}
	}
	return nil
}

func loopAttempts(value jsonx.Value) bool {
	if value.IsNull() {
		return true
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			if rt.Trim(rt.Or(items[i].AsString(), "")) == "" {
				return false
			}
		}
		return true
	}
	return evalInteger(value) && rt.Or(value.AsInt64(), -1) >= 0
}

func loopBlockedFields(item jsonx.Value, context string) error {
	for _, key := range []string{"evidence", "unblock"} {
		if loopTrim(item, key) == "" {
			return DbError{Message: context + " status 'blocked' requires '" + key + "'"}
		}
	}
	v, _ := item.Get("attempts")
	if !loopAttempts(v) {
		return DbError{Message: context + " 'attempts' must be a non-negative integer or list of non-empty strings"}
	}
	return nil
}

func loopInventoryLink(item jsonx.Value, id, context string, slicesValue, included rt.Set[string]) error {
	v, v2 := item.Get("resolve_by_slice")
	if rt.TryOK(v, v2, rt.NotFound{}).Err == nil && (boardDisplay(item, "status", "") != "blocked" || !slicesValue.Has(loopTrim(item, "resolve_by_slice"))) {
		return DbError{Message: context + " 'resolve_by_slice' requires a blocked item and an existing slice id"}
	}
	subject := boardDisplay(item, "status", "")
	switch subject {
	case "duplicate":
		target := loopTrim(item, "duplicate_of")
		if target == "" {
			return DbError{Message: context + " status 'duplicate' requires 'duplicate_of'"}
		}
		if target == id {
			return DbError{Message: context + " cannot be a duplicate of itself"}
		}
		if !slicesValue.Has(target) && !included.Has(target) {
			return DbError{Message: context + " 'duplicate_of' " + simDebug(target) + " must match a slice or included inventory id"}
		}
	case "non_target":
		if loopTrim(item, "reason") == "" {
			return DbError{Message: context + " status 'non_target' requires a non-empty 'reason'"}
		}
	case "blocked":
		if err := loopBlockedFields(item, context); err != nil {
			return err
		}
	case "included":
		link := loopTrim(item, "slice")
		if link == "" {
			return DbError{Message: context + " status 'included' requires a non-empty 'slice' id"}
		}
		if !slicesValue.Has(link) {
			return DbError{Message: context + " 'slice' " + simDebug(link) + " must match a slice id"}
		}
	default:
	}
	return nil
}

func loopValidateInventory(data jsonx.Value, slicesValue rt.Set[string], label string) error {
	v, _ := data.Get("inventory")
	if !v.IsList() {
		return DbError{Message: label + ": manifest 'inventory' must be an array"}
	}
	rows := rulesRows(data, "inventory")
	var seen rt.Set[string]
	var included rt.Set[string]
	for i := range len(rows) {
		var item jsonx.Value = rows[i]
		context := label + ": inventory item #" + strconv.Itoa(i+1)
		if !item.IsObject() {
			return DbError{Message: context + " must be an object"}
		}
		id := loopTrim(item, "id")
		if id == "" {
			return DbError{Message: context + " requires a non-empty 'id' string"}
		}
		if !seen.Insert(id) {
			return DbError{Message: label + ": duplicate inventory id " + simDebug(id)}
		}
		if boardDisplay(item, "status", "") == "included" {
			included.Insert(id)
		}
		if !slices.Contains(loopInventoryStatuses, boardDisplay(item, "status", "")) {
			return DbError{Message: context + " (" + id + ") 'status' must be one of " + strings.Join(loopInventoryStatuses, ", ")}
		}
	}
	for i := range len(rows) {
		id := loopTrim(rows[i], "id")
		if err := loopInventoryLink(rows[i], id, label+": inventory item #"+strconv.Itoa(i+1)+" ("+id+")", slicesValue, included); err != nil {
			return err
		}
	}
	return nil
}

func loopRequirementIds(raw, label string) ([]string, error) {
	var ids []string
	var seen rt.Set[string]
	for _, token := range rt.Split(raw, ",") {
		id := rt.Trim(token)
		if id == "" || !seen.Insert(id) {
			return nil, DbError{Message: label + ": requirements must list unique, non-empty inventory IDs"}
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil, DbError{Message: label + ": requirements must not be empty"}
	}
	return ids, nil
}

func loopCheckRequirements(raw *string, manifest *jsonx.Value, label string) error {
	if manifest == nil {
		if raw != nil {
			return DbError{Message: label + ": requirements needs a manifest"}
		}
		return nil
	}
	rows := rulesRows(*manifest, "inventory")
	if raw == nil {
		if len(rows) == 0 {
			return nil
		}
		return DbError{Message: label + ": inventory needs 'requirements: id1, id2' in goal frontmatter; list the original requests before planning slices"}
	}
	required, err := loopRequirementIds(*raw, label)
	if err != nil {
		return err
	}
	var covered rt.Set[string]
	for _, row := range rows {
		status := boardDisplay(row, "status", "")
		if status == "included" || status == "blocked" || status == "pending" {
			covered.Insert(loopTrim(row, "id"))
		}
	}
	var missing []string
	for _, id := range required {
		if !covered.Has(id) {
			missing = append(missing, id)
		}
	}
	if !(len(missing) == 0) {
		return DbError{Message: label + ": missing or excluded requirements: " + strings.Join(missing, ", ") + "; mark each included, blocked or pending in inventory"}
	}
	return nil
}

func loopValidateSme(data jsonx.Value, context string) error {
	if data.Lookup("sme_gate") != nil && !slices.Contains(loopSmeGateValues, boardDisplay(data, "sme_gate", "")) {
		return DbError{Message: context + " 'sme_gate' must be one of " + strings.Join(loopSmeGateValues, ", ")}
	}
	return nil
}

func loopValidateCoverage(data jsonx.Value, label string) error {
	coverage, _ := data.Get("coverage")
	if len(rulesRows(data, "inventory")) == 0 {
		return DbError{Message: label + ": 'coverage' requires a non-empty 'inventory' of the collected items"}
	}
	sources := rulesRows(coverage, "sources")
	if len(sources) == 0 {
		return DbError{Message: label + ": coverage requires a non-empty 'sources' array"}
	}
	var seen rt.Set[string]
	for i := range len(sources) {
		id := loopTrim(sources[i], "id")
		status := loopTrim(sources[i], "status")
		context := label + ": coverage source #" + strconv.Itoa(i+1)
		if id == "" {
			return DbError{Message: context + " requires a non-empty 'id' string"}
		}
		if !slices.Contains(loopCoverageStatuses, status) {
			return DbError{Message: context + " (" + id + ") 'status' must be one of " + strings.Join(loopCoverageStatuses, ", ")}
		}
		if status != "pending" && loopTrim(sources[i], "evidence") == "" {
			return DbError{Message: context + " (" + id + ") status '" + status + "' requires non-empty 'evidence'"}
		}
		if !seen.Insert(id) {
			return DbError{Message: label + ": duplicate coverage source id " + simDebug(id)}
		}
	}
	v, _ := coverage.Get("sweeps")
	if !v.IsList() {
		return DbError{Message: label + ": coverage requires a 'sweeps' array"}
	}
	sweeps := rulesRows(coverage, "sweeps")
	for i := range len(sweeps) {
		valid := !(loopTrim(sweeps[i], "query") == "")
		for _, key := range []string{"new_sources", "new_items"} {
			count, _ := sweeps[i].Get(key)
			if !evalInteger(count) || count.AsInt() == nil {
				valid = false
			}
		}
		if !valid {
			return DbError{Message: label + ": coverage sweep #" + strconv.Itoa(i+1) + " requires a 'query' string and non-negative integer 'new_sources' and 'new_items'"}
		}
	}
	artifacts := loopTrim(coverage, "artifacts")
	if artifacts != "required" && artifacts != "none" {
		return DbError{Message: label + ": coverage 'artifacts' must be 'required' or 'none'"}
	}
	return nil
}

func loopValidateManifestValue(data jsonx.Value, label string) error {
	if !data.IsObject() {
		return DbError{Message: label + ": manifest must be a JSON object"}
	}
	if loopTrim(data, "product") == "" {
		return DbError{Message: label + ": manifest requires a non-empty 'product' string"}
	}
	if err := loopValidateSme(data, label+": manifest"); err != nil {
		return err
	}
	slicesValue := rulesRows(data, "slices")
	if len(slicesValue) == 0 {
		return DbError{Message: label + ": manifest requires a non-empty 'slices' array"}
	}
	var seen rt.Set[string]
	for i := range len(slicesValue) {
		var item jsonx.Value = slicesValue[i]
		context := label + ": slice #" + strconv.Itoa(i+1)
		if !item.IsObject() {
			return DbError{Message: context + " must be an object"}
		}
		for _, key := range []string{"id", "title", "check"} {
			if loopTrim(item, key) == "" {
				return DbError{Message: context + " requires a non-empty '" + key + "' string"}
			}
		}
		id := loopTrim(item, "id")
		if !seen.Insert(id) {
			return DbError{Message: label + ": duplicate slice id " + simDebug(id)}
		}
		if item.Lookup("sprint") != nil {
			v, _ := item.Get("sprint")
			if rt.Or(v.AsInt64(), 0) < 1 {
				return DbError{Message: context + " (" + id + ") 'sprint' must be a positive integer"}
			}
		}
		if err := loopValidateSme(item, context+" ("+id+")"); err != nil {
			return err
		}
	}
	v, v2 := data.Get("seed_ledger")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if err := loopValidateSeedLedger(result.Value, seen, label); err != nil {
			return err
		}
	}
	if data.Lookup("inventory") != nil {
		if err := loopValidateInventory(data, seen, label); err != nil {
			return err
		}
	}
	v3, _ := data.Get("coverage")
	if !v3.IsNull() {
		if err := loopValidateCoverage(data, label); err != nil {
			return err
		}
	}
	return nil
}
