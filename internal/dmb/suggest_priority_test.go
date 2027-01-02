package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_SuggestPriority_SuggestPrioritizesFirstPartyOverclaimsAndFallsBackToAuxiliaryEvidence(t *testing.T) {
	example, err := jsonx.Parse(`{"path":"examples/demo.md","line":2,"match":"always"}`)
	if err != nil {
		t.Fatal(err)
	}
	research, err := jsonx.Parse(`{"path":"docs/research/notes.md","line":3,"match":"guaranteed"}`)
	if err != nil {
		t.Fatal(err)
	}
	primary, err := jsonx.Parse(`{"path":"README.md","line":7,"match":"every input"}`)
	if err != nil {
		t.Fatal(err)
	}
	refs := suggestClaimRefs([]jsonx.Value{example, primary, research})
	if !(len(refs) == 1 && refs[0] == "README.md:7 (every input)") {
		t.Fatal("assert failed: !(len(refs) == 1 && refs[0] == \"README.md:7 (every input)\")")
	}
	fallback := suggestClaimRefs([]jsonx.Value{example, research})
	if !(len(fallback) == 2 && fallback[0] == "examples/demo.md:2 (always)") {
		t.Fatal("assert failed: !(len(fallback) == 2 && fallback[0] == \"examples/demo.md:2 (always)\")")
	}
	if fallback[1] != "docs/research/notes.md:3 (guaranteed)" {
		t.Fatal("assert failed: fallback[1] != \"docs/research/notes.md:3 (guaranteed)\"")
	}
}

func Test_SuggestPriority_SuggestCapabilityEvidenceRetainsEightFileReferencesAndPreviewsTheFirstFour(t *testing.T) {
	refs, sub, preview := suggestCapabilityFiles([]string{"src/api/a.ts", "b", "c", "d", "e", "f", "g", "h", "i"})
	if !(len(refs) == 8 && refs[7] == "h") {
		t.Fatal("assert failed: !(len(refs) == 8 && refs[7] == \"h\")")
	}
	if !(sub == "src/api" && preview == "src/api/a.ts, b, c, d") {
		t.Fatal("assert failed: !(sub == \"src/api\" && preview == \"src/api/a.ts, b, c, d\")")
	}
}

func Test_SuggestPriority_SuggestPrioritiesConnectDiffChecksDriftAndMissingCapabilityEvidence(t *testing.T) {
	list := SuggestList{FanIn: rt.Map[string, int]{}, Churn: rt.Map[string, int]{}}
	info := SuggestCode{
		AgentSdkFiles:    []string{"agent.ts"},
		HTTPRouteFiles:   []string{"api.ts"},
		UIComponentFiles: []string{"a.tsx", "b.tsx", "c.tsx"},
	}
	v2 := []jsonx.Value{}
	v3 := []jsonx.Value{}
	v4 := []jsonx.Value{}
	v5 := []string{}
	v, err := jsonx.Parse(`{"sensitive_paths":["src/auth.ts"],"code_paths":["src/auth.ts"],"test_paths":[],"added_comment_count":1,"added_comments":[{"path":"src/auth.ts","line":8}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v6, err := jsonx.Parse(`{"rule":"doc-cli-subcommand-drift","file":"docs/setup.md","line":3}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx := SuggestContext{
		Root:         "/repo",
		Overclaims:   v2,
		BrokenLinks:  v3,
		RoadmapItems: v4,
		VerifySkills: v5,
		Diff:         v,
		GapFindings:  []jsonx.Value{v6},
	}
	suggestPriority(&list, info, ctx)
	if len(list.Items) != 7 {
		t.Fatal("assert failed: len(list.Items) != 7")
	}
	if !(list.Items[0].Wave == 1 && list.Items[0].Evidence[0] == "docs/setup.md:3 (doc-cli-subcommand-drift)") {
		t.Fatal("assert failed: !(list.Items[0].Wave == 1 && list.Items[0].Evidence[0] == \"docs/setup.md:3 (doc-cli-subcommand-drift)\")")
	}
	if !(list.Items[1].Priority == "P0" && list.Items[1].Kind == "checks") {
		t.Fatal("assert failed: !(list.Items[1].Priority == \"P0\" && list.Items[1].Kind == \"checks\")")
	}
	if !(list.Items[2].Kind == "gap" && list.Items[3].Evidence[0] == "src/auth.ts:8") {
		t.Fatal("assert failed: !(list.Items[2].Kind == \"gap\" && list.Items[3].Evidence[0] == \"src/auth.ts:8\")")
	}
	if !(list.Items[4].Kind == "capability" && list.Items[5].Kind == "capability") {
		t.Fatal("assert failed: !(list.Items[4].Kind == \"capability\" && list.Items[5].Kind == \"capability\")")
	}
	if list.Items[6].Kind != "verification" {
		t.Fatal("assert failed: list.Items[6].Kind != \"verification\"")
	}
	info.HasEvalSuite = true
	info.HasResilienceGuard = true
	ctx.VerifySkills = append(ctx.VerifySkills, "verify-local")
	ctx.GapFindings = []jsonx.Value{}
	v7, err := jsonx.Parse(`{"code_paths":["src/auth.ts"],"test_paths":["src/auth.test.ts"]}`)
	if err != nil {
		t.Fatal(err)
	}
	ctx.Diff = v7
	list.Items = []Suggestion{}
	suggestPriority(&list, info, ctx)
	if len(list.Items) != 0 {
		t.Fatal("assert failed: len(list.Items) != 0")
	}
}
