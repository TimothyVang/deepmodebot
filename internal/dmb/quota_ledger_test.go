package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QuotaLedger_QuotaRecordsPreserveLimitsAndAccumulateRequestsTokensAndCost(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	args := []string{"--root", "/repo", "--provider", "claude", "--tokens", "12", "--cost-usd", "1.25", "--limit-usd", "2.50"}
	opts, err := quotaLedgerArgs("record", args)
	if err != nil {
		t.Fatal(err)
	}
	v, v2, err := quotaLedgerRun(h, "status", QuotaLedgerArgs{Root: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v, B: v2}) != (rt.Tuple2[byte, string]{A: 0, B: "quota status: active=agy providers=0"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v, B: v2}) != (rt.Tuple2[byte, string]{A: 0, B: \"quota status: active=agy providers=0\"})")
	}
	v3, v4, err := quotaLedgerRun(h, "record", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v3, B: v4}) != (rt.Tuple2[byte, string]{A: 0, B: "quota recorded for claude"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v3, B: v4}) != (rt.Tuple2[byte, string]{A: 0, B: \"quota recorded for claude\"})")
	}
	v5, v6, err := quotaLedgerRun(h, "check", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v5, B: v6}) != (rt.Tuple2[byte, string]{A: 0, B: "quota check: provider=claude ok=true"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v5, B: v6}) != (rt.Tuple2[byte, string]{A: 0, B: \"quota check: provider=claude ok=true\"})")
	}
	more := QuotaLedgerArgs{Root: "/repo", Provider: new("claude"), Tokens: 4, Cost: 1.25}
	if _, _, err := quotaLedgerRun(h, "record", more); err != nil {
		t.Fatal(err)
	}
	v7, v8, err := quotaLedgerRun(h, "check", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v7, B: v8}) != (rt.Tuple2[byte, string]{A: 1, B: "quota check: provider=claude ok=false"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v7, B: v8}) != (rt.Tuple2[byte, string]{A: 1, B: \"quota check: provider=claude ok=false\"})")
	}
	_, _, ledger, err := quotaLoadLedger(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	row, ok := ledger.Providers.Get("claude")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(row.Requests == 2 && row.Tokens == 16 && row.CostUsd == 2.5 && row.LimitUsd == 2.5) {
		t.Fatal("assert failed: !(row.Requests == 2 && row.Tokens == 16 && row.CostUsd == 2.5 && row.LimitUsd == 2.5)")
	}
	if !(strings.HasSuffix(row.LastUpdated, "Z") && ledger.ActiveProvider == "agy") {
		t.Fatal("assert failed: !(strings.HasSuffix(row.LastUpdated, \"Z\") && ledger.ActiveProvider == \"agy\")")
	}
	v9, v10, err := quotaLedgerRun(h, "check", QuotaLedgerArgs{Root: "/repo"})
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v9, B: v10}) != (rt.Tuple2[byte, string]{A: 0, B: "quota check: provider=agy ok=true"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v9, B: v10}) != (rt.Tuple2[byte, string]{A: 0, B: \"quota check: provider=agy ok=true\"})")
	}
}

