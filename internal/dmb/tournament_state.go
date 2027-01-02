package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const tourRecovery string = "Review graceful failure handling and recovery after partial failures."

var tourLensesValue []rt.Tuple4[string, string, string, string] = []rt.Tuple4[string, string, string, string]{rt.Tuple4[string, string, string, string]{A: "seam-archaeologist", B: "pod-a", C: "architecture", D: "Audit module depth, coupling seams, and git churn hotspots for structural blind spots."}, rt.Tuple4[string, string, string, string]{A: "data-state-architect", B: "pod-a", C: "architecture", D: "Audit domain types, state ownership, invariants, consistency, and schema gaps."}, rt.Tuple4[string, string, string, string]{A: "contract-boundary-auditor", B: "pod-a", C: "architecture", D: "Audit API, CLI, protocol, and trust boundaries, idempotency, and error contracts."}, rt.Tuple4[string, string, string, string]{A: "sota-paper-researcher", B: "pod-b", C: "research", D: "Search primary papers, specs, and algorithmic advances that leapfrog incremental fixes."}, rt.Tuple4[string, string, string, string]{A: "oss-prior-art-hunter", B: "pod-b", C: "research", D: "Search newest open-source repos, libraries, and shipped systems to adopt or adapt."}, rt.Tuple4[string, string, string, string]{A: "eval-oracle-scientist", B: "pod-b", C: "research", D: "Design falsifiable benchmarks, ground-truth oracles, and failure metrics missing today."}, rt.Tuple4[string, string, string, string]{A: "premise-attacker", B: "pod-c", C: "hybrid", D: "Challenge XY framing in the prompt and identify changes that remove the problem class."}, rt.Tuple4[string, string, string, string]{A: "adjacent-capability-scout", B: "pod-c", C: "hybrid", D: "Identify missing capabilities one step upstream or downstream that unlock the real goal."}, rt.Tuple4[string, string, string, string]{A: "workflow-ux-strategist", B: "pod-c", C: "hybrid", D: "Audit end-to-end human and agent workflow friction, feedback latency, and approval gates."}, rt.Tuple4[string, string, string, string]{A: "radical-simplifier", B: "pod-d", C: "architecture", D: "Apply the deletion test to collapse layers, wrappers, and state instead of adding glue."}, rt.Tuple4[string, string, string, string]{A: "scale-cost-analyst", B: "pod-d", C: "hybrid", D: "Stress-test throughput, tail latency, token or compute cost, caching, and IO bottlenecks."}, rt.Tuple4[string, string, string, string]{A: "failure-security-redteam", B: "pod-d", C: "architecture", D: tourRecovery}}

type TourStoredReceipt struct {
	Kind string `json:"kind,required"`
	Raw  string `json:"raw,required"`
}

type TourStoredPitch struct {
	Title       string              `json:"title,required"`
	Thesis      string              `json:"thesis,required"`
	GapKind     string              `json:"gap_kind,required"`
	Receipts    []TourStoredReceipt `json:"receipts,required"`
	CounterRisk string              `json:"counter_risk"`
}

type TourStoredGraft struct {
	From    string `json:"from,required"`
	Match   string `json:"match,required"`
	Insight string `json:"insight,required"`
}

type TourStoredEntrant struct {
	ID             string            `json:"id,required"`
	Pod            string            `json:"pod,required"`
	DefaultGapKind string            `json:"default_gap_kind,required"`
	Mandate        string            `json:"mandate,required"`
	Status         string            `json:"status,required"`
	Pitch          *TourStoredPitch  `json:"pitch"`
	Grafts         []TourStoredGraft `json:"grafts"`
	DropoutReason  *string           `json:"dropout_reason"`
}

type TourStoredRebuttal struct {
	Entrant string            `json:"entrant,required"`
	Target  string            `json:"target,required"`
	Attack  string            `json:"attack,required"`
	Receipt TourStoredReceipt `json:"receipt,required"`
}

type TourStoredResult struct {
	Winner          *string            `json:"winner"`
	Losers          []string           `json:"losers,required"`
	Forfeit         bool               `json:"forfeit"`
	JudgeModel      string             `json:"judge_model,required"`
	VerifiedReceipt *TourStoredReceipt `json:"verified_receipt"`
	Rationale       string             `json:"rationale,required"`
	Graft           *TourStoredGraft   `json:"graft"`
}

type TourStoredMatch struct {
	ID        string               `json:"id,required"`
	Round     uint32               `json:"round,required"`
	Label     string               `json:"label,required"`
	Entrants  []string             `json:"entrants,required"`
	NextMatch *string              `json:"next_match"`
	Rebuttals []TourStoredRebuttal `json:"rebuttals"`
	Result    *TourStoredResult    `json:"result"`
}

type TourStoredState struct {
	Slug            string              `json:"slug,required"`
	Root            string              `json:"root,required"`
	Prompt          string              `json:"prompt,required"`
	SeedBlindPrompt string              `json:"seed_blind_prompt"`
	EntrantCount    int                 `json:"entrant_count,required"`
	Entrants        []TourStoredEntrant `json:"entrants,required"`
	Matches         []TourStoredMatch   `json:"matches,required"`
	Champion        *string             `json:"champion"`
	RunnerUp        *string             `json:"runner_up"`
}

