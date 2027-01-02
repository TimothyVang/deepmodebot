package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var wfDriftNames []string = []string{wfPlugin, wfSkills}

func wfCalendarDay(seconds int64) (string, error) {
	// Reserve aligned storage for struct tm, including the POSIX extension fields.
	tm := rt.Filled[int](16, 0)
	stamp := []int64{seconds}
	var ok bool
	if sys.Target() == sys.Windows {
		ok = HostCalendarWindows(&tm, stamp) == 0
	} else {
		ok = HostCalendarPosix(stamp, &tm) != 0
	}
	if !ok {
		return "", UsageError{Message: "workflow local time unavailable"}
	}
	pattern := []byte("%Y-%m-%d")
	pattern = append(pattern, 0)
	out := rt.Filled[byte](11, 0)
	if HostCalendarFormat(&out, 11, pattern, tm) != 10 {
		return "", UsageError{Message: "invalid workflow date"}
	}
	return rt.Lossy(out[:10]), nil
}

func wfLocalDay(h *Host) (string, error) {
	v, err := wfCalendarDay(h.Clock.Wall().Ns / 1000000000)
	if err != nil {
		return "", err
	}
	return v, nil
}

func wfInventoryPath(path string) bool {
	return strings.HasSuffix(path, "/SKILL.md") || strings.HasSuffix(path, ".md") && (strings.HasPrefix(path, wfMode+"/playbooks/") || strings.HasPrefix(path, "agents/")) || path == wfMode+"/worker.md" || path == "automations/benny/README.md"
}

type WfDriftFile struct {
	Path string `json:"path,required"`
	Sha  string `json:"sha,required"`
	Size int    `json:"size,required"`
}

type WfDriftSnapshot struct {
	Repository   string        `json:"repository,required"`
	Commit       string        `json:"commit,required"`
	Prefix       string        `json:"prefix,required"`
	ObservedDate string        `json:"observed_date,required"`
	TreeSha      string        `json:"tree_sha,required"`
	SourceURL    string        `json:"source_url,required"`
	Truncated    bool          `json:"truncated,required"`
	Files        []WfDriftFile `json:"files,required"`
}

func wfDriftInventory(snapshotValue WfDriftSnapshot, refresh bool) (rt.Map[string, string], error) {
	if snapshotValue.Truncated {
		return rt.Map[string, string]{}, UsageError{Message: "truncated inventory: " + snapshotValue.Repository}
	}
	var files rt.Map[string, string]
	for _, file := range snapshotValue.Files {
		if !wfInventoryPath(file.Path) {
			continue
		}
		if files.Has(file.Path) {
			var label string
			if refresh {
				label = file.Path
			} else {
				label = snapshotValue.Repository
			}
			return rt.Map[string, string]{}, UsageError{Message: "duplicate workflow path: " + label}
		}
		files.Insert(file.Path, file.Sha)
	}
	return files, nil
}

func wfGhTreeRequest(h *Host, root, endpoint string) (jsonx.Value, error) {
	found := doctorTool(h, "gh")
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "GitHub CLI `gh` not found on PATH"}
	}
	gh := *found
	cmd, err := ompCommand(h, gh, []string{"api", "--hostname", "github.com", "--method", "GET", endpoint})
	if err != nil {
		return jsonx.Value{}, err
	}
	cmd.Cwd = root
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: "gh api: " + gateMapError(failure.Kind)}
	}
	// Keep the full JSON bytes up to the same 4 MiB limit as repo_get_execute.
	out, errValue, err := replayDockerDrain(h, child, h.Clock.Now()+60000000000)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			if failure.Kind == sys.TimedOut {
				return jsonx.Value{}, UsageError{Message: "GitHub request timed out: " + endpoint}
			}
			return jsonx.Value{}, UsageError{Message: "gh api: " + gateMapError(failure.Kind)}
		case UsageError:
			child.Abort()
			return jsonx.Value{}, UsageError{Message: "response body too large"}
		default:
			panic("unreachable")
		}
	}
	status, err := child.CloseExit()
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "gh api: " + endpoint}
	}
	if status != sys.ExitCode(0) {
		detail := rt.Trim(rt.Lossy(errValue))
		return jsonx.Value{}, UsageError{Message: "gh api " + endpoint + ": " + detail}
	}
	v, err := wfParse(out, endpoint)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func wfGhOid(entry jsonx.Value) (string, error) {
	sha := rt.Or(hookString(entry, "sha"), "")
	if len(sha) != 40 || !loopBaseOid(sha) || rt.AsciiLower(sha) != sha {
		return "", UsageError{Message: "GitHub response is missing a full object ID"}
	}
	return sha, nil
}

