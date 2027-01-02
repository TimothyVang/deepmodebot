package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type WfEntry struct {
	ID           string        `json:"id,required"`
	Upstream     string        `json:"upstream,required"`
	Path         string        `json:"path,required"`
	Commit       string        `json:"commit,required"`
	SourceURL    string        `json:"source_url,required"`
	Disposition  string        `json:"disposition,required"`
	Limits       string        `json:"limits,required"`
	Distribution *string       `json:"distribution"`
	Routes       []string      `json:"routes,required"`
	Scenarios    []string      `json:"scenarios,required"`
	State        string        `json:"state,required"`
	Evidence     []jsonx.Value `json:"evidence,required"`
}

type WfInventory struct {
	Entries []WfEntry `json:"entries,required"`
}

type WfInventoryFile struct {
	Path string `json:"path,required"`
}

type WfInventorySource struct {
	Truncated  bool              `json:"truncated,required"`
	Commit     string            `json:"commit,required"`
	Repository string            `json:"repository,required"`
	Prefix     string            `json:"prefix,required"`
	Files      []WfInventoryFile `json:"files,required"`
}

type WfSourceBinding struct {
	Commit string
	URL    string
}

func wfPinnedCommit(commit string) bool {
	if len(commit) != 40 {
		return false
	}
	for _, byteValue := range []byte(commit) {
		if !(byteValue >= 48 && byteValue <= 57) && !(byteValue >= 97 && byteValue <= 102) {
			return false
		}
	}
	return true
}

func wfInventorySources(h *Host, dir string) (rt.Map[string, WfSourceBinding], rt.Map[string, bool], error) {
	var names []string
	v, err := freezeEntries(h, dir)
	if err != nil {
		return rt.Map[string, WfSourceBinding]{}, rt.Map[string, bool]{}, err
	}
	for _, entry := range v {
		if len(entry.Name) > 5 && strings.HasSuffix(entry.Name, ".json") {
			names = append(names, entry.Name)
		}
	}
	rt.Sort(names)
	var sources rt.Map[string, WfSourceBinding]
	var expected rt.Map[string, bool]
	for _, name := range names {
		path, err := workflowInside(h, dir, name)
		if err != nil {
			return rt.Map[string, WfSourceBinding]{}, rt.Map[string, bool]{}, err
		}
		v2, err := wfLoad(h, path)
		if err != nil {
			return rt.Map[string, WfSourceBinding]{}, rt.Map[string, bool]{}, err
		}
		raw := v2.Encode()
		source, err := jsonx.Decode[WfInventorySource](raw)
		if err != nil {
			return rt.Map[string, WfSourceBinding]{}, rt.Map[string, bool]{}, UsageError{Message: path + ": invalid source inventory"}
		}
		if source.Truncated || !wfPinnedCommit(source.Commit) {
			return rt.Map[string, WfSourceBinding]{}, rt.Map[string, bool]{}, UsageError{Message: "incomplete or unpinned inventory: " + path}
		}
		stem := name[:len(name)-5]
		var paths rt.Set[string]
		for _, file := range source.Files {
			if paths.Has(file.Path) {
				return rt.Map[string, WfSourceBinding]{}, rt.Map[string, bool]{}, UsageError{Message: "duplicate source paths: " + path}
			}
			paths.Insert(file.Path)
			if wfInventoryPath(file.Path) {
				expected.Insert(stem+":"+file.Path, true)
			}
		}
		url := "https://github.com/" + source.Repository + "/blob/" + source.Commit + "/" + source.Prefix
		sources.Insert(stem, WfSourceBinding{Commit: source.Commit, URL: url})
	}
	return sources, expected, nil
}

func wfInventoryCoverage(inventory WfInventory, expected rt.Map[string, bool]) error {
	var actual rt.Map[string, bool]
	for _, row := range inventory.Entries {
		actual.Insert(row.ID, true)
	}
	var missing []string
	var extra []string
	for _, id := range slices.Clone(expected.Keys()) {
		if !actual.Has(id) {
			missing = append(missing, id)
		}
	}
	for _, id2 := range slices.Clone(actual.Keys()) {
		if !expected.Has(id2) {
			extra = append(extra, id2)
		}
	}
	duplicates := len(inventory.Entries) - actual.Len()
	if !(len(missing) == 0) || !(len(extra) == 0) || duplicates != 0 {
		rt.Sort(missing)
		rt.Sort(extra)
		return UsageError{Message: "inventory mapping mismatch: missing=" + simDebugList(missing) + "; extra=" + simDebugList(extra) + "; duplicates=" + strconv.Itoa(duplicates)}
	}
	return nil
}

func wfInventoryMapping(h *Host, root string, row WfEntry, suite rt.Map[string, jsonx.Value]) error {
	var wanted string
	switch row.State {
	case "executed":
		wanted = "passed"
	case "failed":
		wanted = "failed"
	default:
		wanted = ""
	}
	if wanted != "" && (len(row.Evidence) == 0 || len(row.Scenarios) == 0) {
		return UsageError{Message: "asserted run without evidence/scenario: " + row.ID}
	}
	for _, item := range row.Evidence {
		if wanted == "" {
			if err := wfVerifyFile(h, root, item, true); err != nil {
				return err
			}
			continue
		}
		result, err := wfInventoryEvidenceJSON(h, root, item, true)
		if err != nil {
			return err
		}
		if err := wfVerifyResult(h, root, result, suite); err != nil {
			return err
		}
		if !slices.Contains(row.Scenarios, boardDisplay(result, "scenario", "")) || boardDisplay(result, "status", "") != wanted {
			return UsageError{Message: "wrong result for mapping: " + row.ID}
		}
	}
	return nil
}

