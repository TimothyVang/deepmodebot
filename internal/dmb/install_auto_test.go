package dmb

import (
	"strings"
	"testing"
)

func Test_InstallAuto_AutoUpdatePreservesUnrelatedCronLinesAndRemovesDuplicateTaggedEntries(t *testing.T) {
	base := "0 1 * * * backup\n"
	line := installCronCommandLine("/opt/my's 100% $(id)/dmb")
	if line != "17 * * * * '/opt/my'\\''s 100\\% $(id)/dmb' update --quiet" {
		t.Fatalf("%s", "assert failed: line != \"17 * * * * '/opt/my'\\\\''s 100\\\\% $(id)/dmb' update --quiet\"")
	}
	once := installCronWithLine(base, new(line))
	if once != base+line+" # deepmodebot-auto-update\n" {
		t.Fatal("assert failed: once != base + line + \" # deepmodebot-auto-update\\n\"")
	}
	if installCronWithLine(once+"\nold "+installCronTag+"\n", new(line)) != once {
		t.Fatal("assert failed: installCronWithLine(once + \"\\nold \" + installCronTag + \"\\n\", new(line)) != once")
	}
	if installCronWithLine(once, nil) != base {
		t.Fatal("assert failed: installCronWithLine(once, nil) != base")
	}
	if installCronWithLine("old "+installCronTag+"\n", nil) != "" {
		t.Fatal("assert failed: installCronWithLine(\"old \" + installCronTag + \"\\n\", nil) != \"\"")
	}
}

func Test_InstallAuto_AutoUpdateEscapesWindowsScriptPathsAndSuppliesOneQuotedHourlyAction(t *testing.T) {
	body := installVbsRunScript(`C:\tools\a"b\dmb.exe`)
	if body != "CreateObject(\"WScript.Shell\").Run \"\"\"C:\\tools\\a\"\"b\\dmb.exe\"\" update --quiet\", 0, False\r\n" {
		t.Fatal("assert failed: body != \"CreateObject(\\\"WScript.Shell\\\").Run \\\"\\\"\\\"C:\\\\tools\\\\a\\\"\\\"b\\\\dmb.exe\\\"\\\" update --quiet\\\", 0, False\\r\\n\"")
	}
	args := installScheduleArgs("C:\\test dir\\auto-update.vbs")
	if !(len(args) == 8 && args[3] == "HOURLY" && args[5] == "DeepmodebotAutoUpdate") {
		t.Fatal("assert failed: !(len(args) == 8 && args[3] == \"HOURLY\" && args[5] == \"DeepmodebotAutoUpdate\")")
	}
	if args[7] != `wscript.exe //B //Nologo "C:\test dir\auto-update.vbs"` {
		t.Fatal("assert failed: args[7] != `wscript.exe //B //Nologo \"C:\\test dir\\auto-update.vbs\"`")
	}
	var message strings.Builder
	for range 300 {
		message.WriteString("é")
	}
	ok, detail := installAutoResult(InstallCommand{Code: 2, Out: message.String() + "tail"}, "ignored")
	if !(!ok && detail == message.String()) {
		t.Fatal("assert failed: !(!ok && detail == message.String())")
	}
}
