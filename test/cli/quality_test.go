package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Quality_QualityComparisonsRetainMetricsAndValidateNestedAcknowledgementDates(t *testing.T) {
	ack, err := parse(`{"acks":[{"acked_utc":"2026-01-02T03:04:05Z","nesting":5}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := qualityRecord(ack, "")
	if err != nil {
		t.Fatal(err)
	}
	v2, err := parse(`{"acks":[{"acked_utc":"<time>","nesting":5}]}`)
	if err != nil {
		t.Fatal(err)
	}
	if !equivalent(v, v2) {
		t.Fatal("assert failed: !equivalent(v, v2)")
	}
	v3, err := parse(`{"observed_utc":"invalid"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(qualityRecord(v3, "")).Err == nil {
		t.Fatal("assert failed: rt.Try(qualityRecord(v3, \"\")).Err == nil")
	}
}
