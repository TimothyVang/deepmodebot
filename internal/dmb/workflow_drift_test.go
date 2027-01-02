package dmb

import (
	"testing"
)

func Test_WorkflowDrift_WorkflowLocalCalendarConvertsAUnixTimestampAcrossHostTimeZones(t *testing.T) {
	date, err := wfCalendarDay(1798416000)
	if err != nil {
		t.Fatal(err)
	}
	if !ciIn([]string{"2026-12-27", "2026-12-28"}, date) {
		t.Fatal("assert failed: !ciIn([]string{\"2026-12-27\", \"2026-12-28\"}, date)")
	}
}
