package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func grillBoardSection(slug string, result BoardHookResult) (string, jsonx.Value) {
	fresh := rt.Or(result.VerifiedFresh, 0)
	total := rt.Or(result.Total, 0)
	meta := "{\"slug\":" + jsonx.Encode(slug) + ",\"total\":" + strconv.Itoa(total) + ",\"verdict\":" + jsonx.Encode(result.Status) + ",\"verified_fresh\":" + strconv.Itoa(fresh) + "}"
	md := "\n## Spec-to-100 Scoreboard Under Prosecution\nChallenge EVERY claimed 100/100 spec below: verify its proof command is non-tautological, covers edge cases, and matches the current diff with zero regressions.\n\n- Board slug: `" + slug + "` | status: `" + result.Status + "` | verified_fresh: `" + strconv.Itoa(fresh) + "/" + strconv.Itoa(total) + "`\n"
	v, err := jsonx.Parse(meta)
	if err != nil {
		v = jsonx.Value{}
	}
	return md, v
}

func grillScoreboard(h *Host, root string, slug *string) (string, jsonx.Value) {
	found := boardResolve(h, root, slug, nil)
	if found == nil {
		return "", jsonx.Value{}
	}
	result, err := boardHookFinish(h, root, new(*found), "", true, false)
	if err != nil {
		result = BoardHookResult{}
	}
	return grillBoardSection(*found, result)
}

type GrillQualityMeta struct {
	AcksCount            int    `json:"acks_count,required"`
	AcksTampered         bool   `json:"acks_tampered,required"`
	AddedOutliers        int    `json:"added_outliers,required"`
	BlockingOutliers     int    `json:"blocking_outliers,required"`
	BlockingWorse        int    `json:"blocking_worse,required"`
	Headline             string `json:"headline,required"`
	NewTrivialWrappers   int    `json:"new_trivial_wrappers,required"`
	SignificantWorse     int    `json:"significant_worse,required"`
	TrivialWrappersAfter int    `json:"trivial_wrappers_after,required"`
}

func grillQualitySection(diff CqDiffReport, acks rt.Map[string, CqAckEntry], tampered bool) (string, jsonx.Value) {
	summary := cqBrief(diff, acks, true)
	if summary == "" {
		return "", jsonx.Value{}
	}
	count := 0
	for _, key := range acks.Keys() {
		found := acks.Lookup(key)
		if found == nil {
			continue
		}
		if slices.Contains(diff.FilesCompared, found.File) {
			count++
		}
	}
	meta := GrillQualityMeta{
		AcksCount:            count,
		AcksTampered:         tampered,
		AddedOutliers:        len(diff.AddedOutliers),
		BlockingOutliers:     len(diff.BlockingOutliers),
		BlockingWorse:        len(diff.BlockingWorse),
		Headline:             diff.Headline,
		NewTrivialWrappers:   len(diff.NewTrivialWrappers),
		SignificantWorse:     len(diff.SignificantWorse),
		TrivialWrappersAfter: diff.ErosionAfter.TrivialWrappersCount,
	}
	v, err := jsonx.Parse(jsonx.Encode(meta))
	if err != nil {
		v = jsonx.Value{}
	}
	return "\n## Code Quality Backpressure\n" + summary, v
}

func grillQuality(h *Host, root string, base *string, files *[]string) (string, jsonx.Value) {
	if !cqEnabled(h, root) {
		return "", jsonx.Value{}
	}
	found := files
	if found == nil {
		found = new([]string{})
	}
	diff := cqDiff(h, root, base, false, *found, false)
	acks, tampered := cqAcks(h, root)
	return grillQualitySection(diff, acks, tampered)
}
