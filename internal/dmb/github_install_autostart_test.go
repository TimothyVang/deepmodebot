package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubInstallAutostart_GitHubWatchLaunchersRenderPlatformSyntaxAndPreservePercentCharacters(t *testing.T) {
	brand := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "autostartId", B: cockpitStr("sample-bot")}, rt.Tuple2[string, jsonx.Value]{A: "description", B: cockpitStr("Sample")}})
	launcher := GhbLauncher{Brand: brand, Exe: "/path with spaces/100%/dmb", Log: "/logs/watch.log"}
	script := ghbWindowsScript(launcher)
	if !strings.HasPrefix(script, "@echo off\r\nchcp 65001 >nul\r\nsetlocal DisableDelayedExpansion\r\n") {
		t.Fatal("assert failed: !strings.HasPrefix(script, \"@echo off\\r\\nchcp 65001 >nul\\r\\nsetlocal DisableDelayedExpansion\\r\\n\")")
	}
	if !strings.Contains(script, "set \"BOT_LAUNCH_0=/path with spaces/100%%/dmb\"") {
		t.Fatalf("%s", "assert failed: !strings.Contains(script, \"set \\\"BOT_LAUNCH_0=/path with spaces/100%%/dmb\\\"\")")
	}
	if !strings.Contains(script, "set \"BOT_LAUNCH_3=/logs/watch.log\"") {
		t.Fatal("assert failed: !strings.Contains(script, \"set \\\"BOT_LAUNCH_3=/logs/watch.log\\\"\")")
	}
	if !strings.HasSuffix(script, "2^>^&1^\"\r\n") {
		t.Fatal("assert failed: !strings.HasSuffix(script, \"2^>^&1^\\\"\\r\\n\")")
	}
	unit := ghbSystemdUnit(launcher, "/bin:%h/bin")
	if !(strings.Contains(unit, "Environment=\"PATH=/bin:%%h/bin\"") && strings.Contains(unit, "RestartSec=60\n")) {
		t.Fatalf("%s", "assert failed: !(strings.Contains(unit, \"Environment=\\\"PATH=/bin:%%h/bin\\\"\") && strings.Contains(unit, \"RestartSec=60\\n\"))")
	}
	if !strings.Contains(unit, "StandardOutput=append:/logs/watch.log\n") {
		t.Fatal("assert failed: !strings.Contains(unit, \"StandardOutput=append:/logs/watch.log\\n\")")
	}
}
