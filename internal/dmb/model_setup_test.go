package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_ModelSetup_ModelSetupShiftsDefaultRolesByBudgetWithoutIncreasingUnavailableEfforts(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	large, err := modelPlan(h, "/repo", []string{})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := large.Roles.Get("bug_fix")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new("claude-opus-5-5-xhigh-fast")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"claude-opus-5-5-xhigh-fast\"))")
	}
	medium, err := modelPlan(h, "/repo", []string{"--budget", "medium"})
	if err != nil {
		t.Fatal(err)
	}
	v2, ok2 := medium.Roles.Get("bug_fix")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsString(), new(modelOpus)) {
		t.Fatal("assert failed: !rt.Equal(v2.AsString(), new(modelOpus))")
	}
	v3, ok3 := medium.Roles.Get("arena_runners")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != `["claude-fable-5-2-medium","claude-opus-5-5-medium-fast","gemini-4-neon-high"]` {
		t.Fatal("assert failed: v3.Encode() != `[\"claude-fable-5-2-medium\",\"claude-opus-5-5-medium-fast\",\"gemini-4-neon-high\"]`")
	}
	small, err := modelPlan(h, "/repo", []string{"--budget=small"})
	if err != nil {
		t.Fatal(err)
	}
	v4, ok4 := small.Roles.Get("bug_fix")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v4.AsString(), new("claude-opus-5-5-medium-fast")) {
		t.Fatal("assert failed: !rt.Equal(v4.AsString(), new(\"claude-opus-5-5-medium-fast\"))")
	}
	limited, err := modelPlan(h, "/repo", []string{"--available=claude-opus-5-5-low-fast", "--set=bug-fix=auto"})
	if err != nil {
		t.Fatal(err)
	}
	v5, ok5 := limited.Roles.Get("bug_fix")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsString(), new("auto")) {
		t.Fatal("assert failed: !rt.Equal(v5.AsString(), new(\"auto\"))")
	}
	v6, ok6 := limited.Roles.Get("perf_issue")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v6.AsString(), new("claude-opus-5-5-low-fast")) {
		t.Fatal("assert failed: !rt.Equal(v6.AsString(), new(\"claude-opus-5-5-low-fast\"))")
	}
	if !slices.Contains(limited.NeedsChoice, "arena_runners[0]=claude-fable-5-2-high") {
		t.Fatal("assert failed: !slices.Contains(limited.NeedsChoice, \"arena_runners[0]=claude-fable-5-2-high\")")
	}
	if limited.OK {
		t.Fatal("assert failed: limited.OK")
	}
	if modelShift("gemini-4-neon-xhigh", "medium", new([]string{modelNeon})) != "gemini-4-neon-high" {
		t.Fatal("assert failed: modelShift(\"gemini-4-neon-xhigh\", \"medium\", new([]string{modelNeon})) != \"gemini-4-neon-high\"")
	}
}

func Test_ModelSetup_ModelSetupMigratesObsoletePanelsAndRolesWhilePreservingAliases(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.agents/skills/verify-demo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.agents/skills/verify-demo/SKILL.md", "demo"); err != nil {
		t.Fatal(err)
	}
	old := `{"defaults_version":1,"budget":"unlimited","roles":{"hardest tasks":"old","bug-fix":"grok-4-high","judgment and prose":"inherit-parent","arena runners":["claude-opus-5-5-high-fast","grok-4-high"],"arena cross-judge pool":["claude-fable-5-2-high","claude-opus-5-5-high-fast","gemini-4-pro-high"]}}`
	if err := h.Fs.WriteText("/repo/.deepmodebot/models.json", old); err != nil {
		t.Fatal(err)
	}
	plan, err := modelPlan(h, "/repo", []string{})
	if err != nil {
		t.Fatal(err)
	}
	if !(plan.Budget == "large" && plan.HasVerifySkill && plan.OK) {
		t.Fatal("assert failed: !(plan.Budget == \"large\" && plan.HasVerifySkill && plan.OK)")
	}
	if !slices.Contains(plan.DroppedRoles, "hardest tasks") {
		t.Fatal("assert failed: !slices.Contains(plan.DroppedRoles, \"hardest tasks\")")
	}
	v, ok := plan.Roles.Get("bug_fix")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new("claude-opus-5-5-xhigh-fast")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"claude-opus-5-5-xhigh-fast\"))")
	}
	v2, ok2 := plan.Roles.Get("judgment_and_prose")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsString(), new("inherit-parent")) {
		t.Fatal("assert failed: !rt.Equal(v2.AsString(), new(\"inherit-parent\"))")
	}
	v3, ok3 := plan.Roles.Get("arena_cross_judge_pool")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if v3.Encode() != `["claude-opus-5-5-high-fast","gemini-4-neon-xhigh"]` {
		t.Fatal("assert failed: v3.Encode() != `[\"claude-opus-5-5-high-fast\",\"gemini-4-neon-xhigh\"]`")
	}
	if len(plan.ReplacedDefaults) != 5 {
		t.Fatal("assert failed: len(plan.ReplacedDefaults) != 5")
	}
	v4, err := h.Fs.ReadText(plan.Path)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != old {
		t.Fatal("assert failed: v4 != old")
	}
}

