package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_PrThread_ThreadTimestampsAreValidatedWithoutChangingTheRenderedPage(t *testing.T) {
	v, err := threadNormalize(`<script>{"generated": "2026-01-01T12:00:00Z","title":"notes"}</script>`)
	if err != nil {
		t.Fatal(err)
	}
	if v != `<script>{"generated": "<generated>","title":"notes"}</script>` {
		t.Fatal("assert failed: v != `<script>{\"generated\": \"<generated>\",\"title\":\"notes\"}</script>`")
	}
	if rt.Try(threadNormalize(`{"generated":"missing"}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(threadNormalize(`{\"generated\":\"missing\"}`)).Err == nil")
	}
}
