package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Fixtures_FixtureSetupReportsInvalidSQL(t *testing.T) {
	if err := seed(":memory:", "CREATE TABLE sample(n INTEGER); INSERT INTO sample VALUES(1);"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(seed(":memory:", "INSERT INTO missing VALUES(1)")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(seed(\":memory:\", \"INSERT INTO missing VALUES(1)\")).Err == nil")
	}
}
