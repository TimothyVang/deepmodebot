package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PromptClarify_ClarificationTreatsVagueGoalsAndConcreteAnchorsDifferently(t *testing.T) {
	for _, prompt := range []string{"make it better", " /DEEP  clean   up  the app please!", "/deepmodebot:deep fix", "$deepmodebot:deepmodebot help with this"} {
		result, err := jsonx.Decode[ClarifyReport](analyzeAmbiguity(prompt).Encode())
		if err != nil {
			t.Fatal(err)
		}
		if !(result.NeedsClarification && result.MaxRounds == 1) {
			t.Fatal("assert failed: !(result.NeedsClarification && result.MaxRounds == 1)")
		}
		if !rt.Equal(result.Signals, []string{"underspecified_scope"}) {
			t.Fatal("assert failed: !rt.Equal(result.Signals, []string{\"underspecified_scope\"})")
		}
		if !(len(result.Questions) == 1 && len(result.Questions[0].Options) == 3) {
			t.Fatal("assert failed: !(len(result.Questions) == 1 && len(result.Questions[0].Options) == 3)")
		}
		if !strings.HasPrefix(result.Questions[0].Options[0], "(Recommended)") {
			t.Fatal("assert failed: !strings.HasPrefix(result.Questions[0].Options[0], \"(Recommended)\")")
		}
	}
	for _, prompt2 := range []string{"", "/deep", "fix JWT", "refactor src/main.rs", "check PR #7", "inspect `token`", "fix https://example.org", "Build a parser for log data"} {
		result, err := jsonx.Decode[ClarifyReport](analyzeAmbiguity(prompt2).Encode())
		if err != nil {
			t.Fatal(err)
		}
		if !(!result.NeedsClarification && len(result.Questions) == 0 && result.MaxRounds == 0) {
			t.Fatal("assert failed: !(!result.NeedsClarification && len(result.Questions) == 0 && result.MaxRounds == 0)")
		}
		if !(result.NeverAskRepoOrDocFacts && result.HeadlessFallback == "select_recommended_and_log") {
			t.Fatal("assert failed: !(result.NeverAskRepoOrDocFacts && result.HeadlessFallback == \"select_recommended_and_log\")")
		}
		if result.HarnessQuestionTools.Codex != "request_user_input" {
			t.Fatal("assert failed: result.HarnessQuestionTools.Codex != \"request_user_input\"")
		}
	}
}

func Test_PromptClarify_ClarificationKeepsSignalOrderAndHonorsExplicitAutonomousOverrides(t *testing.T) {
	short, err := jsonx.Decode[ClarifyReport](analyzeAmbiguity("deploy to prod").Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(short.Signals, []string{"underspecified_scope", "irreversible_or_external_action"}) {
		t.Fatal("assert failed: !rt.Equal(short.Signals, []string{\"underspecified_scope\", \"irreversible_or_external_action\"})")
	}
	fork, err := jsonx.Decode[ClarifyReport](analyzeAmbiguity("Should we publish to npm or keep the React build local?").Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(fork.Signals, []string{"explicit_human_choice_fork", "irreversible_or_external_action"}) {
		t.Fatal("assert failed: !rt.Equal(fork.Signals, []string{\"explicit_human_choice_fork\", \"irreversible_or_external_action\"})")
	}
	if !(len(fork.Questions) == 2 && fork.MaxRounds == 1) {
		t.Fatal("assert failed: !(len(fork.Questions) == 2 && fork.MaxRounds == 1)")
	}
	for _, prompt := range []string{"Don't ask, deploy to production", "NO QUESTIONS: force-push", "not sure if we should publish to npm, decide yourself"} {
		result, err := jsonx.Decode[ClarifyReport](analyzeAmbiguity(prompt).Encode())
		if err != nil {
			t.Fatal(err)
		}
		if !(len(result.Signals) == 0 && len(result.Questions) == 0) {
			t.Fatal("assert failed: !(len(result.Signals) == 0 && len(result.Questions) == 0)")
		}
	}
}
