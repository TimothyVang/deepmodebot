package main

import (
	"testing"
)

func Test_Main_TheExecutableBasenameSelectsTheOfflineProtocol(t *testing.T) {
	if toolName("gh.exe") != "gh" {
		t.Fatal("assert failed: toolName(\"gh.exe\") != \"gh\"")
	}
	if toolName("/bin/agent-browser") != "agent-browser" {
		t.Fatal("assert failed: toolName(\"/bin/agent-browser\") != \"agent-browser\"")
	}
	if toolName("custom.exe.bak") != "custom.exe.bak" {
		t.Fatal("assert failed: toolName(\"custom.exe.bak\") != \"custom.exe.bak\"")
	}
}
