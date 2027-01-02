package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LoopRun_LoopComparisonCountsRetriesAndRejectsMissingPricesReportedAsZero(t *testing.T) {
	data, err := parse(`{"invocation_cost":{"priced_attempts":0,"unpriced_attempts":2,"reported_usd":null}}`)
	if err != nil {
		t.Fatal(err)
	}
	if err := runPrices(data, 0, 2); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(runPrices(data, 0, 1)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(runPrices(data, 0, 1)).Err == nil")
	}
	free, err := parse(`{"invocation_cost":{"priced_attempts":0,"unpriced_attempts":2,"reported_usd":0}}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(runPrices(free, 0, 2)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(runPrices(free, 0, 2)).Err == nil")
	}
}
