package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ImpactDelivery_ImpactLaunchCapsArePositiveWholeUnitsWithFifteenSecondsOfGrace(t *testing.T) {
	v, err := impactTimeout("3s")
	if err != nil {
		t.Fatal(err)
	}
	if v != 18 {
		t.Fatal("assert failed: v != 18")
	}
	v2, err := impactTimeout("5m")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 315 {
		t.Fatal("assert failed: v2 != 315")
	}
	v3, err := impactTimeout("2h")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 7215 {
		t.Fatal("assert failed: v3 != 7215")
	}
	for _, bad := range []string{"", "s", "0s", "01m", "+1h", "1.5m", "60", "18446744073709551615s", "18446744073709551615h"} {
		if rt.Try(impactTimeout(bad)).Err == nil {
			t.Fatal("assert failed: rt.Try(impactTimeout(bad)).Err == nil")
		}
	}
}

func Test_ImpactDelivery_ImpactLaunchPacketRejectsExtraFieldsAndDeliveryRequiresExplicitDryRunState(t *testing.T) {
	packet, err := jsonx.Parse(`{"model":"m","max_cost":1,"max_time":"30s","skills":["example"],"prompt":"task"}`)
	if err != nil {
		t.Fatal(err)
	}
	input, err := impactLaunchPacket(packet, false)
	if err != nil {
		t.Fatal(err)
	}
	v, err := impactLaunchLimits(input)
	if err != nil {
		t.Fatal(err)
	}
	if v != 45 {
		t.Fatal("assert failed: v != 45")
	}
	if rt.Try(impactLaunchPacket(packet, true)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactLaunchPacket(packet, true)).Err == nil")
	}
	fields := decisionFields(packet)
	fields.Insert("extra", jsonx.Value{})
	if rt.Try(impactLaunchPacket(rulesObj(fields), false)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactLaunchPacket(rulesObj(fields), false)).Err == nil")
	}
	input.MaxCost = 0.0
	if rt.Try(impactLaunchLimits(input)).Err == nil {
		t.Fatal("assert failed: rt.Try(impactLaunchLimits(input)).Err == nil")
	}
}

func Test_ImpactDelivery_ImpactDeliveryBindsTheSavedModelModeAccountingCapAndCompleteSelectionDigest(t *testing.T) {
	selection, err := jsonx.Parse(`{"model":"m","dry_run":true,"accounting_cap":0.25,"note":"évidence"}`)
	if err != nil {
		t.Fatal(err)
	}
	input := ImpactLaunch{
		Model:           "m",
		MaxCost:         0.25,
		MaxTime:         "30s",
		Skills:          []string{"example"},
		Prompt:          "inspect",
		DryRun:          true,
		SelectionDigest: reviewScoreDigest(selection),
	}
	if err := impactCheckSelection(selection, input); err != nil {
		t.Fatal(err)
	}
	input.MaxCost = 1.0
	if rt.TryUnit(impactCheckSelection(selection, input)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(impactCheckSelection(selection, input)).Err == nil")
	}
	input.MaxCost = 0.25
	input.SelectionDigest = "changed"
	if rt.TryUnit(impactCheckSelection(selection, input)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(impactCheckSelection(selection, input)).Err == nil")
	}
}

func Test_ImpactDelivery_ImpactDeliveryDryRunUsesOnlyPinnedSkillsProtectsPromptArgumentsAndPreservesPriorEvidence(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/run/skills/example"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/run/skills/example/SKILL.md", "example"); err != nil {
		t.Fatal(err)
	}
	input := ImpactLaunch{Model: "m", MaxCost: 0.25, MaxTime: "30s", Skills: []string{"example"}, Prompt: "--not-a-flag", DryRun: true}
	args, err := impactDeliveryArgs(h, "/run", "/repo", input)
	if err != nil {
		t.Fatal(err)
	}
	skill, err := workflowInside(h, "/run", "skills/example")
	if err != nil {
		t.Fatal(err)
	}
	if !(slices.Contains(args, "--extra-arg=--skill="+skill) && slices.Contains(args, "--extra-arg=--no-skills")) {
		t.Fatal("assert failed: !(slices.Contains(args, \"--extra-arg=--skill=\" + skill) && slices.Contains(args, \"--extra-arg=--no-skills\"))")
	}
	if !(slices.Contains(args, "--extra-arg=--max-cost=0.25") && slices.Contains(args, "--force-gates")) {
		t.Fatal("assert failed: !(slices.Contains(args, \"--extra-arg=--max-cost=0.25\") && slices.Contains(args, \"--force-gates\"))")
	}
	if !(args[len(args)-3] == "--dry-run" && args[len(args)-2] == "--" && args[len(args)-1] == "--not-a-flag") {
		t.Fatal("assert failed: !(args[len(args) - 3] == \"--dry-run\" && args[len(args) - 2] == \"--\" && args[len(args) - 1] == \"--not-a-flag\")")
	}
	if rt.Try(impactSkills(h, "/run/skills", []string{"example", "example"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactSkills(h, \"/run/skills\", []string{\"example\", \"example\"})).Err == nil")
	}
	if rt.Try(impactSkills(h, "/run/skills", []string{"../example"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactSkills(h, \"/run/skills\", []string{\"../example\"})).Err == nil")
	}
	if rt.Try(impactSkills(h, "/run/skills", []string{"absent"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactSkills(h, \"/run/skills\", []string{\"absent\"})).Err == nil")
	}
	if err := h.Fs.WriteText("/run/events.jsonl", "existing"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(impactNewEvidence(h, "/run", []string{"events.jsonl"}, "attempt")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(impactNewEvidence(h, \"/run\", []string{\"events.jsonl\"}, \"attempt\")).Err == nil")
	}
	v, err := h.Fs.ReadText("/run/events.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if v != "existing" {
		t.Fatal("assert failed: v != \"existing\"")
	}
}
