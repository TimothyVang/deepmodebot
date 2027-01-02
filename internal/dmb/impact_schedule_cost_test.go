package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactScheduleCost_SchedulerReservationsPreserveDecimalCostAtTheAuthorizationBoundary(t *testing.T) {
	price, err := jsonx.Parse("0.07")
	if err != nil {
		t.Fatal(err)
	}
	v, err := scheduleCost(price, 180, 12.6)
	if err != nil {
		t.Fatal(err)
	}
	if v != "12.60" {
		t.Fatal("assert failed: v != \"12.60\"")
	}
	if rt.Try(scheduleCost(price, 180, 12.599999999999998)).Err == nil {
		t.Fatal("assert failed: rt.Try(scheduleCost(price, 180, 12.599999999999998)).Err == nil")
	}
	v2, err := jsonx.Parse("1e-6")
	if err != nil {
		t.Fatal(err)
	}
	v3, err := scheduleCost(v2, 180, 0.00018)
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "0.000180" {
		t.Fatal("assert failed: v3 != \"0.000180\"")
	}
	v4, err := scheduleCost(cockpitNum(1), 360, 360.0)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "360" {
		t.Fatal("assert failed: v4 != \"360\"")
	}
}
