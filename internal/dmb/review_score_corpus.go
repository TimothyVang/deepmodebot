package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Review case IDs allow COM0 and LPT0. The capture path policy excludes both.
func rvReserved(stem string) bool {
	return !strings.HasSuffix(stem, "0") && e2eReserved(stem)
}

func rvPortableID(id string) bool {
	if id == "" || !rt.IsASCIIAlnum(id[0]) || rvReserved(id) {
		return false
	}
	for _, c := range []byte(id) {
		if !rt.IsASCIIAlnum(c) && c != 45 && c != 95 {
			return false
		}
	}
	return true
}

func rvLabels(item jsonx.Value, id string, bug bool, labels *rt.Set[string]) error {
	expected, err := rvOptional(item, "expected_bugs")
	if err != nil {
		return err
	}
	if !bug {
		if !(len(expected) == 0) {
			return UsageError{Message: "clean control has expected bug labels: " + id}
		}
		return nil
	}
	if len(expected) == 0 {
		return UsageError{Message: "bug case has no expected label: " + id}
	}
	duplicate := false
	for _, candidate := range expected {
		label, err := rvText(candidate, "expected bug label")
		if err != nil {
			return err
		}
		if !labels.Insert(label) {
			duplicate = true
		}
	}
	if duplicate {
		return UsageError{Message: "expected bug labels must be globally unique: " + id}
	}
	return nil
}

func rvPair(pair string, members []jsonx.Value) error {
	if len(members) != 2 {
		return UsageError{Message: "invalid matched-patch pair: " + pair}
	}
	var i int
	if boardDisplay(members[0], "input_direction", "") == "reverse-repair" {
		i = 0
	} else {
		i = 1
	}
	var reverse jsonx.Value = members[i]
	var forward jsonx.Value = members[1-i]
	if boardDisplay(reverse, "input_direction", "") != "reverse-repair" || boardDisplay(forward, "input_direction", "") != "forward-repair" || boardDisplay(reverse, "project", "") != boardDisplay(forward, "project", "") || boardDisplay(reverse, "split", "") != boardDisplay(forward, "split", "") {
		return UsageError{Message: "invalid matched-patch pair: " + pair}
	}
	before, _ := reverse.Get("context")
	after, _ := forward.Get("context")
	if boardDisplay(before, "repository", "") != boardDisplay(after, "repository", "") || boardDisplay(before, "base", "") != boardDisplay(reverse, "commit", "") || boardDisplay(after, "head", "") != boardDisplay(forward, "commit", "") || boardDisplay(before, "head", "") != boardDisplay(after, "base", "") || boardDisplay(reverse, "commit", "") != boardDisplay(forward, "commit", "") {
		return UsageError{Message: "paired context must match immutable forward and reverse patch heads: " + pair}
	}
	return nil
}

