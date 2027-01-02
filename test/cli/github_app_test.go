package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_GithubApp_PollComparisonVerifiesTimestampsBeforeRemovingClockDifferences(t *testing.T) {
	v, err := appOutput("2026-01-08T01:02:03Z bot: polled notes")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v.AsString(), new("<timestamp> bot: polled notes")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"<timestamp> bot: polled notes\"))")
	}
	if rt.Try(appOutput("invalid bot: polled notes")).Err == nil {
		t.Fatal("assert failed: rt.Try(appOutput(\"invalid bot: polled notes\")).Err == nil")
	}
}
