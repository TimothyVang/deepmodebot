package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeJudgeScoresTest_JudgeScoringAcceptsTheFinalFencedBlockAndNormalizesScoreNumbers(t *testing.T) {
	reply := "```json{}\n```\ntext\n```json\n{\"A\":{\"scores\":[1.0,2],\"notes\":false},\"B\":{\"scores\":[0,1]}}\n```"
	scored, err := outcomeJudgeParse(reply, []string{"A", "B"}, 2)
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(scored) != `{"A":{"notes":"False","scores":[1,2],"total":3},"B":{"notes":"","scores":[0,1],"total":1}}` {
		t.Fatal("assert failed: orderedJSON(scored) != `{\"A\":{\"notes\":\"False\",\"scores\":[1,2],\"total\":3},\"B\":{\"notes\":\"\",\"scores\":[0,1],\"total\":1}}`")
	}
	result := rt.Try(outcomeJudgeParse(reply, []string{"B"}, 1))
	if result.Err == nil {
		t.Fatal("assert failed: result.Err == nil")
	}
	failure, ok := result.Err.(UsageError)
	if !(ok && failure.Message == "B: needs a list of 1 scores, got [0,1]") {
		t.Fatal("assert failed: !(ok && failure.Message == \"B: needs a list of 1 scores, got [0,1]\")")
	}
	result2 := rt.Try(outcomeJudgeParse("no fence", []string{}, 1))
	if result2.Err == nil {
		t.Fatal("assert failed: result2.Err == nil")
	}
	failure2, ok2 := result2.Err.(UsageError)
	if !(ok2 && failure2.Message == "no fenced json block in the reply") {
		t.Fatal("assert failed: !(ok2 && failure2.Message == \"no fenced json block in the reply\")")
	}
	bad := "```json{\"A\":{\"scores\":[true]}}```"
	result3 := rt.Try(outcomeJudgeParse(bad, []string{"A"}, 1))
	if result3.Err == nil {
		t.Fatal("assert failed: result3.Err == nil")
	}
	failure3, ok3 := result3.Err.(UsageError)
	if !(ok3 && failure3.Message == "A: every score must be 0, 1 or 2, got [true]") {
		t.Fatal("assert failed: !(ok3 && failure3.Message == \"A: every score must be 0, 1 or 2, got [true]\")")
	}
}

func Test_OutcomeJudgeScoresTest_JudgeAgreementHandlesTiesReversedTotalsAndZeroVariance(t *testing.T) {
	if !rt.Equal(outcomeJudgeRanks([]int64{5, 1, 5, 7}), []float64{2.5, 1.0, 2.5, 4.0}) {
		t.Fatal("assert failed: !rt.Equal(outcomeJudgeRanks([]int64{5, 1, 5, 7}), []float64{2.5, 1.0, 2.5, 4.0})")
	}
	if !rt.Equal(outcomeJudgeSpearman([]int64{1, 1, 2}, []int64{2, 2, 1}).AsFloat(), new(float64(-1.0))) {
		t.Fatal("assert failed: !rt.Equal(outcomeJudgeSpearman([]int64{1, 1, 2}, []int64{2, 2, 1}).AsFloat(), new(float64(-1.0)))")
	}
	if !outcomeJudgeSpearman([]int64{1, 1}, []int64{2, 3}).IsNull() {
		t.Fatal("assert failed: !outcomeJudgeSpearman([]int64{1, 1}, []int64{2, 3}).IsNull()")
	}
	first, err := jsonx.Parse(`{"A":{"scores":[0,1,2],"total":3,"notes":"x"}}`)
	if err != nil {
		t.Fatal(err)
	}
	second, err := jsonx.Parse(`{"A":{"scores":[2,1,1],"total":4}}`)
	if err != nil {
		t.Fatal(err)
	}
	metrics, err := outcomeJudgeAgreement(first, second, []string{"A"})
	if err != nil {
		t.Fatal(err)
	}
	v, ok := metrics.Get("exact_cells")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsFloat(), new(float64(0.333))) {
		t.Fatal("assert failed: !rt.Equal(v.AsFloat(), new(float64(0.333)))")
	}
	v2, ok2 := metrics.Get("within_one_cells")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2.AsFloat(), new(float64(0.667))) {
		t.Fatal("assert failed: !rt.Equal(v2.AsFloat(), new(float64(0.667)))")
	}
	v3, ok3 := metrics.Get("mean_abs_total_diff")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v3.AsFloat(), new(float64(1.0))) {
		t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(1.0)))")
	}
	if rt.Try(outcomeJudgeAgreement(first, second, []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeJudgeAgreement(first, second, []string{})).Err == nil")
	}
}

