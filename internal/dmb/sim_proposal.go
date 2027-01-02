package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func simReadReceiptFresh(h *Host, root, sha string) bool {
	dir, err := simScratch(h, root)
	if err != nil {
		return false
	}
	raw, err := h.Fs.ReadText(nativeJoin(dir, "read-receipt.json"))
	if err != nil {
		return false
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return false
	}
	v, _ := data.Get("sim_sha256")
	return rt.Equal(v.AsString(), new(sha))
}

func simCsv(items []string) []string {
	var result []string
	var seen rt.Set[string]
	for _, row := range items {
		for _, part := range rt.Split(row, ",") {
			name := rt.Trim(part)
			if !(name == "") && !seen.Has(name) {
				seen.Insert(name)
				result = append(result, name)
			}
		}
	}
	return result
}

func simProposalFiles(items []string) ([]string, error) {
	var files []string
	for _, raw := range simCsv(items) {
		rel := simNorm(raw)
		if rel == "" {
			continue
		}
		parts := rt.Split(rel, "/")
		if strings.HasPrefix(raw, "/") || rt.IsAbsolute(raw) || slices.Contains(parts, "..") || strings.Contains(parts[0], ":") {
			return nil, UsageError{Message: "SIM file entry must be a repo-relative path: " + simDebug(raw)}
		}
		if simWildcard(rel) {
			return nil, UsageError{Message: "SIM file entry must not be wildcard-only: " + simDebug(raw)}
		}
		if !slices.Contains(files, rel) {
			files = append(files, rel)
		}
	}
	if len(files) == 0 {
		return nil, UsageError{Message: "propose needs at least one repo-relative harness file in --files"}
	}
	return files, nil
}

func simExisting(data jsonx.Value, cited *string, cause string, fallback bool) *jsonx.Value {
	v, _ := data.Get("problems")
	if !v.IsList() {
		return nil
	}
	items := v.Items()
	if cited != nil {
		v2, _ := data.Get("aliases")
		target := simAlias(v2, *cited)
		for i := range len(items) {
			if boardDisplay(items[i], "id", "") == target {
				return new(items[i])
			}
		}
		if !fallback {
			return nil
		}
	}
	key := simCause(cause)
	for i := range len(items) {
		if simCause(boardDisplay(items[i], "name", "")) == key {
			return new(items[i])
		}
	}
	return nil
}

func simProposalCause(data jsonx.Value, opts SimArgs) (*string, string, error) {
	cited := rt.Or(opts.Problem, "")
	if !(cited == "") {
		found := simExisting(data, opts.Problem, "", false)
		if found == nil {
			return nil, "", UsageError{Message: "cited problem " + simDebug(cited) + " does not exist in SIM"}
		}
		return new(boardDisplay(*found, "id", "")), simWs(boardDisplay(*found, "name", "")), nil
	}
	cause := simWs(rt.Or(opts.RootCause, ""))
	if len(cause) < 8 {
		return nil, "", UsageError{Message: "cite --problem <Pid> or name a specific --root-cause (8+ characters)"}
	}
	if found := simExisting(data, nil, cause, true); found != nil {
		v, _ := found.Get("id")
		return v.AsString(), simWs(boardDisplay(*found, "name", "")), nil
	}
	return nil, cause, nil
}

