package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OutcomeRunParityJudgesTests_OutcomeJudgesRejectMalformedRepliesIdentifyTheInvalidRowAndKeepIneligibleRawScores(t *testing.T) {
	reply := "notes\n```json\n{\"A\": {\"scores\": [2, 1, 0], \"notes\": \"ok\"}}\n```\n"
	v, err := outcomeJudgeParse(reply, []string{"A"}, 3)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := v.Get("A")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if boardRenderScore(v2, "total") != 3 {
		t.Fatal("assert failed: boardRenderScore(v2, \"total\") != 3")
	}
	for _, bad := range []string{"no block", "```json{\"A\":{\"scores\":[2,1]},}```", "```json{\"A\":{\"scores\":[2,\"two\",1]}}```", "```json{\"A\":{\"scores\":[2,1.5,1]}}```", "```json{\"B\":{\"scores\":[2,1,1]}}```"} {
		result := rt.Try(outcomeJudgeParse(bad, []string{"A"}, 3))
		if result.Err == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		errValue := result.Err.(UsageError)
		if errValue.Message == "" {
			t.Fatal("assert failed: (errValue.Message == \"\")")
		}
	}
	result := rt.Try(outcomeJudgeParse("```json{\"A\":{\"scores\":[2,3,0]}}```", []string{"A"}, 3))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	row := result.Err.(UsageError)
	if !strings.Contains(row.Message, "[2,3,0]") {
		t.Fatal("assert failed: !strings.Contains(row.Message, \"[2,3,0]\")")
	}
	scores, err := jsonx.Parse(`{"A":{"scores":[2],"total":2}}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []string{`{"hits":["outside"],"meta":{"pack":"pack","exit":0}}`, `{"hits":[],"meta":{"pack":"pack","exit":1}}`} {
		v3, err := jsonx.Parse(input)
		if err != nil {
			t.Fatal(err)
		}
		verdict, err := outcomeJudgeVerdict(tourPut(v3, "scores", scores))
		if err != nil {
			t.Fatal(err)
		}
		v4, ok2 := verdict.Get("scores")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		if !v4.IsNull() {
			t.Fatal("assert failed: !v4.IsNull()")
		}
		v5, ok3 := verdict.Get("raw_scores")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		if !(rt.Equal(v5, scores) && !mcpBool(verdict, "eligible")) {
			t.Fatal("assert failed: !(rt.Equal(v5, scores) && !mcpBool(verdict, \"eligible\"))")
		}
	}
}

func Test_OutcomeRunParityJudgesTests_OutcomeCollectionRecomputesApprovalsAndCountsFailedAndAbsentAttemptsInTheAssignedTotal(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/stage"); err != nil {
		t.Fatal(err)
	}
	key, err := jsonx.Parse(`{"candidates":{"1":{},"2":{},"3":{},"4":{},"5":{},"6":{},"7":{}}}`)
	if err != nil {
		t.Fatal(err)
	}
	valid, err := jsonx.Parse(`{"execution_approved":true,"contaminated":false,"outside_paths":[],"process_finished":true,"exit":0,"hidden":{"approved":true},"specs_after":{"valid":true,"pass":1,"fail":0}}`)
	if err != nil {
		t.Fatal(err)
	}
	dirty := tourPut(valid, "outside_paths", modelList([]string{"read: outside"}))
	path := "/stage/measurements.json"
	if rt.Try(outcomeJudgeFinalizeCollection(h, "/stage", "pack", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "2", B: valid}, rt.Tuple2[string, jsonx.Value]{A: "2", B: dirty}})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeJudgeFinalizeCollection(h, \"/stage\", \"pack\", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: \"2\", B: valid}, rt.Tuple2[string, jsonx.Value]{A: \"2\", B: dirty}})).Err == nil")
	}
	if fileExists(h, path) {
		t.Fatal("assert failed: fileExists(h, path)")
	}
	text, err := outcomeJudgeFinalizeCollection(h, "/stage", "pack", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "2", B: valid}, rt.Tuple2[string, jsonx.Value]{A: "10", B: dirty}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "CONTAMINATED") {
		t.Fatal("assert failed: !strings.Contains(text, \"CONTAMINATED\")")
	}
	saved, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(saved)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := outcomeJudgePairs(v, true)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(rows) == 2 && rows[0].A == "2" && rows[1].A == "10") {
		t.Fatal("assert failed: !(len(rows) == 2 && rows[0].A == \"2\" && rows[1].A == \"10\")")
	}
	if !(mcpBool(rows[0].B, "execution_approved") && !mcpBool(rows[1].B, "execution_approved")) {
		t.Fatal("assert failed: !(mcpBool(rows[0].B, \"execution_approved\") && !mcpBool(rows[1].B, \"execution_approved\"))")
	}
	if rt.Try(outcomeJudgeFinalizeCollection(h, "/stage", "pack", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "2", B: dirty}})).Err == nil {
		t.Fatal("assert failed: rt.Try(outcomeJudgeFinalizeCollection(h, \"/stage\", \"pack\", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: \"2\", B: dirty}})).Err == nil")
	}
	v2, err := h.Fs.ReadText(path)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != saved {
		t.Fatal("assert failed: v2 != saved")
	}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "1", B: valid}
	v3, err := jsonx.Parse("{\"approved\":false}")
	if err != nil {
		t.Fatal(err)
	}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "2", B: tourPut(valid, "hidden", v3)}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "3", B: tourPut(valid, "contaminated", jsonx.Bool(true))}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "4", B: tourPut(valid, "process_finished", jsonx.Bool(false))}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "5", B: tourPut(valid, "exit", cockpitNum(1))}
	v5, err := jsonx.Parse("{\"valid\":false}")
	if err != nil {
		t.Fatal(err)
	}
	attemptsValue := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v4, v6, v7, v8, v9, rt.Tuple2[string, jsonx.Value]{A: "6", B: tourPut(valid, "specs_after", v5)}, rt.Tuple2[string, jsonx.Value]{A: "extra", B: valid}})
	assigned, approved, err := outcomeJudgeCounts(key, attemptsValue)
	if err != nil {
		t.Fatal(err)
	}
	if !(assigned == 7 && approved == 1) {
		t.Fatal("assert failed: !(assigned == 7 && approved == 1)")
	}
}

func Test_OutcomeRunParityJudgesTests_OutcomeJudgeReparseKeepsExistingReplyBytesAndExtractsRawCallsInModelOrder(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	runs := "/repo/.scratch/fixture-runs"
	if err := h.Fs.MakeDirAll(runs); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, runs, "judge-models.json", `["z","a"]`); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"judge-1", "judge-2"} {
		if err := freezeWrite(h, runs, dir+"/meta.json", `{"pack":"fixture","exit":0}`); err != nil {
			t.Fatal(err)
		}
		if err := freezeWrite(h, runs, dir+"/events.jsonl", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"\u001c transcript\r\nreply\rmore \u001f"},{"type":"toolCall","name":"read","arguments":{"path":"repo/source"}}]}}`); err != nil {
			t.Fatal(err)
		}
	}
	original := " saved\r\nreply\r "
	if err := h.Fs.WriteText(runs+"/judge-1/reply.md", original); err != nil {
		t.Fatal(err)
	}
	batch, err := outcomeLoadJudgeObservations(h, "/repo", "fixture", true)
	if err != nil {
		t.Fatal(err)
	}
	if !(batch[0].A == "z" && batch[1].A == "a") {
		t.Fatal("assert failed: !(batch[0].A == \"z\" && batch[1].A == \"a\")")
	}
	if !(batch[0].B.Reply == "saved\nreply" && batch[1].B.Reply == "transcript\nreply\nmore") {
		t.Fatal("assert failed: !(batch[0].B.Reply == \"saved\\nreply\" && batch[1].B.Reply == \"transcript\\nreply\\nmore\")")
	}
	if orderedJSON(tourRows(batch[0].B.Calls)) != `[{"args":{"path":"repo/source"},"name":"read"}]` {
		t.Fatal("assert failed: orderedJSON(tourRows(batch[0].B.Calls)) != `[{\"args\":{\"path\":\"repo/source\"},\"name\":\"read\"}]`")
	}
	v, err := h.Fs.ReadText(runs + "/judge-1/reply.md")
	if err != nil {
		t.Fatal(err)
	}
	if v != original {
		t.Fatal("assert failed: v != original")
	}
	v2, err := h.Fs.ReadText(runs + "/judge-2/reply.md")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != workflowLocalText("transcript\nreply\nmore\n") {
		t.Fatal("assert failed: v2 != workflowLocalText(\"transcript\\nreply\\nmore\\n\")")
	}
	v3, err := outcomeJudgeInputs(h, "/repo", []string{"fixture"})
	if err != nil {
		t.Fatal(err)
	}
	v4, err := outcomeJudgeInputs(h, "/repo", []string{"fixture", "--reparse"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v3, v4) {
		t.Fatal("assert failed: !rt.Equal(v3, v4)")
	}
}

