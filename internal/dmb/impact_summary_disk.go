package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func isumManifest(cases, seed jsonx.Value) (jsonx.Value, error) {
	if !cases.IsObject() {
		return jsonx.Value{}, UsageError{Message: "expected impact cases by ID"}
	}
	ids := ompKeys(cases)
	var tasks []jsonx.Value
	for _, id := range ids {
		tasks = append(tasks, cockpitStr(id))
	}
	assignments, err := impactAssignments(tasks, seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	var digests rt.Map[string, jsonx.Value]
	for _, id2 := range ids {
		found := hookString(cases, id2)
		if found == nil {
			return jsonx.Value{}, UsageError{Message: "expected canonical case JSON"}
		}
		data := *found
		digests.Insert(id2, cockpitStr(hex.EncodeToString(rt.SHA256([]byte(data)))))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "schema", B: cockpitNum(1)}, rt.Tuple2[string, jsonx.Value]{A: "seed", B: seed}, rt.Tuple2[string, jsonx.Value]{A: "cases", B: rulesObj(digests)}, rt.Tuple2[string, jsonx.Value]{A: "assignments", B: assignments}}), nil
}

func isumValidate(value jsonx.Value, cases, pinned jsonx.Value) (jsonx.Value, error) {
	changed := "changed corpus, runtime or assignments; start a fresh experiment"
	found := value.AsString()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: changed}
	}
	raw := *found
	if !rt.Equal(pinned.AsString(), new(hex.EncodeToString(rt.SHA256([]byte(raw))))) {
		return jsonx.Value{}, UsageError{Message: changed}
	}
	plan, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: changed}
	}
	ok2 := len(ompKeys(plan)) != 5
	if !ok2 {
		v, _ := plan.Get("schema")
		ok2 = !rt.Equal(v.AsInt(), new(1))
	}
	ok3 := ok2
	if !ok3 {
		v2, v3 := plan.Get("settings")
		ok3 = rt.TryOK(v2, v3, rt.NotFound{}).Err != nil
	}
	ok4 := ok3
	if !ok4 {
		v4, v5 := plan.Get("seed")
		ok4 = rt.TryOK(v4, v5, rt.NotFound{}).Err != nil
	}
	if ok4 {
		return jsonx.Value{}, UsageError{Message: changed}
	}
	v6, _ := plan.Get("seed")
	expected, err := isumManifest(cases, v6)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: changed}
	}
	for _, key := range []string{"cases", "assignments"} {
		v7, _ := plan.Get(key)
		v8, _ := expected.Get(key)
		if !evalJSONEqual(v7, v8) {
			return jsonx.Value{}, UsageError{Message: changed}
		}
	}
	return plan, nil
}

func isumPinned(h *Host, folder, prefixValue string) (jsonx.Value, error) {
	v, err := impactReadArtifact(h, folder, "digest.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	if v == nil {
		return jsonx.Value{}, UsageError{Message: "missing manifest pin"}
	}
	data := *v
	raw, err := rt.Text(data)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: prefixValue + "invalid UTF-8"}
	}
	v2, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: prefixValue + guardJSONError(raw, bad)}
	}
	return v2, nil
}

func isumBoundNote(raw string, digest, id string, started, note jsonx.Value) (jsonx.Value, error) {
	if hex.EncodeToString(rt.SHA256([]byte(raw))) != digest {
		return jsonx.Value{}, UsageError{Message: "impact plan does not match its pin"}
	}
	plan, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	v, _ := plan.Get("assignments")
	assignments, err := impactSummaryArray(v, "expected impact assignments")
	if err != nil {
		return jsonx.Value{}, err
	}
	var assignment jsonx.Value = jsonx.Value{}
	for _, row := range assignments {
		if !row.IsObject() {
			return jsonx.Value{}, UsageError{Message: "invalid assignment"}
		}
		if boardDisplay(row, "attempt", "") != id {
			continue
		}
		if assignment.IsObject() {
			return jsonx.Value{}, UsageError{Message: "duplicate pinned attempt ID"}
		}
		assignment = row
	}
	if !assignment.IsObject() {
		return jsonx.Value{}, UsageError{Message: "unknown attempt"}
	}
	if boardDisplay(started, "manifest", "") != digest || !impactContains(started, assignment) {
		return jsonx.Value{}, UsageError{Message: "started attempt does not match the pinned assignment"}
	}
	return tourPut(tourPut(note, "attempt", cockpitStr(id)), "manifest", cockpitStr(digest)), nil
}

