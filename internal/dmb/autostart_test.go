package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Autostart_StudioAutostartFlagsDefaultToStatusAndPreserveAliasesWithoutSideEffects(t *testing.T) {
	action, addr, json, err := autostartParse([]string{"-addr=[::1]:5555", "--json"})
	if err != nil {
		t.Fatal(err)
	}
	if !(action == "status" && addr == "[::1]:5555" && json) {
		t.Fatal("assert failed: !(action == \"status\" && addr == \"[::1]:5555\" && json)")
	}
	cmd, host, _, err := autostartParse([]string{"START", "--addr", ""})
	if err != nil {
		t.Fatal(err)
	}
	if !(cmd == "start" && host == autostartDefault) {
		t.Fatal("assert failed: !(cmd == \"start\" && host == autostartDefault)")
	}
	result := rt.Try3(autostartParse([]string{"on", "-addr"}))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "flag --addr requires a value") {
		t.Fatal("assert failed: !(ok && failure.Message == \"flag --addr requires a value\")")
	}
	if rt.Try3(autostartParse([]string{"unknown"})).Err == nil {
		t.Fatal("assert failed: rt.Try3(autostartParse([]string{\"unknown\"})).Err == nil")
	}
}