func Test_OutcomeRunParityJudgesTests_OutcomeJudgePreviewExcludesNonCandidatesAndRecordsTheDisplayedRubricCount(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	task := "/repo/evals/outcome/tasks/kitty"
	if err := h.Fs.MakeDirAll(task + "/project"); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, task, "prompt.txt", "  Fix the feature.  "); err != nil {
		t.Fatal(err)
	}
	if err := freezeWrite(h, task, "rubric.md", "  1. **Correctness**\n2. **Maintenance**\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/repo/.scratch/kitty-preview-runs"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"B/repo", "A/repo", "base/repo", "notes"} {
		if err := h.Fs.MakeDirAll("/repo/.scratch/kitty-preview-review/" + name); err != nil {
			t.Fatal(err)
		}
	}
	preview, err := outcomeJudgePreview(h, "/repo", []string{"--task", "kitty", "--run-id", "preview"})
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(preview, "per developer: A, B.") && strings.Contains(preview, "its 2 criterion scores")) {
		t.Fatal("assert failed: !(strings.Contains(preview, \"per developer: A, B.\") && strings.Contains(preview, \"its 2 criterion scores\"))")
	}
	if !strings.Contains(preview, `"A": {"scores": [0, 0]`) {
		t.Fatal("assert failed: !strings.Contains(preview, `\"A\": {\"scores\": [0, 0]`)")
	}
	v, err := freezeRead(h, "/repo/.scratch/kitty-preview-runs/judge-prompt.txt", false)
	if err != nil {
		t.Fatal(err)
	}
	if v != preview {
		t.Fatal("assert failed: v != preview")
	}
}

