package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func impactPreflightTask(h *Host, root, relative string, task jsonx.Value, image string) (jsonx.Value, error) {
	dir, err := workflowInside(h, root, relative)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := freezeNewDir(h, dir); err != nil {
		return jsonx.Value{}, err
	}
	var controls []OutcomeTap
	var errorsValue []string
	for _, label := range []string{"original", "reference"} {
		folder := nativeJoin(dir, label)
		if err := freezeNewDir(h, folder); err != nil {
			return jsonx.Value{}, err
		}
		start := h.Clock.Now()
		var result jsonx.Value
		subject := rt.Try2(impactControlGrade(h, root, relative+"/"+label, task, image, label == "reference"))
		if subject.Err == nil {
			controls = append(controls, subject.Value.B)
			fields := decisionFields(subject.Value.A)
			fields.Remove("verification_seconds")
			result = rulesObj(fields)
		} else if subject.Err != nil {
			if failure, ok := subject.Err.(UsageError); ok {
				errorsValue = append(errorsValue, label+": "+failure.Message)
				result = impactBlocked(failure.Message)
			}
		}
		if err := impactPublishMarker(h, folder, "result.json", tourPut(result, "wall_seconds", impactElapsed(h, start)), ""); err != nil {
			return jsonx.Value{}, err
		}
	}
	if !(len(errorsValue) == 0) {
		return jsonx.Value{}, UsageError{Message: strings.Join(errorsValue, "; ")}
	}
	verdict, err := impactControl(boardDisplay(task, "oracle", ""), controls[0], controls[1])
	if err != nil {
		return jsonx.Value{}, err
	}
	return tourPut(verdict, "status", cockpitStr("passed")), nil
}

func impactPreflight(h *Host, root string, frozen ImpactFrozen, image string) (jsonx.Value, error) {
	parent, err := workflowInside(h, frozen.Folder, "preflight")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pMkdir(h, parent); err != nil {
		return jsonx.Value{}, err
	}
	dir, err := freezeTemp(h, parent, "check")
	if err != nil {
		return jsonx.Value{}, err
	}
	session, err := rt.FileNameIn(rt.HostFlavor(), dir)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid preflight directory"}
	}
	start := h.Clock.Now()
	var results rt.Map[string, jsonx.Value]
	ok := true
	for _, id := range ompKeys(frozen.Cases) {
		task, err := impactTask(frozen, id)
		if err != nil {
			return jsonx.Value{}, err
		}
		relative := frozen.Relative + "/preflight/" + session + "/" + id
		verdict, err := impactPreflightTask(h, root, relative, task, image)
		if err != nil {
			switch failure := err.(type) {
			case UsageError:
				ok = false
				verdict = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("failed")}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}})
			}
		}
		results.Insert(id, verdict)
	}
	elapsed := impactElapsed(h, start)
	count := results.Len()
	summary := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "manifest", B: cockpitStr(frozen.Digest)}, rt.Tuple2[string, jsonx.Value]{A: "wall_seconds", B: elapsed}, rt.Tuple2[string, jsonx.Value]{A: "tasks", B: rulesObj(results)}})
	if err := impactPublishMarker(h, dir, "summary.json", summary, ""); err != nil {
		return jsonx.Value{}, err
	}
	if !ok || count == 0 {
		return jsonx.Value{}, UsageError{Message: "preflight failed; see " + dir}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "evidence", B: cockpitStr(dir)}, rt.Tuple2[string, jsonx.Value]{A: "tasks", B: cockpitNum(count)}, rt.Tuple2[string, jsonx.Value]{A: "wall_seconds", B: elapsed}}), nil
}
