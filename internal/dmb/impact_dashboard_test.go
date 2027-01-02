package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactDashboard_DashboardOptionsDeduplicateValidIDsAndRejectPathsOrOutOfRangePorts(t *testing.T) {
	cfg, err := impactDashboardOptions("/repo", []string{"dashboard", "--id", "demo", "next", "--id=demo", "--port", "0"})
	if err != nil {
		t.Fatal(err)
	}
	if !(len(cfg.Ids) == 2 && cfg.Ids[1] == "next" && cfg.Port == 0) {
		t.Fatal("assert failed: !(len(cfg.Ids) == 2 && cfg.Ids[1] == \"next\" && cfg.Port == 0)")
	}
	if rt.Try(impactDashboardOptions("/repo", []string{"dashboard", "--id", "../x"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactDashboardOptions(\"/repo\", []string{\"dashboard\", \"--id\", \"../x\"})).Err == nil")
	}
	if rt.Try(impactDashboardOptions("/repo", []string{"dashboard", "--id", "ok", "--port=65536"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactDashboardOptions(\"/repo\", []string{\"dashboard\", \"--id\", \"ok\", \"--port=65536\"})).Err == nil")
	}
	if rt.Try(impactDashboardOptions("/repo", []string{"dashboard"})).Err == nil {
		t.Fatal("assert failed: rt.Try(impactDashboardOptions(\"/repo\", []string{\"dashboard\"})).Err == nil")
	}
}

func Test_ImpactDashboard_DashboardExposesOnlyNumericMeasuresAndKnownStatuses(t *testing.T) {
	report, err := jsonx.Parse(`{"mode":"private","assigned":true,"arms":{"baseline":{"tokens":-3,"statuses":{"private":1,"failed":2},"effort":{"recorded":"private","complete":1}}}}`)
	if err != nil {
		t.Fatal(err)
	}
	safe := impactPublicReport(report)
	if strings.Contains(safe.Encode(), "private") {
		t.Fatal("assert failed: strings.Contains(safe.Encode(), \"private\")")
	}
	v, ok := safe.Get("assigned")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	v2, ok2 := safe.Get("arms")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	arm, ok3 := v2.Get("baseline")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok4 := arm.Get("tokens")
	if !ok4 {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	v4, ok5 := arm.Get("statuses")
	if !ok5 {
		t.Fatal(rt.NotFound{})
	}
	v5, ok6 := v4.Get("failed")
	if !ok6 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v5.AsInt(), new(2)) {
		t.Fatal("assert failed: !rt.Equal(v5.AsInt(), new(2))")
	}
	v6, ok7 := arm.Get("effort")
	if !ok7 {
		t.Fatal(rt.NotFound{})
	}
	v7, ok8 := v6.Get("complete")
	if !ok8 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v7.AsBool(), new(false)) {
		t.Fatal("assert failed: !rt.Equal(v7.AsBool(), new(false))")
	}
}