func tourLenses(count int) ([]TourStoredEntrant, error) {
	if count != 4 && count != 8 && count != 12 {
		return nil, DbError{Message: "--entrants must be 12, 8, or 4"}
	}
	var entrants []TourStoredEntrant
	for _, item := range tourLensesValue {
		core := ciIn([]string{"seam-archaeologist", "sota-paper-researcher", "premise-attacker", "radical-simplifier"}, item.A)
		if !core && count == 4 {
			continue
		}
		if !core && count == 8 && !ciIn([]string{"data-state-architect", "oss-prior-art-hunter", "adjacent-capability-scout", "failure-security-redteam"}, item.A) {
			continue
		}
		entrants = append(entrants, TourStoredEntrant{ID: item.A, Pod: item.B, DefaultGapKind: item.C, Mandate: item.D, Status: "active"})
	}
	return entrants, nil
}

func tourOpening(entrants []TourStoredEntrant, ids []string, matchesValue *[]TourStoredMatch) {
	if len(ids) == 12 {
		labels := []string{"Pod A (Architecture and boundaries)", "Pod B (SOTA research and prior art)", "Pod C (Premise and product strategy)", "Pod D (Subtraction, scale, and reliability)"}
		for i := range 4 {
			v2 := entrants[i*3].Pod
			v3 := labels[i]
			v4 := slices.Clone(ids[(i * 3):(i*3 + 3)])
			var v string
			if i < 2 {
				v = "sf-1"
			} else {
				v = "sf-2"
			}
			*matchesValue = append(*matchesValue, TourStoredMatch{ID: v2, Round: 1, Label: v3, Entrants: v4, NextMatch: new(v)})
		}
	} else if len(ids) == 8 {
		for i := range 4 {
			v2 := "qf-" + strconv.Itoa(i+1)
			v3 := "Quarterfinal " + strconv.Itoa(i+1)
			v4 := slices.Clone(ids[(i * 2):(i*2 + 2)])
			var v string
			if i < 2 {
				v = "sf-1"
			} else {
				v = "sf-2"
			}
			*matchesValue = append(*matchesValue, TourStoredMatch{ID: v2, Round: 1, Label: v3, Entrants: v4, NextMatch: new(v)})
		}
	}
}

func tourBracket(entrants []TourStoredEntrant) []TourStoredMatch {
	var ids []string
	for _, item := range entrants {
		ids = append(ids, item.ID)
	}
	var matchesValue []TourStoredMatch
	tourOpening(entrants, ids, &matchesValue)
	var semi uint32
	if len(ids) == 4 {
		semi = 1
	} else {
		semi = 2
	}
	for i := range 2 {
		label := "Semifinal " + strconv.Itoa(i+1)
		if len(ids) == 12 {
			var v string
			if i == 0 {
				v = " (Architecture vs research)"
			} else {
				v = " (Premise vs resilience)"
			}
			label += v
		}
		v3 := "sf-" + strconv.Itoa(i+1)
		var v2 []string
		if len(ids) == 4 {
			v2 = slices.Clone(ids[(i * 2):(i*2 + 2)])
		} else {
			v2 = []string{}
		}
		matchesValue = append(matchesValue, TourStoredMatch{ID: v3, Round: semi, Label: label, Entrants: v2, NextMatch: new("final")})
	}
	matchesValue = append(matchesValue, TourStoredMatch{ID: "final", Round: semi + 1, Label: "Championship final", Entrants: []string{}})
	return matchesValue
}

// Normalize defaults and Rust's omitted optional fields on every state transition.
func tourStateValue(state TourStoredState) (jsonx.Value, error) {
	value, err := jsonx.Parse(jsonx.Encode(state))
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid tournament state"}
	}
	fields := decisionFields(value)
	var entrants []jsonx.Value
	for _, item := range rulesRows(value, "entrants") {
		row := decisionFields(item)
		v, _ := item.Get("dropout_reason")
		if v.IsNull() {
			found := row.Remove("dropout_reason")
			if found == nil {
				found = new(jsonx.Value{})
			}
		}
		if boardDisplay(item, "id", "") == "failure-security-redteam" {
			row.Insert("mandate", jsonx.String(tourRecovery))
		}
		entrants = append(entrants, rulesObj(row))
	}
	fields.Insert("entrants", tourRows(entrants))
	var matchesValue []jsonx.Value
	for _, item2 := range rulesRows(value, "matches") {
		result, _ := item2.Get("result")
		if result.IsNull() || mcpBool(result, "forfeit") {
			matchesValue = append(matchesValue, item2)
			continue
		}
		row := decisionFields(item2)
		details := decisionFields(result)
		found := details.Remove("forfeit")
		if found == nil {
			found = new(jsonx.Value{})
		}
		row.Insert("result", rulesObj(details))
		matchesValue = append(matchesValue, rulesObj(row))
	}
	fields.Insert("matches", tourRows(matchesValue))
	return rulesObj(fields), nil
}

