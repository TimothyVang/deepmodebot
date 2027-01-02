package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookAgy_AGYSpawnHonorsExplicitModelsAndPreservesNativePromptSpelling(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("DEEPMODEBOT_WORKER_BRIEF", "docs/worker.md")
	args, err := jsonx.Parse(`{"TypeName":"scout","prompt":"Inspect"}`)
	if err != nil {
		t.Fatal(err)
	}
	overwrite, ok := agySpawn(h, args, false).Get("overwrite")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardDisplay(overwrite, "Model", "") != "flash_lite" {
		t.Fatal("assert failed: boardDisplay(overwrite, \"Model\", \"\") != \"flash_lite\"")
	}
	if boardDisplay(overwrite, "prompt", "") != "Read docs/worker.md before anything else.\nInspect" {
		t.Fatal("assert failed: boardDisplay(overwrite, \"prompt\", \"\") != \"Read docs/worker.md before anything else.\\nInspect\"")
	}
	explicit, err := jsonx.Parse(`{"TypeName":"reviewer","Model":"custom","Prompt":"Read worker.md"}`)
	if err != nil {
		t.Fatal(err)
	}
	if agySpawn(h, explicit, false).Encode() != agyAllow().Encode() {
		t.Fatal("assert failed: agySpawn(h, explicit, false).Encode() != agyAllow().Encode()")
	}
	h.Env.Set("AGY_PARENT_CONVERSATION_ID", "parent")
	if boardDisplay(agySpawn(h, args, false), "reason", "") != hookAgyNestedReason {
		t.Fatal("assert failed: boardDisplay(agySpawn(h, args, false), \"reason\", \"\") != hookAgyNestedReason")
	}
	if boardDisplay(agySpawn(h, args, true), "decision", "") != "deny" {
		t.Fatal("assert failed: boardDisplay(agySpawn(h, args, true), \"decision\", \"\") != \"deny\"")
	}
}

func Test_HookAgy_AGYRoutesWrappedEditsWithoutAHookNameAndPreservesZeroExits(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Random = sys.FixedRandom()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Stdio = sys.CaptureStdio()
	h.Tasks = rt.Tasks(1)
	h.Env.Set("PLUGIN_DATA", "/fixture")
	if err := h.Fs.MakeDirAll("/repo/.git"); err != nil {
		t.Fatal(err)
	}
	edit, err := jsonx.Parse(`{"cwd":"/repo","toolCall":{"name":"call_mcp_tool","args":{"ToolName":"edit","Arguments":{"input":"+line"}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	denied := agyEvent(h, edit, false)
	if boardDisplay(denied, "decision", "") != "deny" {
		t.Fatal("assert failed: boardDisplay(denied, \"decision\", \"\") != \"deny\"")
	}
	if !strings.Contains(boardDisplay(denied, "reason", ""), "no parseable") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(denied, \"reason\", \"\"), \"no parseable\")")
	}
	stop, err := jsonx.Parse(`{"hookEventName":"Stop","terminationReason":"CANCELLED"}`)
	if err != nil {
		t.Fatal(err)
	}
	if agyEvent(h, stop, true).Encode() != "{}" {
		t.Fatal("assert failed: agyEvent(h, stop, true).Encode() != \"{}\"")
	}
	v, err := hookAgyCLI(h, []string{}, "{")
	if err != nil {
		t.Fatal(err)
	}
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	v2, err := hookAgyCLI(h, []string{"enforce"}, "\ufeff"+edit.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}