func rvValidateCorpus(corpus jsonx.Value) error {
	v, _ := corpus.Get("schema")
	if !rt.Equal(v.AsInt(), new(1)) {
		return UsageError{Message: "unsupported corpus schema"}
	}
	var ids rt.Set[string]
	var labels rt.Set[string]
	var projects rt.Map[string, string]
	var splits rt.Set[string]
	var pairs rt.Map[string, []jsonx.Value]
	bugs := 0
	v2, _ := corpus.Get("cases")
	v3, err := rvArray(v2, "cases")
	if err != nil {
		return err
	}
	for _, item := range v3 {
		id := boardDisplay(item, "id", "")
		if !rvPortableID(id) {
			return UsageError{Message: "case ids must be portable directory slugs"}
		}
		if !ids.Insert(rt.AsciiLower(id)) {
			return UsageError{Message: "duplicate case id"}
		}
		v4, _ := item.Get("split")
		split, err := rvText(v4, "split")
		if err != nil {
			return err
		}
		v5, _ := item.Get("kind")
		kind, err := rvText(v5, "kind")
		if err != nil {
			return err
		}
		if !ciIn([]string{"calibration", "holdout"}, split) || !ciIn([]string{"bug", "clean"}, kind) {
			return UsageError{Message: "invalid case classification: " + id}
		}
		v6, _ := item.Get("diff")
		if _, err := rvText(v6, "diff"); err != nil {
			return err
		}
		v7, _ := item.Get("source_url")
		if _, err := rvText(v7, "source URL"); err != nil {
			return err
		}
		v8, _ := item.Get("commit")
		commit, err := rvText(v8, "commit")
		if err != nil {
			return err
		}
		if !rvHexID(cockpitStr(commit), []int32{40, 64}) {
			return UsageError{Message: "case commit must be a full object ID: " + id}
		}
		if err := rvLabels(item, id, kind == "bug", &labels); err != nil {
			return err
		}
		if kind == "bug" {
			bugs++
		}
		v9, _ := item.Get("project")
		project, err := rvText(v9, "project")
		if err != nil {
			return err
		}
		v10, ok9 := projects.Get(project)
		if !ok9 {
			v10 = split
		}
		if v10 != split {
			return UsageError{Message: "project " + project + " crosses calibration and holdout"}
		}
		projects.Insert(project, split)
		splits.Insert(split)
		v11, _ := item.Get("pair")
		pair, err := rvText(v11, "matched-patch pair")
		if err != nil {
			return err
		}
		found := pairs.Remove(pair)
		if found == nil {
			found = new([]jsonx.Value{})
		}
		members := *found
		members = append(members, item)
		pairs.Insert(pair, members)
		if err := rvValidateContext(item, id); err != nil {
			return err
		}
	}
	if bugs < 4 || splits.Len() != 2 {
		return UsageError{Message: "corpus requires at least four bugs across two projects and project-separated splits"}
	}
	keys := slices.Clone(pairs.Keys())
	rt.Sort(keys)
	for _, pair := range keys {
		v4, _ := pairs.GetClone(pair)
		if err := rvPair(pair, v4); err != nil {
			return err
		}
	}
	return nil
}

func rvValidateContext(item jsonx.Value, id string) error {
	context, _ := item.Get("context")
	ok13 := hookString(context, "repository") == nil
	if !ok13 {
		v12, _ := context.Get("base")
		ok13 = !rvHexID(v12, []int32{40, 64})
	}
	ok15 := ok13
	if !ok15 {
		v13, _ := context.Get("head")
		ok15 = !rvHexID(v13, []int32{40, 64})
	}
	if ok15 {
		return UsageError{Message: "missing or invalid case-pinned context metadata: " + id}
	}
	return nil
}

func rvScoringCases(corpus jsonx.Value) (rt.Map[string, jsonx.Value], error) {
	var cases rt.Map[string, jsonx.Value]
	var ids rt.Set[string]
	var labels rt.Set[string]
	v, _ := corpus.Get("cases")
	v2, err := rvArray(v, "corpus cases")
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, err
	}
	for _, item := range v2 {
		v3, _ := item.Get("id")
		id, err := rvText(v3, "case id")
		if err != nil {
			return rt.Map[string, jsonx.Value]{}, err
		}
		if !ids.Insert(rt.AsciiLower(id)) {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "duplicate corpus case: " + id}
		}
		kind := boardDisplay(item, "kind", "")
		if kind != "bug" && kind != "clean" {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "invalid case classification: " + id}
		}
		if err := rvLabels(item, id, kind == "bug", &labels); err != nil {
			return rt.Map[string, jsonx.Value]{}, err
		}
		cases.Insert(id, item)
	}
	return cases, nil
}

func rvLoadCorpus(h *Host, path string) (jsonx.Value, error) {
	corpus, err := rvLoad(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := rvValidateCorpus(corpus); err != nil {
		return jsonx.Value{}, err
	}
	return corpus, nil
}

func rvPrepare(h *Host, root, corpus string) (string, error) {
	var data jsonx.Value
	if corpus == "-" {
		v, err := controlPacket(h)
		if err != nil {
			return "", err
		}
		data = v
	} else {
		v, err := rvLoad(h, nativeJoin(root, corpus))
		if err != nil {
			return "", err
		}
		data = v
	}
	if err := rvValidateCorpus(data); err != nil {
		return "", err
	}
	count := len(rulesRows(data, "cases"))
	return "validated " + strconv.Itoa(count) + " cases; canonical corpus sha256 " + reviewScoreDigest(data) + "\nNo downloads or target code execution performed.\n", nil
}