func Test_ModelSetup_ModelSetupRejectsInvalidOverridesAliasesInJudgePoolsAndExcessiveEffort(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	for _, bad := range []string{"--set=missing", "--set=other=model", "--budget=unlimited"} {
		if rt.Try(modelPlan(h, "/repo", []string{bad})).Err == nil {
			t.Fatal("assert failed: rt.Try(modelPlan(h, \"/repo\", []string{bad})).Err == nil")
		}
	}
	plan, err := modelPlan(h, "/repo", []string{"--set", "arena cross-judge pool=inherit-parent,gemini-4-neon-xhigh", "--set=bug_fix=claude-opus-5-5-max-fast"})
	if err != nil {
		t.Fatal(err)
	}
	if !(!plan.OK && len(plan.Errors) == 3) {
		t.Fatal("assert failed: !(!plan.OK && len(plan.Errors) == 3)")
	}
	if !(strings.Contains(plan.Errors[0], "inherit-parent") && strings.Contains(plan.Errors[1], "two model vendors")) {
		t.Fatal("assert failed: !(strings.Contains(plan.Errors[0], \"inherit-parent\") && strings.Contains(plan.Errors[1], \"two model vendors\"))")
	}
	if !strings.Contains(plan.Errors[2], "exceeds xhigh") {
		t.Fatal("assert failed: !strings.Contains(plan.Errors[2], \"exceeds xhigh\")")
	}
	if rt.TryUnit(modelWrite(h, plan)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(modelWrite(h, plan)).Err == nil")
	}
	if fileExists(h, plan.Path) {
		t.Fatal("assert failed: fileExists(h, plan.Path)")
	}
}

func Test_ModelSetup_ModelConfigWritesOnlyPersistentFieldsAndRefusesSymlinkTargets(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	plan, err := modelPlan(h, "/repo", []string{"--budget=medium"})
	if err != nil {
		t.Fatal(err)
	}
	if err := modelWrite(h, plan); err != nil {
		t.Fatal(err)
	}
	first, err := h.Fs.ReadText(plan.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := modelWrite(h, plan); err != nil {
		t.Fatal(err)
	}
	v, err := h.Fs.ReadText(plan.Path)
	if err != nil {
		t.Fatal(err)
	}
	if first != v {
		t.Fatal("assert failed: first != v")
	}
	value, err := jsonx.Parse(first)
	if err != nil {
		t.Fatal(err)
	}
	if !(value.Lookup("clis") == nil && boardDisplay(value, "budget", "") == "medium") {
		t.Fatal("assert failed: !(value.Lookup(\"clis\") == nil && boardDisplay(value, \"budget\", \"\") == \"medium\")")
	}
	v2, _ := value.Get("roles")
	if boardDisplay(v2, "bug_fix", "") != modelOpus {
		t.Fatal("assert failed: boardDisplay(v2, \"bug_fix\", \"\") != modelOpus")
	}
	if err := h.Fs.MakeDirAll("/other/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	linked, err := modelPlan(h, "/other", []string{})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink(plan.Path, linked.Path); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(modelWrite(h, linked)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(modelWrite(h, linked)).Err == nil")
	}
	if err := h.Fs.MakeDirAll("/third"); err != nil {
		t.Fatal(err)
	}
	parentLink, err := modelPlan(h, "/third", []string{})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/.deepmodebot", "/third/.deepmodebot"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(modelWrite(h, parentLink)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(modelWrite(h, parentLink)).Err == nil")
	}
	v3, err := h.Fs.ReadText(plan.Path)
	if err != nil {
		t.Fatal(err)
	}
	if first != v3 {
		t.Fatal("assert failed: first != v3")
	}
}
