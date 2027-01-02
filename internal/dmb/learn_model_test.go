package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func TestLearnerScrubsCredentialsDespiteRuntimeOptOut(t *testing.T) {
	h := &Host{Host: sys.Host{Env: sys.NewEnv(), Fs: sys.NewMemFs()}}
	h.Env.Set("DEEPMODEBOT_HOME", "/learner")
	h.Env.Set("OpEnAi_ApI_KeY", "synthetic-key")
	h.Env.Set("GH_TOKEN", "synthetic-token")
	h.Env.Set(learnChildEnvValue, "0")
	h.Env.Set("DMB_TEST_SENTINEL", "preserved")
	if err := h.Fs.MakeDirAll("/learner"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/learner/runtime.json", `{"use_subscription":false,"extra_env":{"gemini_api_key":"synthetic-extra"}}`); err != nil {
		t.Fatal(err)
	}
	before := strings.ToLower(strings.Join(childEnv(h), "\n"))
	if !strings.Contains(before, "openai_api_key=synthetic-key") || !strings.Contains(before, "gemini_api_key=synthetic-extra") {
		t.Fatal("fixture did not exercise a configured opt-out and inherited credentials")
	}
	env := learnChildEnv(h)
	for _, pair := range env {
		key, _, _ := strings.Cut(pair, "=")
		if childScrub(key, true) {
			t.Fatalf("credential key %s reached the learner", key)
		}
	}
	if !slices.Contains(env, learnChildEnvValue+"=1") || slices.Contains(env, learnChildEnvValue+"=0") || !slices.Contains(env, "DMB_TEST_SENTINEL=preserved") {
		t.Fatal("learner marker or ordinary environment was not preserved")
	}
}

func Test_LearnModel_TwoFailedCallsInARowPauseTheModelCalls(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	ask := LearnAsk{Kind: "find", Model: "m", Effort: "low", System: "", Prompt: "", Schema: ""}
	if err := learnLogRun(db, ask, learnNow(h), 0, 0, "limit reached"); err != nil {
		t.Fatal(err)
	}
	v, err := learnCallsLeft(h, db, LearnConfig{}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	if err := learnLogRun(db, ask, learnNow(h), 0, 0, "limit reached"); err != nil {
		t.Fatal(err)
	}
	v2, err := learnCallsLeft(h, db, LearnConfig{}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if v2 {
		t.Fatal("assert failed: v2")
	}
	if err := learnLogRun(db, ask, learnNow(h), 1, 1, ""); err != nil {
		t.Fatal(err)
	}
	v3, err := learnCallsLeft(h, db, LearnConfig{}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if !v3 {
		t.Fatal("assert failed: !v3")
	}
	v4, err := learnCallsLeft(h, db, LearnConfig{DailyCalls: new(uint64(5))}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
}

func Test_LearnModel_ArgumentsHoldNoLineBreaksWhichOmpRefuses(t *testing.T) {
	ask := LearnAsk{Kind: "find", Model: "anthropic/claude-opus-5-6", Effort: "medium", System: "One.\nTwo.", Prompt: "", Schema: "{}"}
	for _, harness := range []string{"omp", "claude", "codex"} {
		for _, arg := range learnArgs(harness, ask, "schema.json", "answer.json") {
			if strings.Contains(arg, "\n") {
				t.Fatal("assert failed: strings.Contains(arg, \"\\n\")")
			}
		}
	}
	if !slices.Contains(learnArgs("omp", ask, "s", "a"), "--system-prompt=One. Two.") {
		t.Fatal("assert failed: !slices.Contains(learnArgs(\"omp\", ask, \"s\", \"a\"), \"--system-prompt=One. Two.\")")
	}
}

func Test_LearnModel_AnswersAreFoundInTheOutputOfEachCommandLineTool(t *testing.T) {
	omp := `{"type":"message_end","message":{"role":"assistant","usage":{"input":4,"cacheWrite":10,"output":6}}}`
	done := `{"type":"message_end","message":{"role":"toolResult","toolName":"yield","details":{"data":{"ok":true}}}}`
	reply, err := learnAnswerOf("omp", omp+"\n"+done+"\n", "")
	if err != nil {
		t.Fatal(err)
	}
	if !(reply.Input == 14 && reply.Output == 6 && reply.Value.Encode() == "{\"ok\":true}") {
		t.Fatal("assert failed: !(reply.Input == 14 && reply.Output == 6 && reply.Value.Encode() == \"{\\\"ok\\\":true}\")")
	}
	v, err := learnAnswerOf("claude", `{"structured_output":{"ok":1},"usage":{"input_tokens":3}}`, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Input != 3 {
		t.Fatal("assert failed: v.Input != 3")
	}
	v2, err := learnAnswerOf("codex", "", "{\"ok\":1}")
	if err != nil {
		t.Fatal(err)
	}
	if !v2.Value.IsObject() {
		t.Fatal("assert failed: !v2.Value.IsObject()")
	}
	if rt.Try(learnAnswerOf("omp", omp, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(learnAnswerOf(\"omp\", omp, \"\")).Err == nil")
	}
}
