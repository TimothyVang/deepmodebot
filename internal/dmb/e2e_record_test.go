package dmb

import (
	"testing"
)

func Test_E2eRecord_E2eBrowserPreflightRequiresVersion0430OrHigher(t *testing.T) {
	if !e2eRecent("agent-browser 0.43.0") {
		t.Fatal("assert failed: !e2eRecent(\"agent-browser 0.43.0\")")
	}
	if !e2eRecent("v: 1.0.0") {
		t.Fatal("assert failed: !e2eRecent(\"v: 1.0.0\")")
	}
	if e2eRecent("agent-browser 0.42.99") {
		t.Fatal("assert failed: e2eRecent(\"agent-browser 0.42.99\")")
	}
	if e2eRecent("unavailable") {
		t.Fatal("assert failed: e2eRecent(\"unavailable\")")
	}
}
