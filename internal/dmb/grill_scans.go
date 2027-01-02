package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var grillBackendExts []string = []string{"py", "go", "rs", "blood", "cs", "fs", "ts", "js", "mjs", "java", "kt", "sql", "c", "cc", "cpp"}

func grillText(h *Host, root, rel string) *string {
	path := nativeJoin(root, rel)
	if !fileExists(h, path) {
		return nil
	}
	return rt.Try(h.Fs.ReadText(path)).Option()
}

func grillBackendPerfTraps(h *Host, root string, files []string) []jsonx.Value {
	var out []jsonx.Value
	rules := promptDiffRules()
	for _, rel := range files {
		v, _ := rt.Extension(rel)
		ext := rt.AsciiLower(v)
		if !slices.Contains(grillBackendExts, ext) || matches(rules, "test_path", rel) {
			continue
		}
		found := grillText(h, root, rel)
		if found == nil {
			continue
		}
		for _, hit := range perfScan(rel, *found, ext) {
			row := ProofFinding{File: hit.File, Line: hit.Line, Message: hit.Message, RuleID: hit.Rule, Severity: hit.Severity}
			v2, err := jsonx.Parse(jsonx.Encode(row))
			if err != nil {
				v2 = jsonx.Value{}
			}
			out = append(out, v2)
		}
	}
	return out
}

func grillProofEscapes(h *Host, root string, files []string) []jsonx.Value {
	var out []jsonx.Value
	rules := promptDiffRules()
	proofs := proofRules()
	for _, rel := range files {
		v, _ := rt.Extension(rel)
		ext := rt.AsciiLower(v)
		if !slices.Contains(proofExts, ext) || matches(rules, "test_path", rel) {
			continue
		}
		found := grillText(h, root, rel)
		if found == nil {
			continue
		}
		for _, hit := range proofScan(rel, *found, proofs) {
			v2, err := jsonx.Parse(jsonx.Encode(hit))
			if err != nil {
				v2 = jsonx.Value{}
			}
			out = append(out, v2)
		}
	}
	return out
}

type GrillRewardRow struct {
	File     string `json:"file,required"`
	Fix      string `json:"fix,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
	Rule     string `json:"rule,required"`
	Severity string `json:"severity,required"`
}

func grillRewardRows(rel, text string, added []SlopLine, hunks []RewardHunk) []jsonx.Value {
	// A deletion-only patch still needs its original hunks for weakening checks.
	var findings []SlopFinding
	if len(added) == 0 {
		var lines []SlopLine
		for _, line := range rt.Lines(text) {
			lines = append(lines, SlopLine{Number: len(lines) + 1, Text: line})
		}
		findings = rewardScan(rel, lines, hunks, text, false)
	} else {
		findings = rewardScan(rel, added, hunks, text, false)
	}
	var out []jsonx.Value
	for _, hit := range findings {
		row := GrillRewardRow{File: hit.File, Fix: hit.Fix, Line: hit.Line, Message: hit.Message, Rule: hit.Rule, Severity: hit.Severity}
		v, err := jsonx.Parse(jsonx.Encode(row))
		if err != nil {
			v = jsonx.Value{}
		}
		out = append(out, v)
	}
	return out
}

func grillRewardHacks(h *Host, root string, files []string, base *string, staged bool) []jsonx.Value {
	if len(files) == 0 {
		return []jsonx.Value{}
	}
	head := quotaGit(h, root, []string{"rev-parse", "--verify", "HEAD"}) != nil
	changes := slopSnapshot(h, root, staged, files, rt.Or(base, ""), head)
	var out []jsonx.Value
	for _, rel := range files {
		found := grillText(h, root, rel)
		if found == nil {
			continue
		}
		added, hunks := rewardHunks(h, changes, rel)
		for _, row := range grillRewardRows(rel, *found, added, hunks) {
			out = append(out, row)
		}
	}
	return out
}

func grillUIFindings(h *Host, root string, files []string) []jsonx.Value {
	var out []jsonx.Value
	for _, rel := range files {
		found := grillText(h, root, rel)
		if found == nil {
			continue
		}
		for _, hit := range uiScan(rel, *found) {
			v, err := jsonx.Parse(jsonx.Encode(hit))
			if err != nil {
				v = jsonx.Value{}
			}
			out = append(out, v)
		}
	}
	return out
}

func grillUIReceiptStatus(h *Host, root string, files []string) string {
	if len(files) == 0 {
		return "none"
	}
	path := nativeJoin(root, ".scratch/ui-gate/ui-gate-receipt.json")
	if !fileExists(h, path) {
		return "missing (.scratch/ui-gate/ui-gate-receipt.json not found)"
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return "invalid (unreadable JSON)"
	}
	receipt, err := jsonx.Parse(raw)
	if err != nil {
		return "invalid (unreadable JSON)"
	}
	if !mcpBool(receipt, "ok") {
		v2 := "failed ("
		v, _ := receipt.Get("counts")
		return v2 + orderedJSON(v) + ")"
	}
	hashes, _ := receipt.Get("file_hashes")
	var stale []string
	if hashes.IsObject() {
		keys := hashes.Keys()
		if len(keys) == 0 {
			return "fresh (ok=true)"
		}
		for _, rel := range files {
			value, ok3 := hashes.Get(rel)
			if !ok3 {
				v3, _ := hashes.Get(structureLeaf(rel))
				value = v3
			}
			found := value.AsString()
			if found == nil {
				continue
			}
			target := nativeJoin(root, rel)
			if !fileExists(h, target) {
				continue
			}
			bytesValue, err := h.Fs.Read(target)
			if err != nil {
				continue
			}
			if hex.EncodeToString(rt.SHA256(bytesValue)) != *found {
				stale = append(stale, rel)
			}
			if len(stale) == 3 {
				break
			}
		}
	}
	if !(len(stale) == 0) {
		return "stale (modified since capture: " + strings.Join(stale, ", ") + ")"
	}
	return "fresh (ok=true)"
}