type SimStagedEdit struct {
	ProposalID     string   `json:"proposal_id"`
	ProblemID      *string  `json:"problem_id"`
	RootCause      string   `json:"root_cause,required"`
	CauseKey       string   `json:"cause_key,required"`
	Round          int64    `json:"round,required"`
	Sample         string   `json:"sample,required"`
	What           string   `json:"what,required"`
	Files          []string `json:"files,required"`
	Predicted      []string `json:"predicted,required"`
	Domain         string   `json:"domain,required"`
	Benchmark      string   `json:"benchmark,required"`
	Policy         string   `json:"policy,required"`
	Split          string   `json:"split"`
	SimSha256      string   `json:"sim_sha256,required"`
	ProposalSha256 string   `json:"proposal_sha256"`
	CreatedEpoch   float64  `json:"created_epoch,required"`
	Status         string   `json:"status"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SimStagedEdit) SetDefaults() {
	v.Split = "evolve"
	v.Status = "staged"
}

func simEditJSON(raw string) (jsonx.Value, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "could not encode SIM proposal"}
	}
	return v, nil
}

func simEditDir(h *Host, root string) (string, error) {
	v, err := simScratch(h, root)
	if err != nil {
		return "", err
	}
	return nativeJoin(v, "proposals"), nil
}

func simPropose(h *Host, opts SimArgs) (jsonx.Value, error) {
	root, err := realPath(h, opts.Root)
	if err != nil {
		root = opts.Root
	}
	if rt.AsciiLower(rt.Trim(opts.Split)) != "evolve" {
		return jsonx.Value{}, UsageError{Message: "split " + simDebug(opts.Split) + " rejected: only evolve-set feedback may enter SIM; held-out data stays outside the loop"}
	}
	store, err := simLoadOrEmpty(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := store.Value.Get("problems")
	if v.IsList() {
		items := v.Items()
		if len(items) != 0 && !simReadReceiptFresh(h, root, store.Sha) {
			return jsonx.Value{}, UsageError{Message: "read the current SIM first (`dmb-gate sim read`); the proposer must see every earlier attempt"}
		}
	}
	files, err := simProposalFiles(opts.Files)
	if err != nil {
		return jsonx.Value{}, err
	}
	what := simWs(opts.What)
	if len(what) < 15 {
		return jsonx.Value{}, UsageError{Message: "--what must state the modification and its rationale (15+ characters)"}
	}
	if rt.Trim(opts.Domain) == "" || rt.Trim(opts.Policy) == "" {
		return jsonx.Value{}, UsageError{Message: "propose needs --domain and --policy provenance"}
	}
	pid, cause, err := simProposalCause(store.Value, opts)
	if err != nil {
		return jsonx.Value{}, err
	}
	edit := SimStagedEdit{
		CauseKey:     rt.Or(pid, cause),
		ProblemID:    pid,
		RootCause:    cause,
		Round:        opts.RoundNum,
		Sample:       rt.Trim(opts.Sample),
		What:         what,
		Files:        files,
		Predicted:    simCsv(opts.Predicted),
		Domain:       rt.Trim(opts.Domain),
		Benchmark:    rt.Trim(opts.Benchmark),
		Policy:       rt.Trim(opts.Policy),
		SimSha256:    store.Sha,
		CreatedEpoch: float64(h.Clock.Wall().Ns/1000000) / 1000.0,
		Split:        "evolve",
		Status:       "staged",
	}
	v2, err := simEditJSON(jsonx.Encode(edit))
	if err != nil {
		return jsonx.Value{}, err
	}
	digest := simDigest(v2)
	found := opts.ProposalID
	if found == nil {
		found = new("r" + strconv.FormatInt(edit.Round, 10) + "-" + edit.Sample + "-" + digest[:10])
	}
	slug := *found
	if err := simValidateID(slug); err != nil {
		return jsonx.Value{}, err
	}
	edit.ProposalID = slug
	edit.ProposalSha256 = digest
	record, err := simEditJSON(jsonx.Encode(edit))
	if err != nil {
		return jsonx.Value{}, err
	}
	v3, err := simEditDir(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if _, err := simWrite(h, nativeJoin(v3, slug+".json"), record); err != nil {
		return jsonx.Value{}, err
	}
	return record, nil
}

func simProposalPath(h *Host, root string, id *string) (string, error) {
	dir, err := simEditDir(h, root)
	if err != nil {
		return "", err
	}
	if id != nil {
		if err := simValidateID(*id); err != nil {
			return "", err
		}
		path := nativeJoin(dir, *id+".json")
		if !fileExists(h, path) {
			return "", UsageError{Message: "staged proposal " + simDebug(*id) + " not found"}
		}
		if cqSymlink(h, path) {
			return "", UsageError{Message: "refusing symlinked SIM file: " + path}
		}
		return path, nil
	}
	newest := ""
	var stamp float64
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		ok := entry.Kind != sys.KindFile
		if !ok {
			v2, _ := rt.Extension(entry.Name)
			ok = v2 != "json"
		}
		if ok {
			continue
		}
		path2 := nativeJoin(dir, entry.Name)
		raw, err := h.Fs.ReadText(path2)
		if err != nil {
			continue
		}
		obj, err := jsonx.Parse(raw)
		if err != nil {
			continue
		}
		if boardDisplay(obj, "status", "") != "staged" {
			continue
		}
		v3, _ := obj.Get("created_epoch")
		epoch := rt.Or(v3.AsFloat(), 0.0)
		if newest == "" || epoch > stamp || epoch == stamp && path2 > newest {
			stamp = epoch
			newest = path2
		}
	}
	if newest == "" {
		return "", UsageError{Message: "no staged proposal; run `dmb-gate sim propose` before evaluating the edit"}
	}
	return newest, nil
}

func simEditStrings(obj jsonx.Value, field string) []string {
	var result []string
	v, _ := obj.Get(field)
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			if found := items[i].AsString(); found != nil {
				result = append(result, *found)
			}
		}
	}
	return result
}

func simCheckCommand(h *Host, root, command string) bool {
	windows := sys.Target() == sys.Windows
	var v string
	if windows {
		v = "cmd.exe"
	} else {
		v = "sh"
	}
	cmd := sys.NewCommand(v)
	cmd.Cwd = root
	if windows {
		cmd.RawWinArgs = new("/d /s /c \"" + command + "\"")
	} else {
		cmd.Args = []string{"-c", command}
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		return false
	}
	return output.Status == sys.ExitCode(0)
}

func simDebugList(items []string) string {
	var quoted []string
	for _, item := range items {
		quoted = append(quoted, simDebug(item))
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

type SimTrials struct {
	Passed int64
	Total  int64
	Fixed  []string
	Missed []string
}

func simTrials(opts SimArgs, predicted []string, check *bool) (SimTrials, error) {
	passed := rt.Or(opts.Passed, -1)
	total := rt.Or(opts.Total, -1)
	found := opts.Fixed
	if found == nil {
		found = new([]string{})
	}
	fixed := simCsv(*found)
	found2 := opts.Missed
	if found2 == nil {
		found2 = new([]string{})
	}
	missed := simCsv(*found2)
	if check != nil {
		if opts.Passed == nil && opts.Total == nil {
			if *check {
				passed = 1
			} else {
				passed = 0
			}
			total = 1
		}
		if opts.Fixed == nil && opts.Missed == nil && *check {
			fixed = slices.Clone(predicted)
		}
	}
	if total <= 0 || passed < 0 || passed > total {
		return SimTrials{}, UsageError{Message: "an accepted attempt needs evolve-set trials: 0 <= --passed <= --total, --total > 0"}
	}
	unresolved, err := simUnresolved(fixed, missed)
	if err != nil {
		return SimTrials{}, err
	}
	for _, item2 := range predicted {
		if slices.Contains(fixed, item2) {
			continue
		}
		if opts.Missed == nil {
			missed = append(missed, item2)
		} else if !slices.Contains(missed, item2) {
			unresolved = append(unresolved, item2)
		}
	}
	if !(len(unresolved) == 0) {
		return SimTrials{}, UsageError{Message: "every predicted item must land in fixed or missed; unresolved: " + simDebugList(unresolved)}
	}
	return SimTrials{Passed: passed, Total: total, Fixed: fixed, Missed: missed}, nil
}

func simUnresolved(fixed, missed []string) ([]string, error) {
	var overlap []string
	var unresolved []string
	for _, item := range fixed {
		if slices.Contains(missed, item) {
			overlap = append(overlap, item)
		}
	}
	if !(len(overlap) == 0) {
		return nil, UsageError{Message: "fixed and missed overlap: " + simDebugList(overlap)}
	}
	return unresolved, nil
}

type SimRecordedAttempt struct {
	Round          int64    `json:"round,required"`
	Sample         string   `json:"sample,required"`
	Accepted       bool     `json:"accepted"`
	Backfilled     bool     `json:"backfilled"`
	What           string   `json:"what,required"`
	Files          []string `json:"files,required"`
	Predicted      []string `json:"predicted,required"`
	Fixed          []string `json:"fixed,required"`
	Missed         []string `json:"missed,required"`
	Passed         int64    `json:"passed,required"`
	Total          int64    `json:"total,required"`
	Domain         string   `json:"domain,required"`
	Benchmark      string   `json:"benchmark,required"`
	Policy         string   `json:"policy,required"`
	Split          string   `json:"split"`
	CauseKey       string   `json:"cause_key,required"`
	ProposalSha256 string   `json:"proposal_sha256,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SimRecordedAttempt) SetDefaults() {
	v.Accepted = true
	v.Split = "evolve"
}

