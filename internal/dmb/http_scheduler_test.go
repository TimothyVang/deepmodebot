package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPScheduler_StudioUTCSchedulesUseInclusiveRangesSundayZeroStepsAndLists(t *testing.T) {
	sun, err := rt.ParseTime("2026-12-27T17:30:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if !cronMatches("*/15 9-17 * 11,12 0", sun) {
		t.Fatal("assert failed: !cronMatches(\"*/15 9-17 * 11,12 0\", sun)")
	}
	if !cronMatches("30 17 27 12 0", sun) {
		t.Fatal("assert failed: !cronMatches(\"30 17 27 12 0\", sun)")
	}
	if cronMatches("30 17 27 12 7", sun) {
		t.Fatal("assert failed: cronMatches(\"30 17 27 12 7\", sun)")
	}
	if cronMatches("* * 31 2 *", sun) {
		t.Fatal("assert failed: cronMatches(\"* * 31 2 *\", sun)")
	}
	if cronMatches("*/0 * * * *", sun) {
		t.Fatal("assert failed: cronMatches(\"*/0 * * * *\", sun)")
	}
	if cronMatches("* * * *", sun) {
		t.Fatal("assert failed: cronMatches(\"* * * *\", sun)")
	}
	if cronMatches("*/7 * * * *", sun) {
		t.Fatal("assert failed: cronMatches(\"*/7 * * * *\", sun)")
	}
}

func Test_HTTPScheduler_StudioSkipsDisabledAndAlreadyFiredCronIdsForTheMinute(t *testing.T) {
	stamp, err := rt.ParseTime("2026-12-27T17:30:00Z")
	if err != nil {
		t.Fatal(err)
	}
	clock := StudioScheduler{Next: 0, Minute: -1}
	row := HttpCron{CronID: "demo", Schedule: "* * * * *", Payload: jsonx.Value{}}
	h := &Host{}
	h.Process = sys.SystemProcess()
	h.Net = sys.LiveNet()
	var workers []HttpWorker
	defer func() {
		rt.Each(workers, func(worker HttpWorker) { httpStop(h, worker) })
	}()
	if cronDue(clock, row, stamp, workers) {
		t.Fatal("assert failed: cronDue(clock, row, stamp, workers)")
	}
	row.Enabled = true
	if !cronDue(clock, row, stamp, workers) {
		t.Fatal("assert failed: !cronDue(clock, row, stamp, workers)")
	}
	clock.Launched.Insert("demo")
	if cronDue(clock, row, stamp, workers) {
		t.Fatal("assert failed: cronDue(clock, row, stamp, workers)")
	}
}
