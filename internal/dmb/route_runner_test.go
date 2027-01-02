package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_RouteRunner_AutorouteSubscriptionArgumentsAndEnvironmentExcludeAPIKeys(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("PATH", "original")
	h.Env.Set("OpenAI_Api_Key", "placeholder")
	h.Env.Set("ANTHROPIC_AUTH_TOKEN", "placeholder")
	h.Env.Set("OTHER_API_KEY", "placeholder")
	env := routeEnvironment(h)
	if !slices.Contains(env, "PATH=original") {
		t.Fatal("assert failed: !slices.Contains(env, \"PATH=original\")")
	}
	for _, item := range env {
		if strings.Contains(item, "placeholder") {
			t.Fatal("assert failed: strings.Contains(item, \"placeholder\")")
		}
	}
	if rt.Try2(routeHarness(h, " OMP ")).Err == nil {
		t.Fatal("assert failed: rt.Try2(routeHarness(h, \" OMP \")).Err == nil")
	}
	if rt.Try(routeArgv("other", "other")).Err == nil {
		t.Fatal("assert failed: rt.Try(routeArgv(\"other\", \"other\")).Err == nil")
	}
	v, err := routeArgv("codex", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v, "read-only") {
		t.Fatal("assert failed: !slices.Contains(v, \"read-only\")")
	}
	v2, err := routeArgv("agy", "agy")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(v2, "--sandbox") {
		t.Fatal("assert failed: !slices.Contains(v2, \"--sandbox\")")
	}
	v3, err := routeArgv("claude", "claude")
	if err != nil {
		t.Fatal(err)
	}
	if v3[3] != "" {
		t.Fatal("assert failed: v3[3] != \"\"")
	}
}

func Test_RouteRunner_AutorouteAgyRejectsPartialEventsAndHonorsFinalStatus(t *testing.T) {
	input, err := jsonx.Parse(routeAgyInput("a\nb"))
	if err != nil {
		t.Fatal(err)
	}
	v, _ := input.Get("message")
	if boardDisplay(v, "content", "") != "a\nb" {
		t.Fatal("assert failed: boardDisplay(v, \"content\", \"\") != \"a\\nb\"")
	}
	good := `{"event":"result","result":{"status":"SUCCESS","response":"final"}}`
	bad := rt.Replace(good, "SUCCESS", "ERROR")
	v2, err := routeAgyReply("notice\n" + bad + "\n" + good + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "final" {
		t.Fatal("assert failed: v2 != \"final\"")
	}
	if rt.Try(routeAgyReply(good+"\n"+bad)).Err == nil {
		t.Fatal("assert failed: rt.Try(routeAgyReply(good + \"\\n\" + bad)).Err == nil")
	}
	if rt.Try(routeAgyReply("notice")).Err == nil {
		t.Fatal("assert failed: rt.Try(routeAgyReply(\"notice\")).Err == nil")
	}
}

func Test_RouteRunner_AutorouteFailedHarnessFavorsStderrFallsBackToStdout(t *testing.T) {
	v, err := routeCommandOutput("codex", new(int32(0)), "plan", "notice")
	if err != nil {
		t.Fatal(err)
	}
	if v != "plan" {
		t.Fatal("assert failed: v != \"plan\"")
	}
	result := rt.Try(routeCommandOutput("codex", new(int32(1)), "log", "usage limit\n"))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(DbError)
	if errValue.Message != "codex exited Some(1): usage limit" {
		t.Fatal("assert failed: errValue.Message != \"codex exited Some(1): usage limit\"")
	}
	result2 := rt.Try(routeCommandOutput("codex", nil, "log\n", " "))
	if result2.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	timeout := result2.Err.(DbError)
	if timeout.Message != "codex exited None: log" {
		t.Fatal("assert failed: timeout.Message != \"codex exited None: log\"")
	}
}

func Test_RouteRunner_AutorouteRouteCLIParsesFlagsAndReturnsViolationsOnlyAfterCritic(t *testing.T) {
	opts, err := routeRunnerParse([]string{"--json", "--prompt", "text", "--stdin", "--root", "repo", "--harness", "agy"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.AsJSON && opts.UseStdin && opts.Harness == "agy") {
		t.Fatal("assert failed: !(opts.AsJSON && opts.UseStdin && opts.Harness == \"agy\")")
	}
	if rt.Try(routeRunnerParse([]string{"--root"})).Err == nil {
		t.Fatal("assert failed: rt.Try(routeRunnerParse([]string{\"--root\"})).Err == nil")
	}
	if rt.Try(routeRunnerParse([]string{"--unknown"})).Err == nil {
		t.Fatal("assert failed: rt.Try(routeRunnerParse([]string{\"--unknown\"})).Err == nil")
	}
	check, err := jsonx.Parse(`{"status":"APPROVED","violations":[],"locked_plan":{"primary_mode":"plan"}}`)
	if err != nil {
		t.Fatal(err)
	}
	rounds := []RunnerRound{RunnerRound{Round: 1, Decision: jsonx.Value{}, Verification: check}}
	result := routeRunnerResult(rounds)
	if routeRunnerText(result) != "autoroute (llm-semantic, rounds=1): APPROVED mode=\"plan\" file=null size=null" {
		t.Fatal("assert failed: routeRunnerText(result) != \"autoroute (llm-semantic, rounds=1): APPROVED mode=\\\"plan\\\" file=null size=null\"")
	}
	v, v2 := result.Get("violations")
	if rt.TryOK(v, v2, rt.NotFound{}).Err == nil {
		t.Fatal("assert failed: rt.TryOK(v, v2, rt.NotFound{}).Err == nil")
	}
	rounds = append(rounds, RunnerRound{Round: 2, Decision: jsonx.Value{}, Verification: check})
	v3, v4 := routeRunnerResult(rounds).Get("violations")
	if rt.TryOK(v3, v4, rt.NotFound{}).Err != nil {
		t.Fatal("assert failed: rt.TryOK(v3, v4, rt.NotFound{}).Err != nil")
	}
}