func wfInventoryRow(h *Host, root string, row WfEntry, binding WfSourceBinding, suite rt.Map[string, jsonx.Value]) error {
	id := row.ID
	if id != row.Upstream+":"+row.Path || row.Commit != binding.Commit {
		return UsageError{Message: "wrong source binding: " + id}
	}
	if row.SourceURL != binding.URL+row.Path {
		return UsageError{Message: "wrong source URL: " + id}
	}
	if !ciIn([]string{"mapped", "missing", "not-applicable"}, row.Disposition) || rt.Trim(row.Limits) == "" {
		return UsageError{Message: "invalid disposition/limits: " + id}
	}
	if row.Disposition != "mapped" && row.Upstream == wfPlugin && rt.Equal(row.Distribution, new("shipped")) {
		return UsageError{Message: "shipped " + row.Upstream + " workflow must be mapped: " + id}
	}
	if row.Disposition == "mapped" && len(row.Routes) == 0 {
		return UsageError{Message: "mapped item has no route: " + id}
	}
	for _, route := range row.Routes {
		v, err := workflowInside(h, root, route)
		if err != nil {
			return err
		}
		if !fileExists(h, v) {
			return UsageError{Message: "missing local route: " + route}
		}
	}
	for _, scenario := range row.Scenarios {
		if !suite.Has(scenario) {
			return UsageError{Message: "unknown scenario: " + id}
		}
	}
	if !ciIn([]string{"mapped", "executed", "failed", "blocked"}, row.State) {
		return UsageError{Message: "invalid evidence state: " + id}
	}
	if err := wfInventoryMapping(h, root, row, suite); err != nil {
		return err
	}
	return nil
}

func wfInventoryInputs(h *Host, root, here string, suite rt.Map[string, jsonx.Value]) error {
	names := slices.Clone(suite.Keys())
	rt.Sort(names)
	for _, name := range names {
		scenario, _ := suite.Get(name)
		if boardDisplay(scenario, "runner", "") == "outcome" {
			found := hookString(scenario, "manifest")
			if found == nil {
				return UsageError{Message: "missing outcome manifest"}
			}
			manifest := *found
			v, err := workflowInside(h, root, manifest)
			if err != nil {
				return err
			}
			if !fileExists(h, v) {
				return UsageError{Message: "missing linked outcome task"}
			}
			continue
		}
		found2 := hookString(scenario, "seed")
		if found2 == nil {
			return UsageError{Message: "missing scenario seed"}
		}
		seed := *found2
		path, err := workflowInside(h, nativeJoin(here, "seeds"), seed+".json")
		if err != nil {
			return err
		}
		files, err := wfLoad(h, path)
		if err != nil {
			return err
		}
		if !files.IsObject() {
			return UsageError{Message: path + ": expected seed object"}
		}
		for _, file := range ompKeys(files) {
			if _, err := workflowInside(h, root, file); err != nil {
				return err
			}
		}
		checks := rulesRows(scenario, "checks")
		var ids rt.Set[string]
		for _, check := range checks {
			ids.Insert(boardDisplay(check, "id", ""))
		}
		if ids.Len() == 0 || ids.Len() != len(checks) || len(rulesRows(scenario, "artifacts")) == 0 {
			return UsageError{Message: "invalid scenario checks/artifacts"}
		}
	}
	return nil
}

func wfInventoryAndSuite(h *Host, root string) (WfInventory, rt.Map[string, jsonx.Value], error) {
	here, err := workflowInside(h, root, "evals/workflows")
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	path, err := workflowInside(h, here, "matrix.json")
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	v, err := wfLoad(h, path)
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	inventory, err := jsonx.Decode[WfInventory](v.Encode())
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, UsageError{Message: path + ": invalid inventory"}
	}
	suite, err := wfSuite(h, here)
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	v2, err := workflowInside(h, here, "sources")
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	sources, expected, err := wfInventorySources(h, v2)
	if err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	if err := wfInventoryCoverage(inventory, expected); err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	for _, row := range inventory.Entries {
		binding, ok := sources.Get(row.Upstream)
		if !ok {
			return WfInventory{}, rt.Map[string, jsonx.Value]{}, UsageError{Message: "unknown upstream: " + row.Upstream}
		}
		if err := wfInventoryRow(h, root, row, binding, suite); err != nil {
			return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
		}
	}
	if err := wfInventoryInputs(h, root, here, suite); err != nil {
		return WfInventory{}, rt.Map[string, jsonx.Value]{}, err
	}
	return inventory, suite, nil
}

func workflowValidate(h *Host, root string) (int, error) {
	inventory, _, err := wfInventoryAndSuite(h, root)
	if err != nil {
		return 0, err
	}
	return len(inventory.Entries), nil
}
