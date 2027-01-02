package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GithubBot_BotRejectsMalformedArgumentsBeforePolling(t *testing.T) {
	for _, args := range [][]string{[]string{"--interval", "NaN"}, []string{"--interval", "4"}, []string{"--repo", "--dry-run"}} {
		if rt.TryUnit(ghbValidateBotOptions("once", []string{args[0], args[1]})).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(ghbValidateBotOptions(\"once\", []string{args[0], args[1]})).Err == nil")
		}
	}
	if rt.TryUnit(ghbValidateBotOptions("once", []string{"--repo"})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghbValidateBotOptions(\"once\", []string{\"--repo\"})).Err == nil")
	}
	if rt.TryUnit(ghbValidateBotOptions("watch", []string{"--unknown"})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghbValidateBotOptions(\"watch\", []string{\"--unknown\"})).Err == nil")
	}
	if rt.TryUnit(ghbValidateBotOptions("status", []string{"--json", "--json"})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghbValidateBotOptions(\"status\", []string{\"--json\", \"--json\"})).Err == nil")
	}
	if rt.TryUnit(ghbValidateBotOptions("preflight", []string{"--model", "p/m"})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ghbValidateBotOptions(\"preflight\", []string{\"--model\", \"p/m\"})).Err == nil")
	}
	if err := ghbValidateBotOptions("watch", []string{"--interval", "5", "--dry-run", "--repo", "example/test", "--item", "pr:7"}); err != nil {
		t.Fatal(err)
	}
	if err := ghbValidateBotOptions("cleanup", []string{"--apply", "--json"}); err != nil {
		t.Fatal(err)
	}
}

func Test_GithubBot_BotStateFallsBackToEmptyForInvalidOrIncompleteFiles(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	v, _ := ghbBotState(h, "/missing")
	if v != 0 {
		t.Fatal("assert failed: v != 0")
	}
	if err := h.Fs.WriteText("/state", `{"since":"yesterday","items":{"a":{},"b":{}}}`); err != nil {
		t.Fatal(err)
	}
	count, since := ghbBotState(h, "/state")
	if !(count == 2 && rt.Or(since.AsString(), "") == "yesterday") {
		t.Fatal("assert failed: !(count == 2 && rt.Or(since.AsString(), \"\") == \"yesterday\")")
	}
	if err := h.Fs.WriteText("/state", `{"since":1,"items":{"a":{}}}`); err != nil {
		t.Fatal(err)
	}
	v2, _ := ghbBotState(h, "/state")
	if v2 != 0 {
		t.Fatal("assert failed: v2 != 0")
	}
}

func Test_GithubBot_BotStatusReportsLocalAppIdentityWithoutStartingAPoll(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	brand := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr("Demo")}, rt.Tuple2[string, jsonx.Value]{A: "configDirName", B: cockpitStr("demo")}})
	dir := "/fixture"
	h.Env.Set("DEEPMODEBOT_CONFIG_DIR", dir)
	h.Env.Set("HOME", dir)
	h.Env.Set("USERPROFILE", dir)
	if err := h.Fs.MakeDirAll(dir); err != nil {
		t.Fatal(err)
	}
	if ghbBotStatus(h, brand, dir, false) != "Demo status: app=not configured, tracked_items=0, config_dir=/fixture" {
		t.Fatal("assert failed: ghbBotStatus(h, brand, dir, false) != \"Demo status: app=not configured, tracked_items=0, config_dir=/fixture\"")
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "github-app.json"), `{"app_id":12,"client_id":"example","slug":"demo","html_url":"","owner":"team","app_owner":"team","private_key_path":"unused"}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(dir, "bot-state.json"), `{"items":{"team/demo#pr:7":{}}}`); err != nil {
		t.Fatal(err)
	}
	status, err := jsonx.Parse(ghbBotStatus(h, brand, dir, true))
	if err != nil {
		t.Fatal(err)
	}
	if !(mcpBool(status, "app_configured") && boardDisplay(status, "bot_login", "") == "demo[bot]") {
		t.Fatal("assert failed: !(mcpBool(status, \"app_configured\") && boardDisplay(status, \"bot_login\", \"\") == \"demo[bot]\")")
	}
	if !(visualCount(status, "tracked_items") == 1 && !mcpBool(status, "bot_config_exists")) {
		t.Fatal("assert failed: !(visualCount(status, \"tracked_items\") == 1 && !mcpBool(status, \"bot_config_exists\"))")
	}
}
