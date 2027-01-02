package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func investigationFixture(h *Host) {
	h.Env.Set("OMP_GUARD_DATA_DIR", "/guard")
	h.Env.Set("PLUGIN_DATA", "/guard")
	_ = h.Fs.MakeDirAll("/repo/.git")
}

func investigationOmp(h *Host, kind string, sid, event string) jsonx.Value {
	payload := "{\"event\":" + event + `,"ctx":{"cwd":"/repo","sessionId":"` + sid + "\"}}"
	v, err := jsonx.Parse(payload)
	if err != nil {
		v = jsonx.Value{}
	}
	return ompHook(h, kind, v)
}

func investigationClaude(h *Host, mode string, sid, event string) string {
	value, err := jsonx.Parse(`{"session_id":"` + sid + `","cwd":"/repo",` + event + "}")
	if err != nil {
		value = jsonx.Value{}
	}
	return rt.Or(claudeHook(h, mode, "/guard", value), "")
}

func investigationSaved(h *Host, folder string) []string {
	var out []string
	v, _ := h.Fs.List("/guard/" + folder)
	for _, entry := range v {
		if !strings.HasSuffix(entry.Name, ".lock") {
			v2, _ := h.Fs.ReadText("/guard/" + folder + "/" + entry.Name)
			out = append(out, v2)
		}
	}
	return out
}

func Test_HookInvestigationTests_AnUnverifiedMailboxDraftKeepsWorkingOnceAndNeverRepeatsAQuestion(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	investigationFixture(h)
	begun := investigationOmp(h, "before-agent-start", "mail", `{"prompt":"I see the inbox for office@example.test. Draft a quote from the chart."}`)
	if !mcpBool(begun, "investigation") {
		t.Fatal("assert failed: !mcpBool(begun, \"investigation\")")
	}
	wrong := `{"toolCallId":"1","toolName":"browser_list_tabs","input":{"app":"tern"},"content":[{"type":"text","text":"Signed in as other@example.test"}]}`
	if investigationOmp(h, "tool-result", "mail", wrong).Encode() != "{}" {
		t.Fatal("assert failed: investigationOmp(h, \"tool-result\", \"mail\", wrong).Encode() != \"{}\"")
	}
	if investigationOmp(h, "tool-result", "mail", wrong).Encode() != "{}" {
		t.Fatal("assert failed: investigationOmp(h, \"tool-result\", \"mail\", wrong).Encode() != \"{}\"")
	}
	asked := `{"toolName":"ask","input":{"question":"Are you logged in?"}}`
	if !mcpBool(investigationOmp(h, "tool-call", "mail", asked), "block") {
		t.Fatal("assert failed: !mcpBool(investigationOmp(h, \"tool-call\", \"mail\", asked), \"block\")")
	}
	empty := `{"toolCallId":"2","toolName":"browser_list_tabs","input":{"app":"tern"},"content":[{"type":"text","text":"[]"}]}`
	note := boardDisplay(investigationOmp(h, "tool-result", "mail", empty), "note", "")
	if !(strings.Contains(note, "stalled twice") && strings.Contains(note, "conflicts with the reported view")) {
		t.Fatal("assert failed: !(strings.Contains(note, \"stalled twice\") && strings.Contains(note, \"conflicts with the reported view\"))")
	}
	retry := `{"toolName":"browser_list_tabs","input":{"app":"tern"}}`
	if mcpBool(investigationOmp(h, "tool-call", "mail", retry), "block") {
		t.Fatal("assert failed: mcpBool(investigationOmp(h, \"tool-call\", \"mail\", retry), \"block\")")
	}
	first := investigationOmp(h, "session-stop", "mail", "{}")
	if !(boardDisplay(first, "decision", "") == "block" && strings.Contains(boardDisplay(first, "reason", ""), "not been verified")) {
		t.Fatal("assert failed: !(boardDisplay(first, \"decision\", \"\") == \"block\" && strings.Contains(boardDisplay(first, \"reason\", \"\"), \"not been verified\"))")
	}
	if first.Lookup("pause") != nil {
		t.Fatal("assert failed: first.Lookup(\"pause\") != nil")
	}
	if investigationOmp(h, "session-stop", "mail", "{}").Encode() != "{}" {
		t.Fatal("assert failed: investigationOmp(h, \"session-stop\", \"mail\", \"{}\").Encode() != \"{}\"")
	}
	right := `{"toolCallId":"3","toolName":"browser_list_tabs","input":{"app":"relay"},"content":[{"type":"text","text":"Signed in as office@example.test"}]}`
	if investigationOmp(h, "tool-result", "mail", right).Encode() != "{}" {
		t.Fatal("assert failed: investigationOmp(h, \"tool-result\", \"mail\", right).Encode() != \"{}\"")
	}
	if mcpBool(investigationOmp(h, "tool-call", "mail", `{"toolName":"ask","input":{"question":"Please log in"}}`), "block") {
		t.Fatal("assert failed: mcpBool(investigationOmp(h, \"tool-call\", \"mail\", `{\"toolName\":\"ask\",\"input\":{\"question\":\"Please log in\"}}`), \"block\")")
	}
	again := investigationOmp(h, "tool-call", "mail", `{"toolName":"ask","input":{"question":"Can you sign in?"}}`)
	if !strings.Contains(boardDisplay(again, "reason", ""), "Already asked") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(again, \"reason\", \"\"), \"Already asked\")")
	}
}

