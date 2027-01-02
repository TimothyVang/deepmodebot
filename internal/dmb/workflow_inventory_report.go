package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfInventoryFolders(h *Host, path string) ([]string, error) {
	entries, err := h.Fs.List(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return []string{}, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.NotDir {
			return []string{}, nil
		}
		if failure3, ok3 := err.(sys.IoError); ok3 {
			return nil, UsageError{Message: path + ": " + gateMapError(failure3.Kind)}
		}
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name)
	}
	if sys.Target() == sys.Windows {
		slices.SortStableFunc(names, func(a string, b string) int { return gatePathOrder(httpCatalogLower(a), httpCatalogLower(b)) })
	} else {
		rt.Sort(names)
	}
	return names, nil
}

func wfInventoryStatus(h *Host, root, path string, suite rt.Map[string, jsonx.Value]) (string, error) {
	if !fileExists(h, path) {
		return "pending", nil
	}
	result, err := wfLoad(h, path)
	if err != nil {
		return "", err
	}
	if err := wfVerifyResult(h, root, result, suite); err != nil {
		return "", err
	}
	return boardDisplay(result, "status", ""), nil
}

func wfInventoryCount(counts *rt.Map[string, int], key string) {
	n, _ := counts.Get(key)
	counts.Insert(key, n+1)
}

func wfInventoryCounts(counts rt.Map[string, int]) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(counts))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func wfInventoryJourneys(h *Host, root string, suite rt.Map[string, jsonx.Value]) (jsonx.Value, error) {
	runs := nativeJoin(root, ".scratch/workflows")
	var outcomes rt.Map[string, int]
	var byScenario rt.Map[string, []string]
	var invalid []jsonx.Value
	attempted := 0
	v, err := wfInventoryFolders(h, runs)
	if err != nil {
		return jsonx.Value{}, err
	}
	for _, name := range v {
		folder := nativeJoin(runs, name)
		meta := nativeJoin(folder, "run.json")
		if !fileExists(h, meta) {
			continue
		}
		v2, err := wfLoad(h, meta)
		if err != nil {
			return jsonx.Value{}, err
		}
		found := hookString(v2, "scenario")
		if found == nil {
			return jsonx.Value{}, UsageError{Message: meta + ": missing scenario"}
		}
		scenario := *found
		status, err := wfInventoryStatus(h, root, nativeJoin(folder, "result.json"), suite)
		if err != nil {
			switch failure := err.(type) {
			case UsageError:
				invalid = append(invalid, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "run", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}}))
				status = "invalid"
			}
		}
		attempted++
		wfInventoryCount(&outcomes, status)
		found2 := byScenario.Remove(scenario)
		if found2 == nil {
			found2 = new([]string{})
		}
		attemptsValue := *found2
		attemptsValue = append(attemptsValue, status)
		byScenario.Insert(scenario, attemptsValue)
	}
	defined := 0
	for _, id := range slices.Clone(suite.Keys()) {
		v2, _ := suite.Get(id)
		if boardDisplay(v2, "runner", "") == "local" {
			defined++
		}
	}
	var rate jsonx.Value = jsonx.Value{}
	if attempted > 0 {
		v2, _ := outcomes.Get("passed")
		rate = dlReal(float64(v2) / float64(attempted))
	}
	groups, err := jsonx.Parse(jsonx.Encode(byScenario))
	if err != nil {
		groups = jsonx.Value{}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "defined", B: cockpitNum(defined)}, rt.Tuple2[string, jsonx.Value]{A: "attempts_including_pending", B: cockpitNum(attempted)}, rt.Tuple2[string, jsonx.Value]{A: "outcomes", B: wfInventoryCounts(outcomes)}, rt.Tuple2[string, jsonx.Value]{A: "passed_per_attempt", B: rate}, rt.Tuple2[string, jsonx.Value]{A: "by_scenario", B: groups}, rt.Tuple2[string, jsonx.Value]{A: "invalid_evidence", B: tourRows(invalid)}}), nil
}

func workflowReport(h *Host, root string) (jsonx.Value, error) {
	inventory, suite, err := wfInventoryAndSuite(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	var dispositions rt.Map[string, int]
	var states rt.Map[string, int]
	for _, entry := range inventory.Entries {
		wfInventoryCount(&dispositions, entry.Disposition)
		wfInventoryCount(&states, entry.State)
	}
	coverage := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "total", B: cockpitNum(len(inventory.Entries))}, rt.Tuple2[string, jsonx.Value]{A: "dispositions", B: wfInventoryCounts(dispositions)}, rt.Tuple2[string, jsonx.Value]{A: "states", B: wfInventoryCounts(states)}})
	limits := "Mapping coverage is not a pass rate. Pending, failed and blocked attempts stay in the denominator. Linked outcome runs are reported by their own collector, not silently pooled here."
	v2 := rt.Tuple2[string, jsonx.Value]{A: "inventory", B: coverage}
	v, err := wfInventoryJourneys(h, root, suite)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "local_journeys", B: v}, rt.Tuple2[string, jsonx.Value]{A: "linked_outcome_tasks", B: modelList([]string{"billsplit", "kitty"})}, rt.Tuple2[string, jsonx.Value]{A: "limits", B: cockpitStr(limits)}}), nil
}
