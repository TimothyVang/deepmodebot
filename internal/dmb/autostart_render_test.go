package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_AutostartRender_StudioAutostartValidatesHostAndPortBeforeInstallation(t *testing.T) {
	for _, address := range []string{"127.0.0.1:8765", "[::1]:8765", "localhost:8765", "studio.local:9000"} {
		if err := autostartValidate(address); err != nil {
			t.Fatal(err)
		}
	}
	for _, address2 := range []string{"127.0.0.1:8765\r\nX-Inject: 1", "host<xml>:8765", "127.0.0.1:+8765", "-flag:8765", "a/b:8765", "bad;cmd:8765", "host:65536"} {
		if rt.TryUnit(autostartValidate(address2)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(autostartValidate(address2)).Err == nil")
		}
	}
}

func Test_AutostartRender_StudioAutostartServiceDefinitionsQuotePathsAndKeepDaemonArgumentsSeparate(t *testing.T) {
	addr := "127.0.0.1:8765"
	plist := autostartPlist("/Users/a&b/<dir>/dmb-studio", addr)
	if !strings.Contains(plist, "<string>/Users/a&amp;b/&lt;dir&gt;/dmb-studio</string>") {
		t.Fatal("assert failed: !strings.Contains(plist, \"<string>/Users/a&amp;b/&lt;dir&gt;/dmb-studio</string>\")")
	}
	if strings.Contains(plist, "<dir>") {
		t.Fatal("assert failed: strings.Contains(plist, \"<dir>\")")
	}
	if !strings.Contains(plist, "<string>serve</string><string>--addr</string><string>127.0.0.1:8765</string>") {
		t.Fatal("assert failed: !strings.Contains(plist, \"<string>serve</string><string>--addr</string><string>127.0.0.1:8765</string>\")")
	}
	unit := autostartUnit("/home/my user/100%/dmb-studio", addr)
	if !strings.Contains(unit, "ExecStart=\"/home/my user/100%%/dmb-studio\" serve --addr 127.0.0.1:8765\n") {
		t.Fatalf("%s", "assert failed: !strings.Contains(unit, \"ExecStart=\\\"/home/my user/100%%/dmb-studio\\\" serve --addr 127.0.0.1:8765\\n\")")
	}
	if !strings.HasSuffix(unit, "WantedBy=default.target\n") {
		t.Fatal("assert failed: !strings.HasSuffix(unit, \"WantedBy=default.target\\n\")")
	}
	script, err := autostartVbs(`C:\Users\a"b\dmb-studio.exe`, addr)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(script, `C:\Users\a""b\dmb-studio.exe`) {
		t.Fatal("assert failed: !strings.Contains(script, `C:\\Users\\a\"\"b\\dmb-studio.exe`)")
	}
	if !strings.HasSuffix(script, "--if-not-running\", 0, False\r\n") {
		t.Fatal("assert failed: !strings.HasSuffix(script, \"--if-not-running\\\", 0, False\\r\\n\")")
	}
	if rt.Try(autostartVbs("C:\\bad\npath\\dmb.exe", addr)).Err == nil {
		t.Fatal("assert failed: rt.Try(autostartVbs(\"C:\\\\bad\\npath\\\\dmb.exe\", addr)).Err == nil")
	}
	if rt.Try(autostartVbs("test.exe", "-bad:44")).Err == nil {
		t.Fatal("assert failed: rt.Try(autostartVbs(\"test.exe\", \"-bad:44\")).Err == nil")
	}
}
