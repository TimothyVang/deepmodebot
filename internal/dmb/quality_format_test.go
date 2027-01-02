package dmb

import (
	"testing"
)

func Test_QualityFormat_QualityReportGroupedCountsCappedPathsAndRoundedAverages(t *testing.T) {
	if cqCommas(1000000) != "1,000,000" {
		t.Fatal("assert failed: cqCommas(1000000) != \"1,000,000\"")
	}
	if cqFmtInt(cqCap) != ">1e18" {
		t.Fatal("assert failed: cqFmtInt(cqCap) != \">1e18\"")
	}
	if cqFmtAvg(1000000.0) != "1.0e+06" {
		t.Fatal("assert failed: cqFmtAvg(1000000.0) != \"1.0e+06\"")
	}
	if cqFmtAvg(1.25) != "1.2" {
		t.Fatal("assert failed: cqFmtAvg(1.25) != \"1.2\"")
	}
	if cqFmtAvg(1.15) != "1.1" {
		t.Fatal("assert failed: cqFmtAvg(1.15) != \"1.1\"")
	}
	if cqFmtAvg(1.35) != "1.4" {
		t.Fatal("assert failed: cqFmtAvg(1.35) != \"1.4\"")
	}
}
