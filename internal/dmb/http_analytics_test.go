package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HTTPAnalytics_StudioAnalyticsSupportsSecondsMillisecondsAndIndependentTables(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE model_perf(model_key,samples,output_tokens,gen_ms,ttft_samples,ttft_ms); INSERT INTO model_perf VALUES ('a',1,500,2000,2,60),('b',1,4,0,0,10),('c',0,999,1,0,0)"); err != nil {
		t.Fatal(err)
	}
	rows, err := analyticsPerf(db)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rows) == 2 && rows[0].TokPerSec == 250.0 && rows[0].AvgTtftMs == 30.0) {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[0].TokPerSec == 250.0 && rows[0].AvgTtftMs == 30.0)")
	}
	if !(rows[1].TokPerSec == 0.0 && rows[1].AvgTtftMs == 0.0) {
		t.Fatal("assert failed: !(rows[1].TokPerSec == 0.0 && rows[1].AvgTtftMs == 0.0)")
	}
	if rt.Try(analyticsWindows(db)).Err == nil {
		t.Fatal("assert failed: rt.Try(analyticsWindows(db)).Err == nil")
	}
	if analyticsStamp(1700000000900) != "2023-11-14T22:13:20Z" {
		t.Fatal("assert failed: analyticsStamp(1700000000900) != \"2023-11-14T22:13:20Z\"")
	}
	if analyticsStamp(1700000000) != analyticsStamp(1700000000900) {
		t.Fatal("assert failed: analyticsStamp(1700000000) != analyticsStamp(1700000000900)")
	}
	if analyticsStamp(0) != "" {
		t.Fatal("assert failed: analyticsStamp(0) != \"\"")
	}
}
