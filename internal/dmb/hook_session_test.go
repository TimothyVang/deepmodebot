package dmb

import (
	"testing"
)

func Test_HookSession_HookNoticesTrackRepeatedEditsAndCommandsUntilVerificationResetsEdits(t *testing.T) {
	state := HookThrashState{}
	for range 4 {
		if hookRecordThrashSignal(&state, HookThrashSignalEdit{"src/test"}) != nil {
			t.Fatal("assert failed: hookRecordThrashSignal(&state, HookThrashSignalEdit{\"src/test\"}) != nil")
		}
	}
	if hookRecordThrashSignal(&state, HookThrashSignalEdit{"src\\test"}) == nil {
		t.Fatal("assert failed: hookRecordThrashSignal(&state, HookThrashSignalEdit{\"src\\\\test\"}) == nil")
	}
	if hookRecordThrashSignal(&state, HookThrashSignalShell{"cargo  test"}) != nil {
		t.Fatal("assert failed: hookRecordThrashSignal(&state, HookThrashSignalShell{\"cargo  test\"}) != nil")
	}
	if state.SameFileEditStreak != 0 {
		t.Fatal("assert failed: state.SameFileEditStreak != 0")
	}
	if hookRecordThrashSignal(&state, HookThrashSignalShell{"cargo test"}) != nil {
		t.Fatal("assert failed: hookRecordThrashSignal(&state, HookThrashSignalShell{\"cargo test\"}) != nil")
	}
	if hookRecordThrashSignal(&state, HookThrashSignalShell{"cargo test"}) == nil {
		t.Fatal("assert failed: hookRecordThrashSignal(&state, HookThrashSignalShell{\"cargo test\"}) == nil")
	}
	if hookRecordThrashSignal(&state, HookThrashSignalEdit{"src/test"}) != nil {
		t.Fatal("assert failed: hookRecordThrashSignal(&state, HookThrashSignalEdit{\"src/test\"}) != nil")
	}
	if state.SameShellStreak != 0 {
		t.Fatal("assert failed: state.SameShellStreak != 0")
	}
}

func Test_HookSession_HookInspectionQuestionsStayQuietUntilEditsOrAlwaysOnPolicy(t *testing.T) {
	if !hookQuietContext(false, HookSpecModeSession, "How does this library work?") {
		t.Fatal("assert failed: !hookQuietContext(false, HookSpecModeSession, \"How does this library work?\")")
	}
	if hookQuietContext(false, HookSpecModeSession, "How does it work? Fix it.") {
		t.Fatal("assert failed: hookQuietContext(false, HookSpecModeSession, \"How does it work? Fix it.\")")
	}
	if hookQuietContext(false, HookSpecModeAlways, "Explain this.") {
		t.Fatal("assert failed: hookQuietContext(false, HookSpecModeAlways, \"Explain this.\")")
	}
	if !hookQuietContext(true, HookSpecModeAlways, "Explain this.") {
		t.Fatal("assert failed: !hookQuietContext(true, HookSpecModeAlways, \"Explain this.\")")
	}
}
