package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Scrape_MediaTimestampsMustBeValidBeforeComparingResults(t *testing.T) {
	if rt.Try(mediaJSON(`{"observed_utc":"bad"}`)).Err == nil {
		t.Fatal("assert failed: rt.Try(mediaJSON(`{\"observed_utc\":\"bad\"}`)).Err == nil")
	}
	result := rt.Try(mediaJSON(`{"observed_utc":"2025-01-01T00:00:00Z","id":7}`))
	if !(result.Err == nil && result.Value.Encode() == "{\"id\":7}") {
		t.Fatal("assert failed: !(result.Err == nil && result.Value.Encode() == \"{\\\"id\\\":7}\")")
	}
}