func wfSubtree(tree jsonx.Value, repo string, commit, name string) (string, error) {
	v, _ := tree.Get("truncated")
	if !rt.Equal(v.AsBool(), new(false)) {
		return "", UsageError{Message: "incomplete root tree: " + repo + "@" + commit}
	}
	for _, entry := range rulesRows(tree, "tree") {
		if rt.Equal(hookString(entry, "path"), new(name)) && rt.Equal(hookString(entry, "type"), new("tree")) {
			v2, err := wfGhOid(entry)
			if err != nil {
				return "", err
			}
			return v2, nil
		}
	}
	return "", UsageError{Message: repo + "@" + commit + " has no subtree " + jsonx.Encode(name)}
}

func wfTreeFiles(response jsonx.Value) ([]WfDriftFile, error) {
	var files []WfDriftFile
	v, _ := response.Get("tree")
	tree, err := impactSummaryArray(v, "missing GitHub tree entries")
	if err != nil {
		return nil, err
	}
	for _, item := range tree {
		if !rt.Equal(hookString(item, "type"), new("blob")) {
			continue
		}
		found := hookString(item, "path")
		if found == nil {
			return nil, UsageError{Message: "missing GitHub tree path"}
		}
		path := *found
		v2, _ := item.Get("size")
		size := rt.Or(v2.AsInt(), 0)
		v3, err := wfGhOid(item)
		if err != nil {
			return nil, err
		}
		files = append(files, WfDriftFile{Path: path, Sha: v3, Size: size})
	}
	slices.SortStableFunc(files, func(a WfDriftFile, b WfDriftFile) int {
		if a.Path < b.Path {
			return -1
		}
		if a.Path > b.Path {
			return 1
		}
		return 0
	})
	return files, nil
}

func wfLiveSnapshot(h *Host, root, name string) (WfDriftSnapshot, error) {
	var repo string
	if name == wfPlugin {
		repo = wfPluginRepo
	} else {
		repo = wfSkillsRepo
	}
	head, err := wfGhTreeRequest(h, root, "repos/"+repo+"/commits/main")
	if err != nil {
		return WfDriftSnapshot{}, err
	}
	commit, err := wfGhOid(head)
	if err != nil {
		return WfDriftSnapshot{}, err
	}
	tree := commit
	prefixValue := ""
	if name == wfPlugin {
		source, _ := head.Get("commit")
		v, _ := source.Get("tree")
		oid, err := wfGhOid(v)
		if err != nil {
			return WfDriftSnapshot{}, err
		}
		top, err := wfGhTreeRequest(h, root, "repos/"+repo+"/git/trees/"+oid)
		if err != nil {
			return WfDriftSnapshot{}, err
		}
		v2, err := wfSubtree(top, repo, commit, name)
		if err != nil {
			return WfDriftSnapshot{}, err
		}
		tree = v2
		prefixValue = name + "/"
	}
	endpoint := "repos/" + repo + "/git/trees/" + tree + "?recursive=1"
	response, err := wfGhTreeRequest(h, root, endpoint)
	if err != nil {
		return WfDriftSnapshot{}, err
	}
	files, err := wfTreeFiles(response)
	if err != nil {
		return WfDriftSnapshot{}, err
	}
	v3, _ := response.Get("truncated")
	found := v3.AsBool()
	if found == nil {
		return WfDriftSnapshot{}, UsageError{Message: "missing GitHub tree completeness"}
	}
	truncated := *found
	v4, err := wfLocalDay(h)
	if err != nil {
		return WfDriftSnapshot{}, err
	}
	return WfDriftSnapshot{
		Repository:   repo,
		Commit:       commit,
		Prefix:       prefixValue,
		ObservedDate: v4,
		TreeSha:      tree,
		SourceURL:    "https://api.github.com/" + endpoint,
		Truncated:    truncated,
		Files:        files,
	}, nil
}

