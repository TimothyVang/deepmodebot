package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LeaseCase struct {
	Task        jsonx.Value
	Fingerprint []string
}

func leaseFiles(files jsonx.Value, index LeaseUnicode) (string, error) {
	if err := impactTaskFiles(files); err != nil {
		return "", err
	}
	var normalized rt.Map[string, string]
	for _, key := range ompKeys(files) {
		normalized.Insert(leaseNormalize(key, index, false), leaseNormalize(boardDisplay(files, key, ""), index, true))
	}
	keys := slices.Clone(normalized.Keys())
	rt.Sort(keys)
	var parts []string
	for _, key2 := range keys {
		value, _ := normalized.Get(key2)
		parts = append(parts, jsonx.Encode(key2)+": "+jsonx.Encode(value))
	}
	return hex.EncodeToString(rt.SHA256([]byte("{" + strings.Join(parts, ", ") + "}"))), nil
}

func leaseFingerprint(task jsonx.Value, index LeaseUnicode) ([]string, error) {
	id, _, _, err := impactCaseIdentity(task)
	if err != nil {
		return nil, err
	}
	if !impactValidID(id) {
		return nil, UsageError{Message: "invalid identifier: " + id}
	}
	if !ciIn([]string{"bugfix", "feature", "review", "ui", "workflow"}, boardDisplay(task, "lane", "")) {
		return nil, UsageError{Message: "unknown task lane"}
	}
	prompt := leaseNormalize(boardDisplay(task, "prompt", ""), index, true)
	oracle := leaseNormalize(boardDisplay(task, "oracle", ""), index, true)
	if prompt == "" || oracle == "" {
		return nil, UsageError{Message: "empty normalized prompt or oracle"}
	}
	v, _ := task.Get("files")
	v2, err := leaseFiles(v, index)
	if err != nil {
		return nil, err
	}
	v3, _ := task.Get("reference")
	v4, err := leaseFiles(v3, index)
	if err != nil {
		return nil, err
	}
	return []string{id, prompt, oracle, v2, v4}, nil
}

func leaseChars(text string) []string {
	var chars []string
	for c := range rt.Chars(text) {
		s := ""
		s += string(rune(c))
		chars = append(chars, s)
	}
	return chars
}

// SequenceMatcher with autojunk disabled. The character-count
// bounds avoid constructing a diff for obviously dissimilar prompts.
func leaseNear(a, b string) bool {
	var counts rt.Map[uint32, int]
	n := 0
	m := 0
	common := 0
	for ch := range rt.Chars(a) {
		c := ch
		n++
		v, _ := counts.Get(c)
		counts.Insert(c, v+1)
	}
	for ch := range rt.Chars(b) {
		c := ch
		m++
		left, _ := counts.Get(c)
		if left != 0 {
			common++
			counts.Insert(c, left-1)
		}
	}
	if common*20 < 9*(n+m) {
		return false
	}
	matchesValue := n
	for _, span := range outcomeChanges(leaseChars(a), leaseChars(b), false) {
		matchesValue -= span.X - span.A
	}
	return matchesValue*20 >= 9*(n+m)
}

func leaseCollides(candidate []string, blocked [][]string) bool {
	for _, other := range blocked {
		for i := range 5 {
			if candidate[i] == other[i] {
				return true
			}
		}
		if leaseNear(candidate[1], other[1]) {
			return true
		}
	}
	return false
}

func leaseChoose(candidates []LeaseCase, excluded, previous [][]string) ([]LeaseCase, error) {
	var selected []LeaseCase
	blocked := rt.Clone(excluded)
	for _, row := range previous {
		blocked = append(blocked, slices.Clone(row))
	}
	var counts rt.Map[string, int]
	for _, candidate := range candidates {
		lane := boardDisplay(candidate.Task, "lane", "")
		count, _ := counts.Get(lane)
		if count >= 6 || leaseCollides(candidate.Fingerprint, blocked) {
			continue
		}
		selected = append(selected, rt.Clone(candidate))
		counts.Insert(lane, count+1)
		blocked = append(blocked, slices.Clone(candidate.Fingerprint))
		if len(selected) == 30 {
			return selected, nil
		}
	}
	return nil, UsageError{Message: "insufficient fresh cases per lane: " + jsonx.Encode(counts)}
}

func leaseCandidates(h *Host, sources []string, index LeaseUnicode, seed jsonx.Value) ([]LeaseCase, error) {
	var candidates []LeaseCase
	for _, path := range sources {
		v, err := impactReadCorpus(h, path)
		if err != nil {
			return nil, err
		}
		v2, err := impactSummaryArray(v, "corpus must be a JSON array: "+path)
		if err != nil {
			return nil, err
		}
		for _, row := range v2 {
			v3, err := leaseFingerprint(row, index)
			if err != nil {
				return nil, err
			}
			candidates = append(candidates, LeaseCase{Task: row, Fingerprint: v3})
		}
	}
	rng, err := impactRandom(seed)
	if err != nil {
		return nil, err
	}
	n := len(candidates)
	for n > 1 {
		j := impactBelow(&rng, n)
		n--
		candidates[n], candidates[j] = candidates[j], candidates[n]
	}
	return candidates, nil
}
