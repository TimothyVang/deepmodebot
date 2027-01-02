package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_InstallClientsTest_ClientSetupSelectsTheFirstOmpGroupWhileDoctorSeesEveryMatchingEntry(t *testing.T) {
	data, err := jsonx.Parse(`{"marketplace":[{"id":"deepmodebot@deepmodebot","entries":[]},{"id":"deepmodebot@deepmodebot","entries":[{"version":"0.11.9"}]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if installFirstPlugin("omp", data) != nil {
		t.Fatal("assert failed: installFirstPlugin(\"omp\", data) != nil")
	}
	found, err := installInstalledPlugins("omp", data)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(found) == 1 && boardDisplay(found[0], "version", "") == "0.11.9") {
		t.Fatal("assert failed: !(len(found) == 1 && boardDisplay(found[0], \"version\", \"\") == \"0.11.9\")")
	}
	malformed, err := jsonx.Parse(`{"marketplace":[{"id":"other"},{"id":"deepmodebot@deepmodebot","entries":false}]}`)
	if err != nil {
		t.Fatal(err)
	}
	result := rt.Try(installInstalledPlugins("omp", malformed))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "unexpected omp plugin entries format") {
		t.Fatal("assert failed: !(ok && failure.Message == \"unexpected omp plugin entries format\")")
	}
	result2 := rt.Try(installInstalledPlugins("codex", data))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "unexpected plugin inventory format") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"unexpected plugin inventory format\")")
	}
}

func Test_InstallClientsTest_ClientInventoryQueriesRequireSuccessfulExitAndParseOnlyStdout(t *testing.T) {
	output := InstallCommand{OK: true, Code: 0, Stdout: `[{"id":"deepmodebot@deepmodebot","version":"1.2.3"}]`, Stderr: "warning"}
	found := installCommandJSON(output)
	if found == nil {
		found = new(jsonx.Value{})
	}
	var inventory jsonx.Value = *found
	found2 := installFirstPlugin("claude", inventory)
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	var plugin jsonx.Value = *found2
	if boardDisplay(plugin, "version", "") != "1.2.3" {
		t.Fatal("assert failed: boardDisplay(plugin, \"version\", \"\") != \"1.2.3\"")
	}
	output.OK = false
	output.Code = 1
	if installCommandJSON(output) != nil {
		t.Fatal("assert failed: installCommandJSON(output) != nil")
	}
	codex, err := jsonx.Parse(`{"installed":[{"pluginId":"deepmodebot@deepmodebot","version":"2"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	found3 := installFirstPlugin("codex", codex)
	if found3 == nil {
		found3 = new(jsonx.Value{})
	}
	if boardDisplay(*found3, "version", "") != "2" {
		t.Fatal("assert failed: boardDisplay(*found3, \"version\", \"\") != \"2\"")
	}
	agy, err := jsonx.Parse(`[{"name":"deepmodebot","path":"plugin"}]`)
	if err != nil {
		t.Fatal(err)
	}
	found4 := installFirstPlugin("agy", agy)
	if found4 == nil {
		found4 = new(jsonx.Value{})
	}
	if boardDisplay(*found4, "path", "") != "plugin" {
		t.Fatal("assert failed: boardDisplay(*found4, \"path\", \"\") != \"plugin\"")
	}
}

func Test_InstallClientsTest_MarketplaceSourceSelectionAndClientSpecificUpgradeCommandsMatchSetup(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/pkg"); err != nil {
		t.Fatal(err)
	}
	local := wsReal(h, "/pkg")
	result := InstallCommand{OK: true, Code: 0, Stdout: "deepmodebot-other  /other\ndeepmodebot  " + local + "\n"}
	found := installSource("omp", result)
	if found == nil {
		found = new(jsonx.Value{})
	}
	var source jsonx.Value = *found
	if !installMentions(h, source, "/pkg") {
		t.Fatal("assert failed: !installMentions(h, source, \"/pkg\")")
	}
	result.Stdout = `[{"name":"deepmodebot","source":"github","repo":"org/repo"}]`
	found2 := installSource("claude", result)
	if found2 == nil {
		found2 = new(jsonx.Value{})
	}
	if installMentions(h, *found2, "/pkg") {
		t.Fatal("assert failed: installMentions(h, *found2, \"/pkg\")")
	}
	if !rt.Equal(installUpdateArgs("claude", false), []string{"plugin", "update", "deepmodebot@deepmodebot"}) {
		t.Fatal("assert failed: !rt.Equal(installUpdateArgs(\"claude\", false), []string{\"plugin\", \"update\", \"deepmodebot@deepmodebot\"})")
	}
	if !rt.Equal(installUpdateArgs("omp", false), []string{"plugin", "upgrade", "deepmodebot"}) {
		t.Fatal("assert failed: !rt.Equal(installUpdateArgs(\"omp\", false), []string{\"plugin\", \"upgrade\", \"deepmodebot\"})")
	}
	if !rt.Equal(installUpdateArgs("omp", true), []string{"plugin", "install", "deepmodebot@deepmodebot"}) {
		t.Fatal("assert failed: !rt.Equal(installUpdateArgs(\"omp\", true), []string{\"plugin\", \"install\", \"deepmodebot@deepmodebot\"})")
	}
	if !rt.Equal(installUpdateArgs("codex", false), []string{"plugin", "add", "deepmodebot@deepmodebot"}) {
		t.Fatal("assert failed: !rt.Equal(installUpdateArgs(\"codex\", false), []string{\"plugin\", \"add\", \"deepmodebot@deepmodebot\"})")
	}
}

func Test_InstallClientsTest_LockedAntigravityFilesUseAVerifiedPluginMirrorOnlyInsideTheSuppliedHome(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	paths := InstallAgyPaths{Src: "/pkg/plugins/deepmodebot", Dst: "/home/installed/deepmodebot", Home: "/home"}
	for _, dir := range []string{paths.Src, paths.Dst, "/other/deepmodebot"} {
		if err := h.Fs.MakeDirAll(dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := h.Fs.WriteText(paths.Src+"/a.md", "new"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(paths.Dst+"/a.md", "old"); err != nil {
		t.Fatal(err)
	}
	locked := InstallCommand{Out: "The process cannot access the file because it is being used by another process.", Code: 1}
	result := installAgyFinish(h, paths, "0.9.0", locked)
	if !(result.OK && strings.Contains(result.Detail, "in-place copy")) {
		t.Fatal("assert failed: !(result.OK && strings.Contains(result.Detail, \"in-place copy\"))")
	}
	v, err := h.Fs.ReadText(paths.Dst + "/a.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != "new" {
		t.Fatal("assert failed: v != \"new\"")
	}
	paths.Dst = "/other/deepmodebot"
	if installAgyFinish(h, paths, "0.9.0", locked).OK {
		t.Fatal("assert failed: installAgyFinish(h, paths, \"0.9.0\", locked).OK")
	}
	if fileExists(h, "/other/deepmodebot/a.md") {
		t.Fatal("assert failed: fileExists(h, \"/other/deepmodebot/a.md\")")
	}
}

func Test_InstallClientsTest_ClientCommandFailuresPreserveBothDiagnosticsAndLimitTheFailureTail(t *testing.T) {
	first := InstallCommand{Code: 2, Out: "plugin busy"}
	second := InstallCommand{Code: 3, Out: "marketplace locked"}
	msg := installUninstallFailure(first, second)
	if !(strings.Contains(msg, "plugin busy") && strings.Contains(msg, "marketplace locked")) {
		t.Fatal("assert failed: !(strings.Contains(msg, \"plugin busy\") && strings.Contains(msg, \"marketplace locked\"))")
	}
	first.Out = ""
	second.Out = ""
	if installUninstallFailure(first, second) != "plugin uninstall exited 2 and marketplace remove exited 3" {
		t.Fatal("assert failed: installUninstallFailure(first, second) != \"plugin uninstall exited 2 and marketplace remove exited 3\"")
	}
	first.Out = "ignored\na\nb\nc"
	if installFailed("codex", "install", first).Detail != "install failed (2): a b c" {
		t.Fatal("assert failed: installFailed(\"codex\", \"install\", first).Detail != \"install failed (2): a b c\"")
	}
}