func Test_HookInvestigationTests_InvestigationStateHoldsOnlySessionSpecificFingerprints(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.LiveRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	investigationFixture(h)
	prompt := `{"prompt":"I see the inbox for office@example.test. Draft a quote from the chart."}`
	for _, sid := range []string{"one", "two"} {
		investigationOmp(h, "before-agent-start", sid, prompt)
	}
	saved := investigationSaved(h, "sessions/investigations")
	if !(len(saved) == 2 && len(investigationSaved(h, "sessions/investigation-keys")) == 2) {
		t.Fatal("assert failed: !(len(saved) == 2 && len(investigationSaved(h, \"sessions/investigation-keys\")) == 2)")
	}
	var accounts []string
	for _, text := range saved {
		if !(!strings.Contains(text, "example.test") && !strings.Contains(rt.Lower(text), "draft a quote")) {
			t.Fatal("assert failed: !(!strings.Contains(text, \"example.test\") && !strings.Contains(rt.Lower(text), \"draft a quote\"))")
		}
		v, err := jsonx.Decode[Investigation](text)
		if err != nil {
			t.Fatal(err)
		}
		accounts = append(accounts, v.ExpectedAccount)
	}
	if !(!(accounts[0] == "") && accounts[0] != accounts[1]) {
		t.Fatal("assert failed: !(!(accounts[0] == \"\") && accounts[0] != accounts[1])")
	}
	investigationOmp(h, "before-agent-start", "one", `{"prompt":"/deep cancel investigation"}`)
	if !(len(investigationSaved(h, "sessions/investigations")) == 1 && len(investigationSaved(h, "sessions/investigation-keys")) == 1) {
		t.Fatal("assert failed: !(len(investigationSaved(h, \"sessions/investigations\")) == 1 && len(investigationSaved(h, \"sessions/investigation-keys\")) == 1)")
	}
}

func Test_HookInvestigationTests_OrdinaryPromptsAndSubagentsNeverOpenAnInvestigation(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	investigationFixture(h)
	plain := investigationOmp(h, "before-agent-start", "plain", `{"prompt":"Fix the login bug in src/auth.ts"}`)
	if mcpBool(plain, "investigation") {
		t.Fatal("assert failed: mcpBool(plain, \"investigation\")")
	}
	sub, err := jsonx.Parse(`{"event":{"prompt":"Check the inbox"},"ctx":{"cwd":"/repo","sessionId":"sub","agent":{"kind":"sub"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(ompHook(h, "before-agent-start", sub), "investigation") {
		t.Fatal("assert failed: mcpBool(ompHook(h, \"before-agent-start\", sub), \"investigation\")")
	}
	if len(investigationSaved(h, "sessions/investigations")) != 0 {
		t.Fatal("assert failed: len(investigationSaved(h, \"sessions/investigations\")) != 0")
	}
	if !mcpBool(investigationOmp(h, "before-agent-start", "plain", `{"prompt":"Check the inbox"}`), "investigation") {
		t.Fatal("assert failed: !mcpBool(investigationOmp(h, \"before-agent-start\", \"plain\", `{\"prompt\":\"Check the inbox\"}`), \"investigation\")")
	}
	if len(investigationSaved(h, "sessions/investigations")) != 1 {
		t.Fatal("assert failed: len(investigationSaved(h, \"sessions/investigations\")) != 1")
	}
}

func Test_HookInvestigationTests_FailedReadsOfOneFileAreOneStrategyScopedToTheSessionAndASuccessClearsThem(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	investigationFixture(h)
	for _, sid := range []string{"a", "b"} {
		investigationClaude(h, "activate", sid, `"prompt":"Check the inbox export"`)
	}
	read := `"hook_event_name":"PostToolUseFailure","tool_name":"Read","tool_input":{"file_path":"report.csv"},"error":"missing"`
	shell := `"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":"cat ./report.csv"},"tool_response":{"exitCode":1,"error":"missing"}`
	if investigationClaude(h, "post", "a", read) != "" {
		t.Fatal("assert failed: investigationClaude(h, \"post\", \"a\", read) != \"\"")
	}
	if !strings.Contains(investigationClaude(h, "post", "a", shell), "stalled twice") {
		t.Fatal("assert failed: !strings.Contains(investigationClaude(h, \"post\", \"a\", shell), \"stalled twice\")")
	}
	if investigationClaude(h, "post", "b", shell) != "" {
		t.Fatal("assert failed: investigationClaude(h, \"post\", \"b\", shell) != \"\"")
	}
	good := `"hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"report.csv"},"tool_response":"a,b"`
	if investigationClaude(h, "post", "a", good) != "" {
		t.Fatal("assert failed: investigationClaude(h, \"post\", \"a\", good) != \"\"")
	}
	if investigationClaude(h, "post", "a", read) != "" {
		t.Fatal("assert failed: investigationClaude(h, \"post\", \"a\", read) != \"\"")
	}
	if !strings.Contains(investigationClaude(h, "post", "a", shell), "stalled twice") {
		t.Fatal("assert failed: !strings.Contains(investigationClaude(h, \"post\", \"a\", shell), \"stalled twice\")")
	}
}

