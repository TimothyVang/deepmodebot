package dmb

import (
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func campaignTrialFixture(model, batch string, compress, image string) (ImpactTrial, error) {
	var cases rt.Map[string, jsonx.Value]
	lanes := []string{"feature", "review", "workflow", "bugfix", "ui"}
	var rows []jsonx.Value
	var assignments []jsonx.Value
	for i := range 30 {
		id := batch + "task-" + strconv.Itoa(i)
		task := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "lane", B: cockpitStr(lanes[i%5])}, rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "prompt", B: cockpitStr("request " + id)}, rt.Tuple2[string, jsonx.Value]{A: "oracle", B: cockpitStr("verify " + id)}})
		cases.Insert(id, cockpitStr(task.Encode()))
		for j := range 6 {
			var arm string
			if j < 3 {
				arm = "baseline"
			} else {
				arm = "candidate"
			}
			assignments = append(assignments, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "attempt", B: cockpitStr(strconv.Itoa(i) + "-" + strconv.Itoa(j))}, rt.Tuple2[string, jsonx.Value]{A: "arm", B: cockpitStr(arm)}, rt.Tuple2[string, jsonx.Value]{A: "task", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "trial", B: cockpitNum(1 + j%3)}}))
		}
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "baseline", B: cockpitStr("a")}
	var v string
	if compress == "" {
		v = "b"
	} else {
		v = "a"
	}
	refs := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, rt.Tuple2[string, jsonx.Value]{A: "candidate", B: cockpitStr(v)}})
	settings := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "model", B: cockpitStr(model)}, rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr("agent")}, rt.Tuple2[string, jsonx.Value]{A: "refs", B: refs}, rt.Tuple2[string, jsonx.Value]{A: "public_controls", B: jsonx.Bool(false)}})
	if !(compress == "") {
		settings = tourPut(settings, "compress_skill", cockpitStr(compress))
	}
	if !(image == "") {
		settings = tourPut(settings, "image", cockpitStr(image))
	}
	plan := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "settings", B: settings}, rt.Tuple2[string, jsonx.Value]{A: "assignments", B: tourRows(assignments)}})
	digest := reviewScoreDigest(plan)
	for _, job := range assignments {
		row := decisionFields(job)
		row.Insert("manifest", cockpitStr(digest))
		row.Insert("status", cockpitStr("passed"))
		row.Insert("models", outcomeModelList([]string{model}))
		row.Insert("contaminated", jsonx.Bool(false))
		row.Insert("oracle_passed", jsonx.Bool(true))
		row.Insert("exit", cockpitNum(0))
		row.Insert("wall_seconds", cockpitNum(2))
		var v3 int
		if boardDisplay(job, "arm", "") == "baseline" {
			v3 = 100
		} else {
			v3 = 75
		}
		row.Insert("tokens", cockpitNum(v3))
		rows = append(rows, rulesObj(row))
	}
	indexes, err := isumIndexes(plan, rows, digest)
	if err != nil {
		return ImpactTrial{}, err
	}
	frozen := ImpactFrozen{Relative: "", Folder: "", Digest: digest, Plan: plan, Cases: rulesObj(cases)}
	return ImpactTrial{
		Frozen:   frozen,
		Settings: settings,
		Model:    model,
		Cohort:   "paired",
		Rows:     rows,
		Notes:    rt.Map[string, jsonx.Value]{},
		Indexes:  indexes,
	}, nil
}

func campaignFixtureFail(trial *ImpactTrial, arm string, start, end int) {
	for task := start; task < end; task++ {
		end2 := task*6 + 6
		for index := task * 6; index < end2; index++ {
			if boardDisplay(trial.Rows[index], "arm", "") != arm {
				continue
			}
			row := tourPut(trial.Rows[index], "status", cockpitStr("failed"))
			trial.Rows[index] = tourPut(row, "oracle_passed", jsonx.Bool(false))
		}
	}
}

func Test_ImpactPromotionTests_CampaignFamilyCorrectionAndSkillSavingsRequirePairedVerifiedEvidence(t *testing.T) {
	schedule, err := jsonx.Parse(`{"models":["p/m"],"cycles":2,"family_size":4,"runs":[["pilot-c1-m0"],["pilot-c2-m0"]],"plan_only":false}`)
	if err != nil {
		t.Fatal(err)
	}
	_, alpha, err := campaignSchedule("pilot", schedule)
	if err != nil {
		t.Fatal(err)
	}
	if alpha != 0.00625 {
		t.Fatal("assert failed: alpha != 0.00625")
	}
	if rt.Try2(campaignSchedule("other", schedule)).Err == nil {
		t.Fatal("assert failed: rt.Try2(campaignSchedule(\"other\", schedule)).Err == nil")
	}
	if rt.Try2(campaignSchedule("pilot", tourPut(schedule, "family_size", cockpitNum(0)))).Err == nil {
		t.Fatal("assert failed: rt.Try2(campaignSchedule(\"pilot\", tourPut(schedule, \"family_size\", cockpitNum(0)))).Err == nil")
	}
	trial, err := campaignTrialFixture("p/m", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	saving, err := promotionDecision(trial, true, alpha)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(saving, "eligible") {
		t.Fatal("assert failed: !mcpBool(saving, \"eligible\")")
	}
	v, err := isumNumber(saving, "effect")
	if err != nil {
		t.Fatal(err)
	}
	if v != 0.25 {
		t.Fatal("assert failed: v != 0.25")
	}
	v2, err := promotionDecision(trial, false, alpha)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v2, "eligible") {
		t.Fatal("assert failed: mcpBool(v2, \"eligible\")")
	}
	for i := range 5 {
		trial.Rows[i*6] = tourPut(trial.Rows[i*6], "status", cockpitStr("failed"))
	}
	v3, err := promotionDecision(trial, true, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v3, "eligible") {
		t.Fatal("assert failed: mcpBool(v3, \"eligible\")")
	}
	v4, err := promotionDecision(trial, false, 0.05)
	if err != nil {
		t.Fatal(err)
	}
	if !mcpBool(v4, "eligible") {
		t.Fatal("assert failed: !mcpBool(v4, \"eligible\")")
	}
	v5, err := promotionDecision(trial, false, 0.025)
	if err != nil {
		t.Fatal(err)
	}
	if mcpBool(v5, "eligible") {
		t.Fatal("assert failed: mcpBool(v5, \"eligible\")")
	}
	trial.Rows[1] = trial.Rows[0]
	if rt.Try(promotionDecision(trial, false, alpha)).Err == nil {
		t.Fatal("assert failed: rt.Try(promotionDecision(trial, false, alpha)).Err == nil")
	}
}
