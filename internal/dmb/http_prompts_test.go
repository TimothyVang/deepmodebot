package dmb

import (
	"testing"
)

func Test_HTTPPrompts_StudioPromptSnapshotExtensionsAreRestrictedToTextFiles(t *testing.T) {
	if !promptAllowed("plugin/SKILL.MD") {
		t.Fatal("assert failed: !promptAllowed(\"plugin/SKILL.MD\")")
	}
	if !promptAllowed("test.yaml") {
		t.Fatal("assert failed: !promptAllowed(\"test.yaml\")")
	}
	if promptAllowed("instructions.md.exe") {
		t.Fatal("assert failed: promptAllowed(\"instructions.md.exe\")")
	}
	if promptAllowed(".json") {
		t.Fatal("assert failed: promptAllowed(\".json\")")
	}
}