func isumWriteEffort(h *Host, root string, packet, note jsonx.Value) error {
	if _, err := isumNote(note); err != nil {
		return err
	}
	run := boardDisplay(packet, "run_id", "")
	if !impactValidID(run) {
		return UsageError{Message: "invalid impact run ID"}
	}
	id := boardDisplay(packet, "attempt", "")
	if len(id) != 4 || !strings.HasPrefix(id, "a") {
		return UsageError{Message: "invalid impact attempt ID"}
	}
	for i := 1; i < 4; i++ {
		if id[i] < 48 || id[i] > 57 {
			return UsageError{Message: "invalid impact attempt ID"}
		}
	}
	relative := ".scratch/impact/" + run
	folder, err := impactEvidenceDirectory(h, root, relative+"/"+id)
	if err != nil {
		return err
	}
	v, err := impactReadObject(h, folder, "started.json")
	if err != nil {
		return err
	}
	if v == nil {
		return UsageError{Message: "missing started attempt"}
	}
	var started jsonx.Value = *v
	v2, err := isumPinned(h, nativeJoin(root, relative), "")
	if err != nil {
		return err
	}
	found := v2.AsString()
	if found == nil {
		return UsageError{Message: "expected a string"}
	}
	digest := *found
	found2 := hookString(packet, "expected_plan_json")
	if found2 == nil {
		return UsageError{Message: "missing pinned plan"}
	}
	raw := *found2
	data, err := isumBoundNote(raw, digest, id, started, note)
	if err != nil {
		return err
	}
	if err := impactPublishMarker(h, folder, "effort.json", data, "effort note"); err != nil {
		return err
	}
	return nil
}

func isumDisk(h *Host, root string, packet, source jsonx.Value) (jsonx.Value, error) {
	found := source.AsString()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "expected evidence run directory"}
	}
	dir := *found
	absolute, err := impactEvidenceDirectory(h, root, dir)
	if err != nil {
		return jsonx.Value{}, err
	}
	pin, err := isumPinned(h, absolute, "reading manifest pin: ")
	if err != nil {
		return jsonx.Value{}, err
	}
	cases, _ := packet.Get("manifest_cases")
	v, _ := packet.Get("expected_plan_json")
	plan, err := isumValidate(v, cases, pin)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := isumFrozenReport(h, root, ImpactFrozen{Relative: dir, Folder: absolute, Plan: plan, Cases: cases, Digest: rt.Or(pin.AsString(), "")})
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func isumFrozenReport(h *Host, root string, frozen ImpactFrozen) (jsonx.Value, error) {
	records, notes, err := impactTrialRows(h, root, frozen)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := isumReport(frozen.Plan, records, notes, frozen.Digest)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func impactTrialRows(h *Host, root string, frozen ImpactFrozen) ([]jsonx.Value, rt.Map[string, jsonx.Value], error) {
	settings, _ := frozen.Plan.Get("settings")
	v, v2 := settings.Get("mode")
	if rt.TryOK(v, v2, rt.NotFound{}).Err != nil {
		return nil, rt.Map[string, jsonx.Value]{}, UsageError{Message: "reading pinned report plan: missing field 'mode'"}
	}
	var oracles rt.Map[string, string]
	for _, id := range ompKeys(frozen.Cases) {
		raw := boardDisplay(frozen.Cases, id, "")
		item, err := jsonx.Parse(raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return nil, rt.Map[string, jsonx.Value]{}, UsageError{Message: guardJSONError(raw, bad)}
		}
		found := hookString(item, "oracle")
		if found == nil {
			return nil, rt.Map[string, jsonx.Value]{}, UsageError{Message: "missing field 'oracle'"}
		}
		oracle := *found
		oracles.Insert(id, oracle)
	}
	var attemptsValue []string
	entries, err := h.Fs.List(frozen.Folder)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, rt.Map[string, jsonx.Value]{}, UsageError{Message: "reading evidence directory: " + gateMapError(failure.Kind)}
	}
	for _, entry := range entries {
		if len(entry.Name) < 2 || entry.Name[1] < 48 || entry.Name[1] > 57 {
			continue
		}
		if strings.HasPrefix(entry.Name, "a") || sys.Target() == sys.Windows && strings.HasPrefix(entry.Name, "A") {
			attemptsValue = append(attemptsValue, entry.Name)
		}
	}
	rt.Sort(attemptsValue)
	var records []jsonx.Value
	var notes rt.Map[string, jsonx.Value]
	for _, name := range attemptsValue {
		row, effort, err := impactReadAttempt(h, root, nativeJoin(frozen.Relative, name), oracles)
		if err != nil {
			return nil, rt.Map[string, jsonx.Value]{}, err
		}
		if effort != nil {
			v3, err := isumID(row)
			if err != nil {
				return nil, rt.Map[string, jsonx.Value]{}, err
			}
			notes.Insert(v3, *effort)
		}
		records = append(records, row)
	}
	return records, notes, nil
}