func wfCompareSnapshots(pinned, live WfDriftSnapshot) (jsonx.Value, error) {
	if pinned.Repository != live.Repository {
		return jsonx.Value{}, UsageError{Message: "source repository mismatch"}
	}
	before, err := wfDriftInventory(pinned, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	after, err := wfDriftInventory(live, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	var added []string
	var removed []string
	var modified []string
	for _, path := range loopChangedKeys(before, after) {
		if !before.Has(path) {
			added = append(added, path)
		} else if !after.Has(path) {
			removed = append(removed, path)
		} else {
			modified = append(modified, path)
		}
	}
	drift := !(len(added) == 0 && len(removed) == 0 && len(modified) == 0)
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "repository", B: cockpitStr(pinned.Repository)}, rt.Tuple2[string, jsonx.Value]{A: "pinned_commit", B: cockpitStr(pinned.Commit)}, rt.Tuple2[string, jsonx.Value]{A: "live_commit", B: cockpitStr(live.Commit)}, rt.Tuple2[string, jsonx.Value]{A: "pinned_tree", B: cockpitStr(pinned.TreeSha)}, rt.Tuple2[string, jsonx.Value]{A: "live_tree", B: cockpitStr(live.TreeSha)}, rt.Tuple2[string, jsonx.Value]{A: "tree_changed", B: jsonx.Bool(pinned.TreeSha != live.TreeSha)}, rt.Tuple2[string, jsonx.Value]{A: "inventory_drift", B: jsonx.Bool(drift)}, rt.Tuple2[string, jsonx.Value]{A: "added_workflows", B: outcomeModelList(added)}, rt.Tuple2[string, jsonx.Value]{A: "removed_workflows", B: outcomeModelList(removed)}, rt.Tuple2[string, jsonx.Value]{A: "modified_workflows", B: outcomeModelList(modified)}}), nil
}

func wfDriftLine(name string, row jsonx.Value, changed bool) string {
	var status string
	if changed {
		status = "DRIFT"
	} else {
		status = "OK"
	}
	pinned := firstChars(boardDisplay(row, "pinned_commit", ""), 10)
	live := firstChars(boardDisplay(row, "live_commit", ""), 10)
	added := len(rulesRows(row, "added_workflows"))
	removed := len(rulesRows(row, "removed_workflows"))
	modified := len(rulesRows(row, "modified_workflows"))
	return name + ": " + status + " (pinned=" + pinned + ", live=" + live + ", +" + strconv.Itoa(added) + "/-" + strconv.Itoa(removed) + "/~" + strconv.Itoa(modified) + ")\n"
}

func workflowCheckLive(h *Host, root string, args []string) (bool, string, error) {
	strict := false
	json := false
	var out *string
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--strict" {
			strict = true
		} else if flag == "--json" {
			json = true
		} else if flag == "--out" && out == nil {
			if i == len(args) || strings.HasPrefix(args[i], "-") {
				return false, "", UsageError{Message: "expected --out FILE"}
			}
			v, err := workflowInside(h, root, args[i])
			if err != nil {
				return false, "", err
			}
			out = new(v)
			i++
		} else {
			return false, "", UsageError{Message: "unexpected check-live option: " + flag}
		}
	}
	drift := false
	var sources rt.Map[string, jsonx.Value]
	var stdout strings.Builder
	for _, name := range wfDriftNames {
		path, err := workflowInside(h, root, "evals/workflows/sources/"+name+".json")
		if err != nil {
			return false, "", err
		}
		raw, err := wfLoad(h, path)
		if err != nil {
			return false, "", err
		}
		pinned, err := jsonx.Decode[WfDriftSnapshot](raw.Encode())
		if err != nil {
			return false, "", UsageError{Message: path + ": invalid workflow snapshot"}
		}
		v, err := wfLiveSnapshot(h, root, name)
		if err != nil {
			return false, "", err
		}
		row, err := wfCompareSnapshots(pinned, v)
		if err != nil {
			return false, "", err
		}
		v2, _ := row.Get("inventory_drift")
		changed := rt.Or(v2.AsBool(), false)
		drift = drift || changed
		stdout.WriteString(wfDriftLine(name, row, changed))
		sources.Insert(name, row)
	}
	v, err := wfLocalDay(h)
	if err != nil {
		return false, "", err
	}
	report := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "checked_date", B: cockpitStr(v)}, rt.Tuple2[string, jsonx.Value]{A: "has_drift", B: jsonx.Bool(drift)}, rt.Tuple2[string, jsonx.Value]{A: "sources", B: rulesObj(sources)}})
	serialized := prettyJSON(orderedJSON(report)) + "\n"
	if out != nil {
		parent, err := rt.ParentPathIn(rt.HostFlavor(), *out)
		if err != nil {
			return false, "", UsageError{Message: "missing output parent"}
		}
		if err := h.Fs.MakeDirAll(parent); err != nil {
			failure := err.(sys.IoError)
			return false, "", UsageError{Message: gateMapError(failure.Kind)}
		}
		if err := wfDriftWrite(h, *out, serialized); err != nil {
			return false, "", err
		}
	}
	var v2 string
	if json {
		v2 = serialized
	} else {
		v2 = stdout.String()
	}
	return !strict || !drift, v2, nil
}