func Test_OutcomeJudgeScoresTest_JudgeEligibilityRetainsRawScoresForContaminatedAttempts(t *testing.T) {
	packet, err := jsonx.Parse(`{"meta":{"pack":"review","exit":0},"scores":{"A":{"total":2}},"hits":["outside"]}`)
	if err != nil {
		t.Fatal(err)
	}
	verdict, err := outcomeJudgeVerdict(packet)
	if err != nil {
		t.Fatal(err)
	}
	if !(mcpBool(verdict, "contaminated") && !mcpBool(verdict, "eligible")) {
		t.Fatal("assert failed: !(mcpBool(verdict, \"contaminated\") && !mcpBool(verdict, \"eligible\"))")
	}
	v, ok := verdict.Get("scores")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v.IsNull() {
		t.Fatal("assert failed: !v.IsNull()")
	}
	v2, ok2 := verdict.Get("raw_scores")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := packet.Get("scores")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v2, v3) {
		t.Fatal("assert failed: !rt.Equal(v2, v3)")
	}
	clean, err := outcomeJudgeVerdict(tourPut(packet, "hits", tourRows([]jsonx.Value{})))
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(clean, "eligible") {
		t.Fatal("assert failed: !mcpBool(clean, \"eligible\")")
	}
}

func Test_OutcomeJudgeScoresTest_JudgeCollectionRecordsExecutionOnceAndPreservesInsertionOrder(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/stage"); err != nil {
		t.Fatal(err)
	}
	row, err := jsonx.Parse(`{"process_finished":true,"exit":0,"hidden":{"approved":true},"specs_after":{"valid":true,"fail":0,"pass":1},"outside_paths":[],"cost":3}`)
	if err != nil {
		t.Fatal(err)
	}
	rows := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "2", B: row}, rt.Tuple2[string, jsonx.Value]{A: "1", B: row}}
	text, err := outcomeJudgeFinalizeCollection(h, "/stage", "pack", rows)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(text, "$3") && strings.HasSuffix(text, "judge pack: pack\n")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"$3\") && strings.HasSuffix(text, \"judge pack: pack\\n\"))")
	}
	v, err := h.Fs.ReadText("/stage/measurements.json")
	if err != nil {
		t.Fatal(err)
	}
	data, err := jsonx.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := data.Get("2")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !mcpBool(v2, "execution_approved") {
		t.Fatal("assert failed: !mcpBool(v2, \"execution_approved\")")
	}
	pairs, err := outcomeJudgePairs(data, true)
	if err != nil {
		t.Fatal(err)
	}
	pair := pairs[0]
	first, _ := pair.A, pair.B
	if first != "2" {
		t.Fatal("assert failed: first != \"2\"")
	}
	if rt.Try(outcomeJudgeFinalizeCollection(h, "/stage", "pack", rows)).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeJudgeFinalizeCollection(h, \"/stage\", \"pack\", rows)).Err == nil")
	}
}

func Test_OutcomeJudgeScoresTest_JudgePreviewAndReportReadTheSameLetteredPack(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo/evals/outcome/tasks/demo/project"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch/demo-review/base/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch/demo-review/A/repo"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch/demo-runs"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/evals/outcome/tasks/demo/prompt.txt", " hello \r\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/evals/outcome/tasks/demo/rubric.md", "1. **One**\r\n2. **Two**"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/demo-runs/key.json", `{"candidates":{"1":"A"}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/repo/.scratch/demo-runs/measurements.json", `{"1":{"label":"A","variant":"trial"}}`); err != nil {
		t.Fatal(err)
	}
	prompt, err := outcomeJudgePreview(h, "/repo", []string{"--task", "demo", "--dry-run"})
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(prompt, "<request>\nhello\n</request>") && strings.Contains(prompt, "its 2 criterion scores")) {
		t.Fatal("assert failed: !(strings.Contains(prompt, \"<request>\\nhello\\n</request>\") && strings.Contains(prompt, \"its 2 criterion scores\"))")
	}
	if !strings.Contains(prompt, `{"A": {"scores": [0, 0], "notes": "..."}}`) {
		t.Fatal("assert failed: !strings.Contains(prompt, `{\"A\": {\"scores\": [0, 0], \"notes\": \"...\"}}`)")
	}
	input, err := jsonx.Parse("{\"reply\":\"```json{\\\"A\\\":{\\\"scores\\\":[1,2]}}```\",\"hits\":[],\"meta\":{\"pack\":\"p\",\"exit\":0},\"cost\":1,\"models\":[]}")
	if err != nil {
		t.Fatal(err)
	}
	output, err := outcomeJudgeSave(h, "/repo", "demo", "demo", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "z", B: input}, rt.Tuple2[string, jsonx.Value]{A: "a", B: input}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(output, "z: $1  scores parsed  outside 0\n") {
		t.Fatal("assert failed: !strings.HasPrefix(output, \"z: $1  scores parsed  outside 0\\n\")")
	}
	if !strings.Contains(output, "  3  3\nagreement: ") {
		t.Fatal("assert failed: !strings.Contains(output, \"  3  3\\nagreement: \")")
	}
	data, err := outcomeJudgeRead(h, "/repo/.scratch/demo-runs", "judges.json")
	if err != nil {
		t.Fatal(err)
	}
	v, ok := data.Get("assigned")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsInt(), new(1)) {
		t.Fatal("assert failed: !rt.Equal(v.AsInt(), new(1))")
	}
	v2, ok2 := data.Get("agreement")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	v3, ok3 := v2.Get("spearman_totals")
	if !ok3 {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
}
