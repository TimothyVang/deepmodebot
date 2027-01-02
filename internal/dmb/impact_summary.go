package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func isumNotes(packet jsonx.Value) (rt.Map[string, jsonx.Value], error) {
	notes, _ := packet.Get("notes")
	if !notes.IsObject() {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: "expected effort notes"}
	}
	return decisionFields(notes), nil
}

func isumPacket(packet jsonx.Value) (jsonx.Value, error) {
	v, _ := packet.Get("rows")
	rows, err := impactSummaryArray(v, "expected impact rows")
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := isumNotes(packet)
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := isumArm(rows, v2)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func impactSummary(h *Host, root string, packet jsonx.Value) (jsonx.Value, error) {
	v, v2 := packet.Get("effort_note")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if err := isumWriteEffort(h, wsReal(h, root), packet, result.Value); err != nil {
			return jsonx.Value{}, err
		}
		return jsonx.Value{}, nil
	}
	v3, v4 := packet.Get("evidence_source")
	if result2 := rt.TryOK(v3, v4, rt.NotFound{}); result2.Err == nil {
		v5, err := isumDisk(h, wsReal(h, root), packet, result2.Value)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v5, nil
	}
	seed, _ := packet.Get("seed")
	v6, v7 := packet.Get("manifest_cases")
	if result3 := rt.TryOK(v6, v7, rt.NotFound{}); result3.Err == nil {
		v8, v9 := packet.Get("expected_plan_json")
		if result4 := rt.TryOK(v8, v9, rt.NotFound{}); result4.Err == nil {
			v10, _ := packet.Get("pinned")
			if _, err := isumValidate(result4.Value, result3.Value, v10); err != nil {
				return jsonx.Value{}, err
			}
			return jsonx.Value{}, nil
		}
		v11, err := isumManifest(result3.Value, seed)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v11, nil
	}
	v10, v12 := packet.Get("plan")
	if result4 := rt.TryOK(v10, v12, rt.NotFound{}); result4.Err == nil {
		v13, _ := packet.Get("records")
		records, err := impactSummaryArray(v13, "expected impact attempts")
		if err != nil {
			return jsonx.Value{}, err
		}
		binding := reviewScoreDigest(result4.Value)
		v14, v15 := packet.Get("notes")
		if rt.TryOK(v14, v15, rt.NotFound{}).Err == nil {
			v16, err := isumNotes(packet)
			if err != nil {
				return jsonx.Value{}, err
			}
			v17, err := isumReport(result4.Value, records, v16, binding)
			if err != nil {
				return jsonx.Value{}, err
			}
			return v17, nil
		}
		indexes, err := isumIndexes(result4.Value, records, binding)
		if err != nil {
			return jsonx.Value{}, err
		}
		v18, err := jsonx.Parse(jsonx.Encode(indexes))
		if err != nil {
			v18 = jsonx.Value{}
		}
		return v18, nil
	}
	v16, v17 := packet.Get("assignment_tasks")
	if result5 := rt.TryOK(v16, v17, rt.NotFound{}); result5.Err == nil {
		v19, err := impactSummaryArray(result5.Value, "expected assignment tasks")
		if err != nil {
			return jsonx.Value{}, err
		}
		v20, err := impactAssignments(v19, seed)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v20, nil
	}
	var results []jsonx.Value
	v21, v22 := packet.Get("token_groups")
	if result6 := rt.TryOK(v21, v22, rt.NotFound{}); result6.Err == nil {
		v23, err := impactSummaryArray(result6.Value, "expected token groups")
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, group := range v23 {
			v24, err := isumTokens(group)
			if err != nil {
				return jsonx.Value{}, err
			}
			results = append(results, v24)
		}
		return tourRows(results), nil
	}
	v24, v25 := packet.Get("batch")
	if result7 := rt.TryOK(v24, v25, rt.NotFound{}); result7.Err == nil {
		v26, err := impactSummaryArray(result7.Value, "expected summary batch")
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, item := range v26 {
			v27, err := isumPacket(item)
			if err != nil {
				return jsonx.Value{}, err
			}
			results = append(results, v27)
		}
		return tourRows(results), nil
	}
	v27, err := isumPacket(packet)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v27, nil
}