func Test_OutcomeRunParityJudgesTests_OutcomeJudgeFinalizationPreservesSavedEvidenceAndReparsesRecordedRepliesWithFreshCallAudits(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	{
		h := h.Clone()
		h.Fs = sys.NewMemFs()
		task := "/repo/evals/outcome/tasks/fixture"
		runs := "/repo/.scratch/fixture-runs"
		if err := h.Fs.MakeDirAll(task + "/project"); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.MakeDirAll(runs); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.MakeDirAll("/repo/.scratch/fixture-review/A/repo"); err != nil {
			t.Fatal(err)
		}
		if err := h.Fs.MakeDirAll("/repo/.scratch/fixture-review/notes"); err != nil {
			t.Fatal(err)
		}
		if err := freezeWrite(h, task, "rubric.md", "  1. **Correctness**\n"); err != nil {
			t.Fatal(err)
		}
		if err := freezeWrite(h, runs, "measurements.json", `{"1":{"label":"A","variant":"plain","contaminated":false,"process_finished":true,"exit":0,"hidden":{"approved":true},"specs_after":{"pass":1,"fail":0,"valid":true}}}`); err != nil {
			t.Fatal(err)
		}
		if err := freezeWrite(h, runs, "key.json", `{"candidates":{"1":{},"2":{}}}`); err != nil {
			t.Fatal(err)
		}
		first, err := jsonx.Parse("{\"hits\":[],\"meta\":{\"exit\":0,\"pack\":\"fixture\"},\"cost\":0,\"models\":[],\"reply\":\"```json\\n{\\\"A\\\":{\\\"scores\\\":[2],\\\"notes\\\":\\\"first\\\"}}\\n```\"}")
		if err != nil {
			t.Fatal(err)
		}
		second := tourPut(first, "reply", cockpitStr("```json\n{\"A\":{\"scores\":[1],\"notes\":\"second\"}}\n```"))
		text, err := outcomeJudgeSave(h, "/repo", "fixture", "fixture", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "z", B: first}, rt.Tuple2[string, jsonx.Value]{A: "a", B: second}})
		if err != nil {
			t.Fatal(err)
		}
		saved, err := h.Fs.ReadText(runs + "/judges.json")
		if err != nil {
			t.Fatal(err)
		}
		record, err := jsonx.Parse(saved)
		if err != nil {
			t.Fatal(err)
		}
		v, ok := record.Get("judges")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		pairs, err := outcomeJudgePairs(v, true)
		if err != nil {
			t.Fatal(err)
		}
		if !(pairs[0].A == "z" && pairs[1].A == "a") {
			t.Fatal("assert failed: !(pairs[0].A == \"z\" && pairs[1].A == \"a\")")
		}
		if !(boardRenderScore(record, "assigned") == 2 && boardRenderScore(record, "execution_approved") == 1) {
			t.Fatal("assert failed: !(boardRenderScore(record, \"assigned\") == 2 && boardRenderScore(record, \"execution_approved\") == 1)")
		}
		v2, ok2 := record.Get("agreement")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		v3, ok3 := v2.Get("mean_abs_total_diff")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v3.AsFloat(), new(float64(1.0))) {
			t.Fatal("assert failed: !rt.Equal(v3.AsFloat(), new(float64(1.0)))")
		}
		v4, err := outcomeJudgeReport(h, "/repo", []string{"fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if v4 != text {
			t.Fatal("assert failed: v4 != text")
		}
		v5, err := jsonx.Parse("{\"exit\":0}")
		if err != nil {
			t.Fatal(err)
		}
		bad := tourPut(second, "meta", v5)
		if rt.Try(outcomeJudgeSave(h, "/repo", "fixture", "fixture", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "z", B: first}, rt.Tuple2[string, jsonx.Value]{A: "a", B: bad}})).Err == nil {
			t.Fatal("assert failed: rt.Try(outcomeJudgeSave(h, \"/repo\", \"fixture\", \"fixture\", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: \"z\", B: first}, rt.Tuple2[string, jsonx.Value]{A: \"a\", B: bad}})).Err == nil")
		}
		v6, err := h.Fs.ReadText(runs + "/judges.json")
		if err != nil {
			t.Fatal(err)
		}
		if v6 != saved {
			t.Fatal("assert failed: v6 != saved")
		}
		missing := tourPut(second, "reply", cockpitStr("no score fence"))
		if _, err := outcomeJudgeSave(h, "/repo", "fixture", "fixture", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "z", B: first}, rt.Tuple2[string, jsonx.Value]{A: "a", B: missing}}); err != nil {
			t.Fatal(err)
		}
		rejected, err := outcomeJudgeRead(h, runs, "judges.json")
		if err != nil {
			t.Fatal(err)
		}
		if rejected.Lookup("agreement") != nil {
			t.Fatal("assert failed: rejected.Lookup(\"agreement\") != nil")
		}
		v7, ok4 := rejected.Get("judges")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		row, ok5 := v7.Get("a")
		if !ok5 {
			t.Fatal(rt.NotFound{})
		}
		if !(!mcpBool(row, "eligible") && strings.Contains(boardDisplay(row, "parse_error", ""), "no fenced json block")) {
			t.Fatal("assert failed: !(!mcpBool(row, \"eligible\") && strings.Contains(boardDisplay(row, \"parse_error\", \"\"), \"no fenced json block\"))")
		}
		dirty := tourPut(second, "hits", modelList([]string{"outside"}))
		if _, err := outcomeJudgeSave(h, "/repo", "fixture", "fixture", []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "z", B: first}, rt.Tuple2[string, jsonx.Value]{A: "a", B: dirty}}); err != nil {
			t.Fatal(err)
		}
		v8, err := outcomeJudgeRead(h, runs, "judges.json")
		if err != nil {
			t.Fatal(err)
		}
		v9, ok6 := v8.Get("judges")
		if !ok6 {
			t.Fatal(rt.NotFound{})
		}
		invalid, ok7 := v9.Get("a")
		if !ok7 {
			t.Fatal(rt.NotFound{})
		}
		if !mcpBool(invalid, "contaminated") {
			t.Fatal("assert failed: !mcpBool(invalid, \"contaminated\")")
		}
		v10, ok8 := invalid.Get("scores")
		if !ok8 {
			t.Fatal(rt.NotFound{})
		}
		if !v10.IsNull() {
			t.Fatal("assert failed: !v10.IsNull()")
		}
		v11, ok9 := invalid.Get("raw_scores")
		if !ok9 {
			t.Fatal(rt.NotFound{})
		}
		v12, ok10 := v11.Get("A")
		if !ok10 {
			t.Fatal(rt.NotFound{})
		}
		if boardRenderScore(v12, "total") != 1 {
			t.Fatal("assert failed: boardRenderScore(v12, \"total\") != 1")
		}
		if err := freezeWrite(h, runs, "judge-models.json", `["z","a"]`); err != nil {
			t.Fatal(err)
		}
		for _, item := range []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "1", B: first}, rt.Tuple2[string, jsonx.Value]{A: "2", B: second}} {
			if err := freezeWrite(h, runs, "judge-"+item.A+"/meta.json", `{"pack":"/repo/.scratch/private-`+item.A+`","exit":0}`); err != nil {
				t.Fatal(err)
			}
			if err := h.Fs.WriteText(runs+"/judge-"+item.A+"/reply.md", rt.Replace(boardDisplay(item.B, "reply", ""), "\n", "\r\n")); err != nil {
				t.Fatal(err)
			}
			var extra string
			if item.A == "2" {
				extra = `,{"type":"toolCall","name":"read","arguments":{"path":"../peer.txt"}}`
			} else {
				extra = ""
			}
			if err := freezeWrite(h, runs, "judge-"+item.A+"/events.jsonl", `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"not the saved reply"}`+extra+"]}}"); err != nil {
				t.Fatal(err)
			}
		}
		original, err := h.Fs.ReadText(runs + "/judge-2/reply.md")
		if err != nil {
			t.Fatal(err)
		}
		output, err := outcomeJudgeReparse(h, "/repo", []string{"--task", "fixture"})
		if err != nil {
			t.Fatal(err)
		}
		v13, err := outcomeJudgeRead(h, runs, "judges.json")
		if err != nil {
			t.Fatal(err)
		}
		v14, ok11 := v13.Get("judges")
		if !ok11 {
			t.Fatal(rt.NotFound{})
		}
		audited, ok12 := v14.Get("a")
		if !ok12 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(cockpitStrings(audited, "outside_paths"), []string{"main read: ../peer.txt"}) {
			t.Fatal("assert failed: !rt.Equal(cockpitStrings(audited, \"outside_paths\"), []string{\"main read: ../peer.txt\"})")
		}
		v15, ok13 := audited.Get("raw_scores")
		if !ok13 {
			t.Fatal(rt.NotFound{})
		}
		v16, ok14 := v15.Get("A")
		if !ok14 {
			t.Fatal(rt.NotFound{})
		}
		if boardRenderScore(v16, "total") != 1 {
			t.Fatal("assert failed: boardRenderScore(v16, \"total\") != 1")
		}
		v17, ok15 := audited.Get("scores")
		if !ok15 {
			t.Fatal(rt.NotFound{})
		}
		if !v17.IsNull() {
			t.Fatal("assert failed: !v17.IsNull()")
		}
		v18, err := h.Fs.ReadText(runs + "/judge-2/reply.md")
		if err != nil {
			t.Fatal(err)
		}
		if !(v18 == original && strings.Contains(output, "main read: ../peer.txt")) {
			t.Fatal("assert failed: !(v18 == original && strings.Contains(output, \"main read: ../peer.txt\"))")
		}
	}
}