func Test_QuotaLedger_QuotaFailoverSkipsExhaustedProvidersAndPersistsTheFinalRateLimit(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	opts := QuotaLedgerArgs{Root: "/repo"}
	if _, _, err := quotaLedgerRun(h, "record", QuotaLedgerArgs{Root: "/repo", Provider: new("claude"), Cost: 50.0}); err != nil {
		t.Fatal(err)
	}
	v, v2, err := quotaLedgerRun(h, "failover", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v, B: v2}) != (rt.Tuple2[byte, string]{A: 0, B: "quota failover: switched=true active=codex"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v, B: v2}) != (rt.Tuple2[byte, string]{A: 0, B: \"quota failover: switched=true active=codex\"})")
	}
	v3, v4, err := quotaLedgerRun(h, "failover", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v3, B: v4}) != (rt.Tuple2[byte, string]{A: 1, B: "quota failover: switched=false active=codex"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v3, B: v4}) != (rt.Tuple2[byte, string]{A: 1, B: \"quota failover: switched=false active=codex\"})")
	}
	v5, v6, err := quotaLedgerRun(h, "check", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v5, B: v6}) != (rt.Tuple2[byte, string]{A: 1, B: "quota check: provider=codex ok=false"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v5, B: v6}) != (rt.Tuple2[byte, string]{A: 1, B: \"quota check: provider=codex ok=false\"})")
	}
	if _, _, err := quotaLedgerRun(h, "record", QuotaLedgerArgs{Root: "/repo", Provider: new("claude"), Limit: new(float64(0.0))}); err != nil {
		t.Fatal(err)
	}
	v7, v8, err := quotaLedgerRun(h, "failover", opts)
	if err != nil {
		t.Fatal(err)
	}
	if (rt.Tuple2[byte, string]{A: v7, B: v8}) != (rt.Tuple2[byte, string]{A: 0, B: "quota failover: switched=true active=claude"}) {
		t.Fatal("assert failed: (rt.Tuple2[byte, string]{A: v7, B: v8}) != (rt.Tuple2[byte, string]{A: 0, B: \"quota failover: switched=true active=claude\"})")
	}
	code, out, err := quotaLedgerRun(h, "check", QuotaLedgerArgs{Root: "/repo", JSON: true})
	if err != nil {
		t.Fatal(err)
	}
	if code != 0 {
		t.Fatal("assert failed: code != 0")
	}
	v9, err := jsonx.Decode[QuotaCheck](out)
	if err != nil {
		t.Fatal(err)
	}
	if !v9.OK {
		t.Fatal("assert failed: !v9.OK")
	}
}

func Test_QuotaLedger_QuotaRejectsInvalidCostsAndUnknownCommandFlagsBeforeWriting(t *testing.T) {
	for _, invalid := range []string{"-1", "NaN", "Inf", "-Infinity", "invalid"} {
		if rt.Try(quotaLedgerArgs("record", []string{"--cost-usd", invalid})).Err == nil {
			t.Fatal("assert failed: rt.Try(quotaLedgerArgs(\"record\", []string{\"--cost-usd\", invalid})).Err == nil")
		}
		if rt.Try(quotaLedgerArgs("record", []string{"--limit-usd", invalid})).Err == nil {
			t.Fatal("assert failed: rt.Try(quotaLedgerArgs(\"record\", []string{\"--limit-usd\", invalid})).Err == nil")
		}
	}
	if rt.Try(quotaLedgerArgs("record", []string{"--tokens", "-1"})).Err == nil {
		t.Fatal("assert failed: rt.Try(quotaLedgerArgs(\"record\", []string{\"--tokens\", \"-1\"})).Err == nil")
	}
	if rt.Try(quotaLedgerArgs("status", []string{"--provider", "agy"})).Err == nil {
		t.Fatal("assert failed: rt.Try(quotaLedgerArgs(\"status\", []string{\"--provider\", \"agy\"})).Err == nil")
	}
	if rt.Try(quotaLedgerArgs("failover", []string{"--from"})).Err == nil {
		t.Fatal("assert failed: rt.Try(quotaLedgerArgs(\"failover\", []string{\"--from\"})).Err == nil")
	}
}

func Test_QuotaLedger_QuotaHandlesMalformedLedgersAndRejectsRedirectedState(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	if err := h.Fs.MakeDirAll("/repo/.scratch/quota-guard"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/quota-guard/ledger.json", "not json"); err != nil {
		t.Fatal(err)
	}
	_, _, ledger, err := quotaLoadLedger(h, "/repo")
	if err != nil {
		t.Fatal(err)
	}
	if !(ledger.ActiveProvider == "agy" && ledger.Providers.Len() == 0) {
		t.Fatal("assert failed: !(ledger.ActiveProvider == \"agy\" && ledger.Providers.Len() == 0)")
	}
	if err := h.Fs.MakeDirAll("/other"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.Symlink("/repo/.scratch/quota-guard", "/other/.scratch"); err != nil {
		t.Fatal(err)
	}
	if rt.Try2(quotaLedgerRun(h, "record", QuotaLedgerArgs{Root: "/other"})).Err == nil {
		t.Fatal("assert failed: rt.Try2(quotaLedgerRun(h, \"record\", QuotaLedgerArgs{Root: \"/other\"})).Err == nil")
	}
}
