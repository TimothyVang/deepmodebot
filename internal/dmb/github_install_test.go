package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_GithubInstall_GitHubInstallationKeepsExistingBotSettingsAndSelectsModelsIndependently(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	flags, err := ghbInstallArgs([]string{"--author", "omp", "--reviewer", "claude", "--author-model", "m1", "--yes", "--no-autostart"})
	if err != nil {
		t.Fatal(err)
	}
	brand := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mention", B: cockpitStr("@acme-review")}})
	config := ghbBotConfig(brand, flags, []string{})
	if boardDisplay(config, "mention", "") != "@acme-review" {
		t.Fatal("assert failed: boardDisplay(config, \"mention\", \"\") != \"@acme-review\"")
	}
	roles := rulesRows(config, "verifiers")
	if !(len(roles) == 3 && rt.Equal(roles[0], roles[2])) {
		t.Fatal("assert failed: !(len(roles) == 3 && rt.Equal(roles[0], roles[2]))")
	}
	if !(boardDisplay(roles[0], "model", "") == "m1" && boardDisplay(roles[1], "agent", "") == "claude") {
		t.Fatal("assert failed: !(boardDisplay(roles[0], \"model\", \"\") == \"m1\" && boardDisplay(roles[1], \"agent\", \"\") == \"claude\")")
	}
	v, v2 := roles[1].Get("model")
	if (rt.TryOK(v, v2, rt.NotFound{}).Err == nil) {
		t.Fatal("assert failed: (rt.TryOK(v, v2, rt.NotFound{}).Err == nil)")
	}
	path := "/config/bot.json"
	v3, err := ghbSaveBot(h, path, config)
	if err != nil {
		t.Fatal(err)
	}
	if !v3 {
		t.Fatal("assert failed: !v3")
	}
	v4, err := ghbSaveBot(h, path, jsonx.Value{})
	if err != nil {
		t.Fatal(err)
	}
	if v4 {
		t.Fatal("assert failed: v4")
	}
	v5, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	v6, err := jsonx.Parse(v5)
	if err != nil {
		t.Fatal(err)
	}
	if !evalJSONEqual(v6, config) {
		t.Fatal("assert failed: !evalJSONEqual(v6, config)")
	}
	if rt.Try(ghbInstallArgs([]string{"--brand"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ghbInstallArgs([]string{\"--brand\"})).Err == nil")
	}
}

func Test_GithubInstall_GitHubInstallationSubscriptionEnvironmentOmitsConfiguredModelAPIKeys(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	for _, key := range ghbKeyVars {
		h.Env.Set(key, "synthetic")
	}
	h.Env.Set("PATH", "sample")
	env := ghbSubscriptionEnv(h)
	v, _ := env.Get("PATH")
	if v != "sample" {
		t.Fatal("assert failed: v != \"sample\"")
	}
	for _, key2 := range ghbKeyVars {
		if env.Has(key2) {
			t.Fatal("assert failed: env.Has(key2)")
		}
	}
}