func Test_OutcomeRunParityJudgesTests_OutcomeSavedJudgeReportRetainsModelAndAgreementFieldOrder(t *testing.T) {
	h := &Host{}
	h.Host = sys.Live()
	{
		h := h.Clone()
		h.Fs = sys.NewMemFs()
		runs := "/repo/.scratch/fixture-runs"
		if err := h.Fs.MakeDirAll(runs); err != nil {
			t.Fatal(err)
		}
		if err := freezeWrite(h, runs, "measurements.json", `{"1":{"label":"A","variant":"plain"}}`); err != nil {
			t.Fatal(err)
		}
		if err := freezeWrite(h, runs, "judges.json", `{"letters":["A"],"judges":{"z":{"outside_paths":[]},"a":{"outside_paths":["outside"]}},"agreement":{"spearman":1,"exact":0.5}}`); err != nil {
			t.Fatal(err)
		}
		text, err := outcomeJudgeReport(h, "/repo", []string{"fixture"})
		if err != nil {
			t.Fatal(err)
		}
		if !(strings.HasPrefix(text, "z:") && strings.HasPrefix(rt.Split(text, "\n")[1], "a:")) {
			t.Fatal("assert failed: !(strings.HasPrefix(text, \"z:\") && strings.HasPrefix(rt.Split(text, \"\\n\")[1], \"a:\"))")
		}
		if !strings.Contains(text, "agreement: {'spearman': 1, 'exact': 0.5}") {
			t.Fatal("assert failed: !strings.Contains(text, \"agreement: {'spearman': 1, 'exact': 0.5}\")")
		}
		judges, err := jsonx.Parse(`[["z",{"outside_paths":[]}],["a",{"outside_paths":["outside"]}]]`)
		if err != nil {
			t.Fatal(err)
		}
		agreement, err := jsonx.Parse(`[["spearman",1],["exact",0.5]]`)
		if err != nil {
			t.Fatal(err)
		}
		v, err := outcomeJudgeRead(h, runs, "measurements.json")
		if err != nil {
			t.Fatal(err)
		}
		v3 := []string{"A"}
		v2, err := outcomeJudgePairs(judges, false)
		if err != nil {
			t.Fatal(err)
		}
		v4, err := outcomeJudgePairs(agreement, false)
		if err != nil {
			t.Fatal(err)
		}
		report := OutcomeJudgeReport{Measurements: v, Letters: v3, Judges: v2, Agreement: new(v4)}
		v5, err := outcomeJudgeRender(report)
		if err != nil {
			t.Fatal(err)
		}
		if v5 != text {
			t.Fatal("assert failed: v5 != text")
		}
		if rt.Try(outcomeJudgeReport(h, "/repo", []string{"../fixture"})).Err == nil {
			t.Fatal("assert failed: rt.Try(outcomeJudgeReport(h, \"/repo\", []string{\"../fixture\"})).Err == nil")
		}
	}
}