type SimOutcomeShard struct {
	SchemaVersion int                `json:"schema_version"`
	ProposalID    string             `json:"proposal_id,required"`
	ProblemID     string             `json:"problem_id,required"`
	Name          string             `json:"name,required"`
	OpenedRound   int64              `json:"opened_round,required"`
	Attempt       SimRecordedAttempt `json:"attempt,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SimOutcomeShard) SetDefaults() {
	v.SchemaVersion = 1
}

func simWriteShard(h *Host, root string, shard SimOutcomeShard) error {
	dir := nativeJoin(root, simShards)
	if cqSymlink(h, nativeJoin(root, ".deepmodebot")) || cqSymlink(h, nativeJoin(root, ".deepmodebot/sim")) || cqSymlink(h, dir) {
		return UsageError{Message: "refusing symlinked SIM shard directory: " + dir}
	}
	path := nativeJoin(dir, shard.ProposalID+".json")
	if rt.Try(h.Fs.Lstat(path)).Err == nil {
		return UsageError{Message: "SIM shard for proposal " + simDebug(shard.ProposalID) + " already exists"}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	v, err := simEditJSON(jsonx.Encode(shard))
	if err != nil {
		return err
	}
	if _, err := simWrite(h, path, v); err != nil {
		return err
	}
	return nil
}

func simEditStatus(h *Host, path string, obj jsonx.Value, status string, problem *string) error {
	fields := decisionFields(obj)
	fields.Insert("status", jsonx.String(status))
	if problem != nil {
		fields.Insert("recorded_problem_id", jsonx.String(*problem))
	}
	v, err := simEditJSON(jsonx.Encode(fields))
	if err != nil {
		return err
	}
	if _, err := simWrite(h, path, v); err != nil {
		return err
	}
	return nil
}

func simRecord(h *Host, opts SimArgs) (jsonx.Value, error) {
	root, err := realPath(h, opts.Root)
	if err != nil {
		root = opts.Root
	}
	path, err := simProposalPath(h, root, opts.ProposalID)
	if err != nil {
		return jsonx.Value{}, err
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "could not read staged proposal " + path}
	}
	prop, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid JSON in staged proposal " + path}
	}
	id := boardDisplay(prop, "proposal_id", "")
	status := boardDisplay(prop, "status", "")
	if status != "staged" {
		return jsonx.Value{}, UsageError{Message: "proposal " + simDebug(id) + " is already " + status}
	}
	if rt.AsciiLower(rt.Trim(boardDisplay(prop, "split", "evolve"))) != "evolve" {
		return jsonx.Value{}, UsageError{Message: "only evolve-set feedback may enter SIM"}
	}
	// Revalidate the on-disk ID before using it as a shard filename.
	if err := simValidateID(id); err != nil {
		return jsonx.Value{}, err
	}
	predicted := simEditStrings(prop, "predicted")
	var check *bool
	if opts.CheckCmd != nil {
		check = new(simCheckCommand(h, root, *opts.CheckCmd))
	}
	if !opts.Accepted {
		if err := simEditStatus(h, path, prop, "rejected", nil); err != nil {
			return jsonx.Value{}, err
		}
		v, err := simEditJSON(`{"ok":true,"accepted":false,"updated_sim":false,"proposal_id":` + jsonx.Encode(id) + "}")
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	trials, err := simTrials(opts, predicted, check)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, _ := prop.Get("round")
	round := rt.Or(v2.AsInt64(), 1)
	attempt := SimRecordedAttempt{
		Round:          round,
		Sample:         boardDisplay(prop, "sample", "s1"),
		What:           boardDisplay(prop, "what", ""),
		Files:          simEditStrings(prop, "files"),
		Predicted:      predicted,
		Fixed:          trials.Fixed,
		Missed:         trials.Missed,
		Passed:         trials.Passed,
		Total:          trials.Total,
		Domain:         boardDisplay(prop, "domain", ""),
		Benchmark:      boardDisplay(prop, "benchmark", ""),
		Policy:         boardDisplay(prop, "policy", ""),
		CauseKey:       boardDisplay(prop, "cause_key", ""),
		ProposalSha256: boardDisplay(prop, "proposal_sha256", ""),
		Accepted:       true,
		Split:          "evolve",
	}
	v3, err := simEditJSON(jsonx.Encode(attempt))
	if err != nil {
		return jsonx.Value{}, err
	}
	if simDigest(v3) != attempt.ProposalSha256 {
		return jsonx.Value{}, UsageError{Message: "staged proposal was edited after staging; stage it again"}
	}
	store, err := simLoadOrEmpty(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	cause := boardDisplay(prop, "root_cause", "")
	v4, _ := prop.Get("problem_id")
	cited := v4.AsString()
	found := simExisting(store.Value, cited, cause, true)
	if found == nil {
		found = new(jsonx.Value{})
	}
	var existing jsonx.Value = *found
	v5, _ := existing.Get("id")
	found2 := v5.AsString()
	if found2 == nil {
		found2 = new(simHashed(cause))
	}
	problem := *found2
	if err := simWriteShard(h, root, SimOutcomeShard{ProposalID: id, ProblemID: problem, Name: simWs(cause), OpenedRound: round, Attempt: attempt, SchemaVersion: 1}); err != nil {
		return jsonx.Value{}, err
	}
	updated, err := simLoadOrEmpty(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := simStamp(h, root, updated.Sha, "recorder"); err != nil {
		return jsonx.Value{}, err
	}
	if err := simEditStatus(h, path, prop, "recorded", new(problem)); err != nil {
		return jsonx.Value{}, err
	}
	v6, err := simEditJSON(`{"ok":true,"accepted":true,"updated_sim":true,"proposal_id":` + jsonx.Encode(id) + ",\"problem_id\":" + jsonx.Encode(problem) + ",\"sim_sha256\":" + jsonx.Encode(updated.Sha) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v6, nil
}
