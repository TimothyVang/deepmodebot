package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_QuotaAudit_QuotaAuditFollowsLinkedConversationsOnceAndRetainsValidCallsAroundParseErrors(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	root := "/brain"
	first := "12345678-abcd-1234-1234-123456789abc"
	other := "22222222-aaaa-bbbb-cccc-333333333333"
	third := "55555555-aaaa-bbbb-cccc-333333333333"
	for _, id := range []string{first, other, third, "unrelated"} {
		dir := nativeJoin(root, id)
		if err := h.Fs.MakeDirAll(nativeJoin(dir, ".system_generated/logs")); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.WriteText(nativeJoin(dir, quotaLog), "{}\n"); err != nil {
			t.Fatal(err)
		}
	}
	spawn := `{"tool_calls":[{"name":"invoke_subagent","args":{"Model":"FLASH_LITE","Role":"scout_r2"}},{"name":"invoke_subagent","args":{"TypeName":"security-reviewer"}},{"name":"other"}]}`
	if err := h.Fs.WriteText(nativeJoin(nativeJoin(root, first), quotaLog), other+" "+other+"\n"+spawn+"\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin(nativeJoin(root, other), quotaLog), `{"text":"`+first+" "+third+"\"}\n"); err != nil {
		t.Fatal(err)
	}
	report, err := quotaAudit(h, root, new(first))
	if err != nil {
		t.Fatal(err)
	}
	if !(report.ConversationsScanned == 3 && report.TotalSteps == 4) {
		t.Fatal("assert failed: !(report.ConversationsScanned == 3 && report.TotalSteps == 4)")
	}
	if !(len(report.TraceFindings) == 3 && boardDisplay(report.TraceFindings[0], "conversation", "") == first) {
		t.Fatal("assert failed: !(len(report.TraceFindings) == 3 && boardDisplay(report.TraceFindings[0], \"conversation\", \"\") == first)")
	}
	if !strings.Contains(boardDisplay(report.TraceFindings[0], "parse_error", ""), "line 1") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(report.TraceFindings[0], \"parse_error\", \"\"), \"line 1\")")
	}
	if boardDisplay(report.TraceFindings[1], "conversation", "") != other {
		t.Fatal("assert failed: boardDisplay(report.TraceFindings[1], \"conversation\", \"\") != other")
	}
	if boardDisplay(report.TraceFindings[2], "conversation", "") != third {
		t.Fatal("assert failed: boardDisplay(report.TraceFindings[2], \"conversation\", \"\") != third")
	}
	if !(report.LightModelSpawns == 1 && report.HeavyReviewerSpawns == 1 && report.RespawnHits == 1) {
		t.Fatal("assert failed: !(report.LightModelSpawns == 1 && report.HeavyReviewerSpawns == 1 && report.RespawnHits == 1)")
	}
	if !(len(report.Warnings) == 2 && strings.HasPrefix(report.Warnings[0], "HEAVY_REVIEWER_BURN")) {
		t.Fatal("assert failed: !(len(report.Warnings) == 2 && strings.HasPrefix(report.Warnings[0], \"HEAVY_REVIEWER_BURN\"))")
	}
	if quotaAuditOutput(report, false) != "transcript_audit: convs=3 steps=4 mb=0.0 spawns=2 overhead=100.0% inherit=50.0%" {
		t.Fatalf("%s", "assert failed: quotaAuditOutput(report, false) != \"transcript_audit: convs=3 steps=4 mb=0.0 spawns=2 overhead=100.0% inherit=50.0%\"")
	}
	v, err := quotaTargets(h, root, new("missing"))
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 4 {
		t.Fatal("assert failed: len(v) != 4")
	}
	if rt.Try(quotaTargets(h, "/missing", nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(quotaTargets(h, \"/missing\", nil)).Err == nil")
	}
}

func Test_QuotaAudit_QuotaAuditRespectsStrictThresholdsAndReportsPercentagesRoundedToOneDecimal(t *testing.T) {
	report := QuotaAudit{SubagentSpawns: 12, OverheadSpawns: 9, InheritModelSpawns: 8}
	quotaWarnings(&report)
	if !(report.OverheadPct == 75.0 && report.InheritPct == 66.7 && len(report.Warnings) == 0) {
		t.Fatal("assert failed: !(report.OverheadPct == 75.0 && report.InheritPct == 66.7 && len(report.Warnings) == 0)")
	}
	busy := QuotaAudit{SubagentSpawns: 13, OverheadSpawns: 13, InheritModelSpawns: 12, HeavyReviewerSpawns: 1, RespawnHits: 3}
	quotaWarnings(&busy)
	if len(busy.Warnings) != 5 {
		t.Fatal("assert failed: len(busy.Warnings) != 5")
	}
	if !strings.HasPrefix(busy.Warnings[0], "HIGH_SUBAGENT_MULTIPLIER") {
		t.Fatal("assert failed: !strings.HasPrefix(busy.Warnings[0], \"HIGH_SUBAGENT_MULTIPLIER\")")
	}
	if !strings.HasPrefix(busy.Warnings[1], "OVERHEAD_DOMINATED: 100% (13/13)") {
		t.Fatalf("%s", "assert failed: !strings.HasPrefix(busy.Warnings[1], \"OVERHEAD_DOMINATED: 100% (13/13)\")")
	}
	if !strings.HasPrefix(busy.Warnings[2], "HEAVY_MODEL_INHERITANCE: 92.3% (12/13)") {
		t.Fatalf("%s", "assert failed: !strings.HasPrefix(busy.Warnings[2], \"HEAVY_MODEL_INHERITANCE: 92.3% (12/13)\")")
	}
	if !strings.HasPrefix(busy.Warnings[4], "RESPAWN_TAX: 3 ") {
		t.Fatal("assert failed: !strings.HasPrefix(busy.Warnings[4], \"RESPAWN_TAX: 3 \")")
	}
	data, err := jsonx.Parse(quotaAuditOutput(busy, true))
	if err != nil {
		t.Fatal(err)
	}
	if boardRenderScore(data, "subagent_spawns") != 13 {
		t.Fatal("assert failed: boardRenderScore(data, \"subagent_spawns\") != 13")
	}
}

func Test_QuotaAudit_QuotaAuditKeepsReviewerCodingAndRecoveryClassificationsIndependent(t *testing.T) {
	report := QuotaAudit{}
	roles := QuotaRoles{
		Overhead: compileRule("(?i)(?:^|[^A-Za-z0-9])(?:orchestrator|explorer|scout|reviewer|challenger|auditor|verifier|judge|sentinel|interviewer|monitor|heartbeat)(?:$|[^A-Za-z0-9])"),
		Review:   compileRule("(?i)(?:^|[^A-Za-z0-9])(?:reviewer|security-reviewer|verifier|panel|prosecutor|auditor|judge)(?:$|[^A-Za-z0-9])"),
		Respawn:  compileRule("(?i)(?:_[rR][2-9](?:$|[^A-Za-z0-9])|(?:^|[^A-Za-z0-9])round\\s*[2-9](?:$|[^A-Za-z0-9]))"),
	}
	v, err := jsonx.Parse(`{"Model":" \"Flash\" ","Role":"reviewer_round 3"}`)
	if err != nil {
		t.Fatal(err)
	}
	quotaSpawn(&report, roles, v)
	v2, err := jsonx.Parse(`{"Role":"panel_r10"}`)
	if err != nil {
		t.Fatal(err)
	}
	quotaSpawn(&report, roles, v2)
	v3, err := jsonx.Parse(`{"Role":"monitoring","TypeName":"research"}`)
	if err != nil {
		t.Fatal(err)
	}
	quotaSpawn(&report, roles, v3)
	quotaSpawn(&report, roles, jsonx.Value{})
	if !(report.SubagentSpawns == 4 && report.LightModelSpawns == 1) {
		t.Fatal("assert failed: !(report.SubagentSpawns == 4 && report.LightModelSpawns == 1)")
	}
	if !(report.HeavyReviewerSpawns == 1 && report.RespawnHits == 1) {
		t.Fatal("assert failed: !(report.HeavyReviewerSpawns == 1 && report.RespawnHits == 1)")
	}
	if !(report.CodingSpawns == 2 && report.OverheadSpawns == 2) {
		t.Fatal("assert failed: !(report.CodingSpawns == 2 && report.OverheadSpawns == 2)")
	}
}
