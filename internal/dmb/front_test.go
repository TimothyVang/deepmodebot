package dmb

import (
	"testing"
)

func Test_Front_FrontDoorSeparatesTyposFromPromptsAndPreservesCommandPrecedence(t *testing.T) {
	if frontdoor([]string{}) != FrontdoorHelp {
		t.Fatal("assert failed: frontdoor([]string{}) != FrontdoorHelp")
	}
	if frontdoor([]string{"run", "build"}) != FrontdoorCommand {
		t.Fatal("assert failed: frontdoor([]string{\"run\", \"build\"}) != FrontdoorCommand")
	}
	if frontdoor([]string{"--model=local", "build"}) != FrontdoorRun {
		t.Fatal("assert failed: frontdoor([]string{\"--model=local\", \"build\"}) != FrontdoorRun")
	}
	if frontdoor([]string{"--", "build"}) != FrontdoorRun {
		t.Fatal("assert failed: frontdoor([]string{\"--\", \"build\"}) != FrontdoorRun")
	}
	if frontdoor([]string{"fix the tests"}) != FrontdoorRun {
		t.Fatal("assert failed: frontdoor([]string{\"fix the tests\"}) != FrontdoorRun")
	}
	if frontdoor([]string{"build", "app"}) != FrontdoorRun {
		t.Fatal("assert failed: frontdoor([]string{\"build\", \"app\"}) != FrontdoorRun")
	}
	if frontdoor([]string{"stauts"}) != FrontdoorUnknown {
		t.Fatal("assert failed: frontdoor([]string{\"stauts\"}) != FrontdoorUnknown")
	}
	if frontdoor([]string{"--typo", "build"}) != FrontdoorUnknown {
		t.Fatal("assert failed: frontdoor([]string{\"--typo\", \"build\"}) != FrontdoorUnknown")
	}
}

func Test_Front_OnlyTheBareStudioAliasStartsTheServer(t *testing.T) {
	if entryCommand("dmb-studio", []string{}) != "studio" {
		t.Fatal("assert failed: entryCommand(\"dmb-studio\", []string{}) != \"studio\"")
	}
	if entryCommand("dmb-studio", []string{"--help"}) != "--help" {
		t.Fatal("assert failed: entryCommand(\"dmb-studio\", []string{\"--help\"}) != \"--help\"")
	}
	if entryCommand("dmb-studio", []string{"serve", "--stdio"}) != "serve" {
		t.Fatal("assert failed: entryCommand(\"dmb-studio\", []string{\"serve\", \"--stdio\"}) != \"serve\"")
	}
	for _, name := range []string{"dmb", "deepmodebot", "deepmode", "dmb-gate", "dmb-net"} {
		if entryCommand(name, []string{}) != "help" {
			t.Fatal("assert failed: entryCommand(name, []string{}) != \"help\"")
		}
	}
}
