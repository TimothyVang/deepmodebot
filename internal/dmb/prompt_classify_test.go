package dmb

import (
	"testing"
)

func Test_PromptClassify_PromptRoutesPrioritizeExplicitWorkflowsAndHonorRepositoryFactorySignals(t *testing.T) {
	review := classifyPrompt(" Review  PR #42 and check the factory ", true, false)
	if !(review.Mode == "pr-review" && review.Intent == "audit" && review.Size == "none") {
		t.Fatal("assert failed: !(review.Mode == \"pr-review\" && review.Intent == \"audit\" && review.Size == \"none\")")
	}
	if !(review.Reason == "Explicit PR or branch review request." && review.ModelTier == "L" && review.Effort == "high") {
		t.Fatal("assert failed: !(review.Reason == \"Explicit PR or branch review request.\" && review.ModelTier == \"L\" && review.Effort == \"high\")")
	}
	queue := classifyPrompt("check the factory", true, false)
	if !(queue.Mode == "work-a-queue" && queue.Size == "L" && len(queue.PanelSeats) == 3) {
		t.Fatal("assert failed: !(queue.Mode == \"work-a-queue\" && queue.Size == \"L\" && len(queue.PanelSeats) == 3)")
	}
	if !(queue.SelfGrill == "both" && !queue.CheckpointBeforeCode) {
		t.Fatal("assert failed: !(queue.SelfGrill == \"both\" && !queue.CheckpointBeforeCode)")
	}
	if classifyPrompt("check the factory", false, false).Mode == "work-a-queue" {
		t.Fatal("assert failed: classifyPrompt(\"check the factory\", false, false).Mode == \"work-a-queue\"")
	}
	if quotaClassify(quotaRules(), "check the factory").Mode == "work-a-queue" {
		t.Fatal("assert failed: quotaClassify(quotaRules(), \"check the factory\").Mode == \"work-a-queue\"")
	}
}

func Test_PromptClassify_TournamentRoutingDistinguishesDiscoveryFromExecutionWithARequiredCheckpoint(t *testing.T) {
	discovery := classifyPrompt("run a tournament", false, false)
	if !(discovery.Mode == "tournament" && discovery.Intent == "discover" && discovery.CheckpointBeforeCode) {
		t.Fatal("assert failed: !(discovery.Mode == \"tournament\" && discovery.Intent == \"discover\" && discovery.CheckpointBeforeCode)")
	}
	if !(discovery.Vagueness == "high" && discovery.Effort == "xhigh" && len(discovery.PanelSeats) == 3) {
		t.Fatal("assert failed: !(discovery.Vagueness == \"high\" && discovery.Effort == \"xhigh\" && len(discovery.PanelSeats) == 3)")
	}
	build := classifyPrompt("Tournament and build src/tool.rs", false, false)
	if !(build.Mode == "tournament" && build.Intent == "execute" && !build.CheckpointBeforeCode) {
		t.Fatal("assert failed: !(build.Mode == \"tournament\" && build.Intent == \"execute\" && !build.CheckpointBeforeCode)")
	}
	if !(build.Anchors == 1 && build.Vagueness == "medium") {
		t.Fatal("assert failed: !(build.Anchors == 1 && build.Vagueness == \"medium\")")
	}
	held := classifyPrompt("Tournament and build src/tool.rs, but let me choose first", false, false)
	if !(held.Intent == "execute" && held.CheckpointBeforeCode) {
		t.Fatal("assert failed: !(held.Intent == \"execute\" && held.CheckpointBeforeCode)")
	}
}

func Test_PromptClassify_PromptRoutingSeparatesReferenceLinksConcreteDefectsAndGreenfieldBehaviors(t *testing.T) {
	seeded := classifyPrompt("build me a desktop app like https://github.com/acme/os1-her", false, false)
	if !(seeded.Mode == "prior-art" && seeded.DeAnchorRequired && seeded.Anchors == 0) {
		t.Fatal("assert failed: !(seeded.Mode == \"prior-art\" && seeded.DeAnchorRequired && seeded.Anchors == 0)")
	}
	if !(len(seeded.ReferenceSeeds) == 1 && seeded.Intent == "execute") {
		t.Fatal("assert failed: !(len(seeded.ReferenceSeeds) == 1 && seeded.Intent == \"execute\")")
	}
	if classifyPrompt("https://github.com/acme/os1-her", false, false).Mode != "research" {
		t.Fatal("assert failed: classifyPrompt(\"https://github.com/acme/os1-her\", false, false).Mode != \"research\"")
	}
	bug := classifyPrompt("Fix the typo in README.md", false, false)
	if !(bug.Mode == "bug-fix" && bug.Size == "S" && bug.Effort == "low" && bug.ModelTier == "S") {
		t.Fatal("assert failed: !(bug.Mode == \"bug-fix\" && bug.Size == \"S\" && bug.Effort == \"low\" && bug.ModelTier == \"S\")")
	}
	if classifyPrompt("build an app", false, true).Mode != "tournament" {
		t.Fatal("assert failed: classifyPrompt(\"build an app\", false, true).Mode != \"tournament\"")
	}
	concrete := classifyPrompt("build an app that exports reports", false, true)
	if !(concrete.Mode == "prior-art" && concrete.Size == "L" && concrete.Vagueness == "low") {
		t.Fatal("assert failed: !(concrete.Mode == \"prior-art\" && concrete.Size == \"L\" && concrete.Vagueness == \"low\")")
	}
}

func Test_PromptClassify_PromptProfilesAdjustForSensitiveWorkAndPreserveReadOnlyIntent(t *testing.T) {
	sensitive := classifyPrompt("add a token validation field", false, false)
	if !(sensitive.Mode == "feature" && sensitive.Size == "M" && sensitive.SelfGrill == "both") {
		t.Fatal("assert failed: !(sensitive.Mode == \"feature\" && sensitive.Size == \"M\" && sensitive.SelfGrill == \"both\")")
	}
	if !(sensitive.ModelTier == "L" && sensitive.Effort == "high") {
		t.Fatal("assert failed: !(sensitive.ModelTier == \"L\" && sensitive.Effort == \"high\")")
	}
	question := classifyPrompt("where is src/main.rs used?", false, false)
	if !(question.Mode == "investigation" && question.Size == "none") {
		t.Fatal("assert failed: !(question.Mode == \"investigation\" && question.Size == \"none\")")
	}
	if !(question.ModelTier == "S" && question.Effort == "medium" && len(question.PanelSeats) == 0) {
		t.Fatal("assert failed: !(question.ModelTier == \"S\" && question.Effort == \"medium\" && len(question.PanelSeats) == 0)")
	}
}
