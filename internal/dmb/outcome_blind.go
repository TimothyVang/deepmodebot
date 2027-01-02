package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type BlindCandidate struct {
	Number int
	Index  int
	ID     string
}

func outcomeBlind(seed int64, candidates []string) (jsonx.Value, error) {
	var ids []BlindCandidate
	var labels []string
	for _, id := range candidates {
		var digits string
		if strings.HasPrefix(id, "+") {
			digits = id[1:]
		} else {
			digits = id
		}
		n, err := rt.ParseCount(digits)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "invalid candidate number: " + id}
		}
		index := len(ids)
		ids = append(ids, BlindCandidate{Number: n, Index: index, ID: id})
		cp := index + 65
		if cp >= 0xd800 {
			return jsonx.Value{}, UsageError{Message: "too many candidate labels"}
		}
		label := ""
		label += string(rune(uint32(uint32(cp))))
		labels = append(labels, label)
	}
	slices.SortStableFunc(ids, func(a BlindCandidate, b BlindCandidate) int {
		if a.Number < b.Number {
			return -1
		}
		if a.Number > b.Number {
			return 1
		}
		if a.Index < b.Index {
			return -1
		}
		if a.Index > b.Index {
			return 1
		}
		return 0
	})
	// The label stream uses seed + 1, including the endpoints of signed i64.
	var magnitude int
	if seed < 0 {
		magnitude = int(-(seed + 1))
	} else {
		magnitude = int(seed) + 1
	}
	rng, err := impactRandom(cockpitNum(magnitude))
	if err != nil {
		return jsonx.Value{}, err
	}
	n := len(labels)
	for n > 1 {
		j := impactBelow(&rng, n)
		n--
		labels[n], labels[j] = labels[j], labels[n]
	}
	var pairs []jsonx.Value
	for i := range len(ids) {
		pairs = append(pairs, tourRows([]jsonx.Value{cockpitStr(ids[i].ID), cockpitStr(labels[i])}))
	}
	return tourRows(pairs), nil
}

func outcomeBlindPacket(packet jsonx.Value) (jsonx.Value, error) {
	v, _ := packet.Get("seed")
	found := v.AsInt64()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "expected integer seed"}
	}
	seed := *found
	v2, _ := packet.Get("candidates")
	if !v2.IsList() {
		return jsonx.Value{}, UsageError{Message: "expected candidate IDs"}
	}
	items := v2.Items()
	var ids []string
	for i := range len(items) {
		found2 := items[i].AsString()
		if found2 == nil {
			return jsonx.Value{}, UsageError{Message: "expected candidate number"}
		}
		ids = append(ids, *found2)
	}
	v3, err := outcomeBlind(seed, ids)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}
