package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactAgent_AgentPlansRequirePositiveCapsAndSeparateControlFlags(t *testing.T) {
	args := []string{"plan", "--id=test", "--model=x/y", "--baseline=A", "--candidate=B", "--max-cost=0.3"}
	if rt.Try(impactPlanOptions(args)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanOptions(args)).Err == nil")
	}
	args = append(args, "--max-time=5m")
	opt, err := impactPlanOptions(args)
	if err != nil {
		t.Fatal(err)
	}
	if !(opt.Model == "x/y" && opt.MaxCost == 0.3 && opt.MaxTime == "5m") {
		t.Fatal("assert failed: !(opt.Model == \"x/y\" && opt.MaxCost == 0.3 && opt.MaxTime == \"5m\")")
	}
	args = append(args, "--controls")
	if rt.Try(impactPlanOptions(args)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactPlanOptions(args)).Err == nil")
	}
}

func Test_ImpactAgent_ImpactInstallsThePinnedSkillAndRequestsConfidenceOnlyUnderProtocolOne(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	// git archive --format=zip -0 of a single edit/SKILL.md
	zip := "504b03040a0000000000486e9b5d00000000000000000000000005000900656469742f5554050001f96b316b"
	zip += "504b03040a0000000000486e9b5d7932682a05000000050000000d000900656469742f534b494c4c2e6d645554050001f96b316b74776f0d0a"
	zip += "504b010200000a0000000000486e9b5d000000000000000000000000050009000000000000001000000000000000656469742f5554050001f96b316b"
	zip += "504b010200000a0000000000486e9b5d7932682a05000000050000000d000900000000000100000000002c000000656469742f534b494c4c2e6d645554050001f96b316b"
	zip += "504b0506000000000200020080000000650000000000"
	v, err := rt.HexDecode(zip)
	if err != nil {
		t.Fatal(err)
	}
	source := OutcomeSkills{Archive: v, Prefix: "", Command: "run $ARGUMENTS now", Commit: "abc"}
	settings, err := jsonx.Parse(`{"model":"a/b","max_cost":0.5,"max_time":"2m"}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, project := range []string{"/legacy", "/current"} {
		if err := h.Fs.MakeDirAll(project); err != nil {
			t.Fatal(err)
		}
		if project == "/current" {
			settings = tourPut(settings, "confidence_protocol", cockpitNum(1))
		}
		input, err := impactAgentInput(h, project, source, settings, "fix", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if !(len(input.Skills) == 1 && input.Skills[0] == "edit") {
			t.Fatal("assert failed: !(len(input.Skills) == 1 && input.Skills[0] == \"edit\")")
		}
		v2, err := h.Fs.ReadText(project + "/.omp/skills/edit/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if v2 != "two\r\n" {
			t.Fatal("assert failed: v2 != \"two\\r\\n\"")
		}
		if !(input.Model == "a/b" && input.MaxCost == 0.5 && input.MaxTime == "2m") {
			t.Fatal("assert failed: !(input.Model == \"a/b\" && input.MaxCost == 0.5 && input.MaxTime == \"2m\")")
		}
		if project == "/legacy" {
			if input.Prompt != "run fix now" {
				t.Fatal("assert failed: input.Prompt != \"run fix now\"")
			}
		} else if !(strings.HasPrefix(input.Prompt, "run fix now\n") && strings.HasSuffix(input.Prompt, "DMB_CONFIDENCE=<probability from 0 to 1>.")) {
			t.Fatal("assert failed: !(strings.HasPrefix(input.Prompt, \"run fix now\\n\") && strings.HasSuffix(input.Prompt, \"DMB_CONFIDENCE=<probability from 0 to 1>.\"))")
		}
	}
}

func Test_ImpactAgent_ImpactRetirementAndCompressionChangeOnlyTheSelectedSkillInTheCandidate(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	// Stored Git ZIP containing core/SKILL.md and edit/SKILL.md.
	zip := ""
	zip += "504b03040a000000000021719b5d00000000000000000000000005000900636f72652f55540500015f70316b504b03040a000000000021"
	zip += "719b5d1989dc630a0000000a0000000d000900636f72652f534b494c4c2e6d6455540500015f70316b72657175697265640d0a504b0304"
	zip += "0a000000000021719b5d00000000000000000000000005000900656469742f55540500015f70316b504b03040a000000000021719b5de1"
	zip += "26509910000000100000000d000900656469742f534b494c4c2e6d6455540500015f70316b7c2061207c2062207c0d0a74776f0d0a504b"
	zip += "010200000a000000000021719b5d000000000000000000000000050009000000000000001000000000000000636f72652f55540500015f"
	zip += "70316b504b010200000a000000000021719b5d1989dc630a0000000a0000000d000900000000000100000000002c000000636f72652f53"
	zip += "4b494c4c2e6d6455540500015f70316b504b010200000a000000000021719b5d0000000000000000000000000500090000000000000010"
	zip += "0000006a000000656469742f55540500015f70316b504b010200000a000000000021719b5de126509910000000100000000d0009000000"
	zip += "000001000000000096000000656469742f534b494c4c2e6d6455540500015f70316b504b0506000000000400040000010000da00000000"
	zip += "00"
	v, err := rt.HexDecode(zip)
	if err != nil {
		t.Fatal(err)
	}
	source := OutcomeSkills{Archive: v, Prefix: "", Command: "$ARGUMENTS", Commit: "pinned"}
	for _, dir := range []string{"/base", "/retire", "/compact"} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
		var retired string
		if dir == "/retire" {
			retired = "edit"
		} else {
			retired = ""
		}
		var compactValue string
		if dir == "/compact" {
			compactValue = "edit"
		} else {
			compactValue = ""
		}
		input, err := impactAgentInput(h, dir, source, jsonx.Value{}, "fix", retired, compactValue)
		if err != nil {
			t.Fatal(err)
		}
		if input.Skills[0] != "core" {
			t.Fatal("assert failed: input.Skills[0] != \"core\"")
		}
		v2, err := h.Fs.ReadText(dir + "/.omp/skills/core/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		if v2 != "required\r\n" {
			t.Fatal("assert failed: v2 != \"required\\r\\n\"")
		}
		path := dir + "/.omp/skills/edit/SKILL.md"
		if dir == "/retire" {
			if !(len(input.Skills) == 1 && !fileExists(h, path)) {
				t.Fatal("assert failed: !(len(input.Skills) == 1 && !fileExists(h, path))")
			}
		} else {
			if !(len(input.Skills) == 2 && input.Skills[1] == "edit") {
				t.Fatal("assert failed: !(len(input.Skills) == 2 && input.Skills[1] == \"edit\")")
			}
			var table string
			if dir == "/compact" {
				table = "| a|b |"
			} else {
				table = "| a | b |"
			}
			v3, err := h.Fs.ReadText(path)
			if err != nil {
				t.Fatal(err)
			}
			if v3 != table+"\r\ntwo\r\n" {
				t.Fatal("assert failed: v3 != table + \"\\r\\ntwo\\r\\n\"")
			}
		}
	}
}
