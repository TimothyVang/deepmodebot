package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GrillQuality_SelfGrillScoreboardUsesStopVerdictAndDefaultsMissingCountsToZero(t *testing.T) {
	md, meta := grillBoardSection("task", BoardHookResult{Status: "paused", Total: new(2)})
	if !strings.HasSuffix(md, "- Board slug: `task` | status: `paused` | verified_fresh: `0/2`\n") {
		t.Fatal("assert failed: !strings.HasSuffix(md, \"- Board slug: `task` | status: `paused` | verified_fresh: `0/2`\\n\")")
	}
	if boardDisplay(meta, "verdict", "") != "paused" {
		t.Fatal("assert failed: boardDisplay(meta, \"verdict\", \"\") != \"paused\"")
	}
	v, _ := meta.Get("verified_fresh")
	if !rt.Equal(v.AsInt(), new(0)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(0))")
	}
}

func Test_GrillQuality_SelfGrillQualitySectionOnlyCountsAcknowledgementsOnComparedFiles(t *testing.T) {
	diff := cqCompare([]CqFunction{}, []CqFunction{})
	var acks rt.Map[string, CqAckEntry]
	empty, none := grillQualitySection(diff, acks, false)
	if !(empty == "" && none.IsNull()) {
		t.Fatal("assert failed: !(empty == \"\" && none.IsNull())")
	}
	diff.FilesCompared = append(diff.FilesCompared, "a.rs")
	for _, name := range []string{"a.rs", "b.rs"} {
		acks.Insert(name, CqAckEntry{
			FnKey:     name + "::main",
			File:      name,
			Name:      "main",
			Line:      1,
			Metrics:   CqDiffMetricValues{Cognitive: 4, Cyclomatic: 3, Nesting: 2, Npath: 1, Exits: 1},
			Reason:    "tradeoff for " + name,
			AckedUtc:  "",
			AckSha256: "",
		})
	}
	md, meta := grillQualitySection(diff, acks, true)
	if !(strings.Contains(md, "tradeoff for a.rs") && !strings.Contains(md, "tradeoff for b.rs")) {
		t.Fatal("assert failed: !(strings.Contains(md, \"tradeoff for a.rs\") && !strings.Contains(md, \"tradeoff for b.rs\"))")
	}
	v, _ := meta.Get("acks_count")
	if !(rt.Equal(v.AsInt(), new(1)) && mcpBool(meta, "acks_tampered")) {
		t.Fatal("assert failed: !(rt.Equal(v.AsInt(), new(1)) && mcpBool(meta, \"acks_tampered\"))")
	}
}