func Test_HookInvestigationTests_ASecondReportedMailboxStaysAmbiguousUntilTheUserNamesTheAccount(t *testing.T) {
	state := Investigation{Revision: 1}
	key := "fixture"
	investigationPrompt(&state, key, "retrieve the quote from the inbox for office@example.test")
	v, err := jsonx.Parse(`{"url":"https://mail.example.test"}`)
	if err != nil {
		t.Fatal(err)
	}
	plan := investigationStrategy(key, "browser_read", v)
	seen, err := jsonx.Parse(`{"output":"Signed in as office@example.test"}`)
	if err != nil {
		t.Fatal(err)
	}
	if investigationResult(&state, key, plan, seen) != "" {
		t.Fatal("assert failed: investigationResult(&state, key, plan, seen) != \"\"")
	}
	if !(state.ConfirmedAccount && !state.AmbiguousAccount) {
		t.Fatal("assert failed: !(state.ConfirmedAccount && !state.AmbiguousAccount)")
	}
	investigationPrompt(&state, key, "the mailbox sales@example.test has it")
	if !(state.AmbiguousAccount && !state.ConfirmedAccount) {
		t.Fatal("assert failed: !(state.AmbiguousAccount && !state.ConfirmedAccount)")
	}
	investigationPrompt(&state, key, "use account office@example.test")
	if !(!state.AmbiguousAccount && !state.ConfirmedAccount) {
		t.Fatal("assert failed: !(!state.AmbiguousAccount && !state.ConfirmedAccount)")
	}
	fresh, err := jsonx.Parse(`{"toolCallId":"later","output":"Signed in as office@example.test"}`)
	if err != nil {
		t.Fatal(err)
	}
	if investigationResult(&state, key, plan, fresh) != "" {
		t.Fatal("assert failed: investigationResult(&state, key, plan, fresh) != \"\"")
	}
	if !state.ConfirmedAccount {
		t.Fatal("assert failed: !state.ConfirmedAccount")
	}
}

func Test_HookInvestigationTests_AntigravityErrorsCannotEstablishSuccessAndAStopContinuesOnce(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	investigationFixture(h)
	base := `"conversationId":"agy","cwd":"/repo"`
	v, err := jsonx.Parse("{" + base + `,"lastUserInput":"Forward the quote from the inbox"}`)
	if err != nil {
		t.Fatal(err)
	}
	agyHook(h, v, false)
	call := `"toolCall":{"name":"call_mcp_tool","args":{"ToolName":"browser_list_tabs","Arguments":{"app":"relay"}}}`
	for _, id := range []string{"1", "2"} {
		after, err := jsonx.Parse("{" + base + `,"hookEventName":"PostToolUse","toolCallId":"` + id + "\"," + call + `,"error":"timeout"}`)
		if err != nil {
			t.Fatal(err)
		}
		if agyHook(h, after, false).Encode() != "{}" {
			t.Fatal("assert failed: agyHook(h, after, false).Encode() != \"{}\"")
		}
	}
	quiet, err := jsonx.Parse("{" + base + `,"hookEventName":"PostToolUse","toolCallId":"3",` + call + "}")
	if err != nil {
		t.Fatal(err)
	}
	if agyHook(h, quiet, false).Encode() != "{}" {
		t.Fatal("assert failed: agyHook(h, quiet, false).Encode() != \"{}\"")
	}
	state, err := jsonx.Decode[Investigation](investigationSaved(h, "active-sessions/investigations")[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range rt.Pairs(state.Attempts) {
		if !(item.B.Stalls == 2 && item.B.Hypothesis == "execution_failure") {
			t.Fatal("assert failed: !(item.B.Stalls == 2 && item.B.Hypothesis == \"execution_failure\")")
		}
	}
	stop, err := jsonx.Parse("{" + base + `,"hookEventName":"Stop"}`)
	if err != nil {
		t.Fatal(err)
	}
	first := agyHook(h, stop, false)
	if !(boardDisplay(first, "decision", "") == "continue" && first.Lookup("pause") == nil) {
		t.Fatal("assert failed: !(boardDisplay(first, \"decision\", \"\") == \"continue\" && first.Lookup(\"pause\") == nil)")
	}
	if agyHook(h, stop, false).Encode() != "{}" {
		t.Fatal("assert failed: agyHook(h, stop, false).Encode() != \"{}\"")
	}
}