func tourDecodeState(raw string) (TourStoredState, error) {
	state, err := jsonx.Decode[TourStoredState](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return TourStoredState{}, DbError{Message: guardJSONError(raw, bad)}
	}
	if !gapSlug(state.Slug) {
		return TourStoredState{}, DbError{Message: "invalid slug in tournament state: " + simDebug(state.Slug)}
	}
	return state, nil
}

func tourStatePath(h *Host, root, slug string) (string, error) {
	dir := root
	for _, part := range []string{".scratch", "tournaments", slug, "bracket.json"} {
		dir = nativeJoin(dir, part)
		if err := boardCheckLink(h, dir, "tournament path"); err != nil {
			return "", err
		}
	}
	v, err := boardContained(h, root, dir)
	if err != nil {
		return "", err
	}
	return v, nil
}

func tourBoundPath(h *Host, root, path string, state TourStoredState) (string, error) {
	expected, err := tourStatePath(h, root, state.Slug)
	if err != nil {
		return "", err
	}
	candidate, err := proofContained(h, path, root)
	if err != nil {
		return "", err
	}
	ok := fenceCase(candidate) != fenceCase(expected)
	if !ok {
		v2 := fenceCase(root)
		v, err := proofRoot(h, state.Root)
		if err != nil {
			return "", err
		}
		ok = v2 != fenceCase(v)
	}
	if ok {
		return "", DbError{Message: "tournament state " + path + " does not match contained path " + expected}
	}
	return expected, nil
}

func tourLoad(h *Host, dir string) (string, string, jsonx.Value, error) {
	if err := boardCheckLink(h, dir, "tournament directory"); err != nil {
		return "", "", jsonx.Value{}, err
	}
	v, err := boardReal(h, dir)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	path := nativeJoin(v, "bracket.json")
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		return "", "", jsonx.Value{}, DbError{Message: "missing or unsafe tournament state: " + path}
	}
	if meta.Kind != sys.KindFile {
		return "", "", jsonx.Value{}, DbError{Message: "missing or unsafe tournament state: " + path}
	}
	v2, err := dagRead(h, path)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	state, err := tourDecodeState(v2)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	root, err := proofRoot(h, state.Root)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	expected, err := tourBoundPath(h, root, path, state)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	v3, err := tourStateValue(state)
	if err != nil {
		return "", "", jsonx.Value{}, err
	}
	return root, expected, v3, nil
}

func tourSave(h *Host, path, root string, state jsonx.Value) error {
	decoded, err := tourDecodeState(state.Encode())
	if err != nil {
		return err
	}
	safe, err := proofRoot(h, root)
	if err != nil {
		return err
	}
	expected, err := tourBoundPath(h, safe, path, decoded)
	if err != nil {
		return err
	}
	clean, err := tourStateValue(decoded)
	if err != nil {
		return err
	}
	if err := proofWrite(h, expected, safe, prettyJSON(clean.Encode())+"\n"); err != nil {
		return err
	}
	return nil
}

func tourInit(h *Host, root string, slug, prompt string, count int, force bool) (jsonx.Value, error) {
	safe, err := proofRoot(h, root)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !gapSlug(slug) {
		return jsonx.Value{}, DbError{Message: "--slug must be kebab-case (a-z0-9 and '-')"}
	}
	start := 0
	for start < len(prompt) && strings.HasPrefix(prompt[start:len(prompt)], "\ufeff") {
		start += 3
	}
	clean := rt.Trim(prompt[start:len(prompt)])
	if clean == "" {
		return jsonx.Value{}, DbError{Message: "--prompt must be non-empty"}
	}
	path, err := tourStatePath(h, safe, slug)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !force {
		v, _ := h.Fs.Exists(path)
		if v {
			return jsonx.Value{}, DbError{Message: "tournament already exists at " + path + " (pass --force to overwrite)"}
		}
	}
	entrants, err := tourLenses(count)
	if err != nil {
		return jsonx.Value{}, err
	}
	matchesValue := tourBracket(entrants)
	blind := analyzeSeeds(clean).SeedBlindPrompt
	state, err := tourStateValue(TourStoredState{
		Slug:            slug,
		Root:            safe,
		Prompt:          clean,
		SeedBlindPrompt: blind,
		EntrantCount:    count,
		Entrants:        entrants,
		Matches:         matchesValue,
	})
	if err != nil {
		return jsonx.Value{}, err
	}
	if _, err := grillScratch(h, safe); err != nil {
		return jsonx.Value{}, err
	}
	if err := proofWrite(h, path, safe, prettyJSON(state.Encode())+"\n"); err != nil {
		return jsonx.Value{}, err
	}
	var result rt.Map[string, jsonx.Value]
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return jsonx.Value{}, DbError{Message: "missing tournament directory"}
	}
	result.Insert("dir", jsonx.String(dir))
	for _, key := range []string{"seed_blind_prompt", "entrant_count", "entrants", "matches"} {
		v2, _ := state.Get(key)
		result.Insert(key, v2)
	}
	return rulesObj(result), nil
}
