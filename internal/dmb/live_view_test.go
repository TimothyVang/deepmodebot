package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_LiveView_LiveViewKeepsPlanOrderStatusesAndNotesInTheSnapshotAndTheChangeEvent(t *testing.T) {
	app := LvView{Thread: "t", Now: 1000}
	if err := lvAct(&app, "plan", lvFixture(`{"goal":"Ship","steps":["Design",{"id":"build","title":"Build"}]}`)); err != nil {
		t.Fatal(err)
	}
	if err := lvAct(&app, "status", lvFixture(`{"id":"build","status":"blocked","note":"needs a key"}`)); err != nil {
		t.Fatal(err)
	}
	state := lvFixture(lvState(app))
	if boardDisplay(state, "goal", "") != "Ship" {
		t.Fatal("assert failed: boardDisplay(state, \"goal\", \"\") != \"Ship\"")
	}
	rows := rulesRows(state, "plan")
	if !(boardDisplay(rows[0], "id", "") == "s1" && boardDisplay(rows[0], "status", "") == "pending") {
		t.Fatal("assert failed: !(boardDisplay(rows[0], \"id\", \"\") == \"s1\" && boardDisplay(rows[0], \"status\", \"\") == \"pending\")")
	}
	if !(boardDisplay(rows[1], "status", "") == "blocked" && boardDisplay(rows[1], "note", "") == "needs a key") {
		t.Fatal("assert failed: !(boardDisplay(rows[1], \"status\", \"\") == \"blocked\" && boardDisplay(rows[1], \"note\", \"\") == \"needs a key\")")
	}
	change := rulesRows(lvFixture(app.Frames[1]), "delta")
	if !(boardDisplay(change[0], "path", "") == "/plan/1/status" && boardDisplay(change[1], "value", "") == "needs a key") {
		t.Fatal("assert failed: !(boardDisplay(change[0], \"path\", \"\") == \"/plan/1/status\" && boardDisplay(change[1], \"value\", \"\") == \"needs a key\")")
	}
	for _, bad := range []string{`{"id":"nope","status":"done"}`, `{"id":"s1","status":"finished"}`} {
		if rt.TryUnit(lvAct(&app, "status", lvFixture(bad))).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(lvAct(&app, \"status\", lvFixture(bad))).Err == nil")
		}
	}
	if rt.TryUnit(lvAct(&app, "plan", lvFixture(`{"steps":[{"id":"a","title":"x"},{"id":"a","title":"y"}]}`))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(lvAct(&app, \"plan\", lvFixture(`{\"steps\":[{\"id\":\"a\",\"title\":\"x\"},{\"id\":\"a\",\"title\":\"y\"}]}`))).Err == nil")
	}
	if len(app.Plan) != 2 {
		t.Fatal("assert failed: len(app.Plan) != 2")
	}
}

func Test_LiveView_LiveViewAnswersOnlyTheWaitingQuestionAndRecordsWhatThePersonSaid(t *testing.T) {
	app := LvView{Thread: "t", Now: 1000}
	id, err := lvAsk(&app, lvFixture(`{"question":"Ship it?","choices":["yes","no"],"timeout":5}`))
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(lvAsk(&app, lvFixture(`{"question":"Again?"}`))).Err == nil {
		t.Fatal("assert failed: rt.Try(lvAsk(&app, lvFixture(`{\"question\":\"Again?\"}`))).Err == nil")
	}
	frames := lvCatchUp(app, "r1")
	last := lvFixture(frames[len(frames)-1])
	if !(boardDisplay(last, "type", "") == "RUN_FINISHED" && strings.Contains(app.Finish, "1970-01-01T00:00:06")) {
		t.Fatal("assert failed: !(boardDisplay(last, \"type\", \"\") == \"RUN_FINISHED\" && strings.Contains(app.Finish, \"1970-01-01T00:00:06\"))")
	}
	if rt.TryUnit(lvResume(&app, lvFixture(`{"resume":[{"interruptId":"int_99","status":"resolved"}]}`))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(lvResume(&app, lvFixture(`{\"resume\":[{\"interruptId\":\"int_99\",\"status\":\"resolved\"}]}`))).Err == nil")
	}
	if app.Question == nil {
		t.Fatal("assert failed: app.Question == nil")
	}
	if err := lvResume(&app, lvFixture(`{"resume":[{"interruptId":"`+id+`","status":"resolved","payload":{"answer":"yes"}}]}`)); err != nil {
		t.Fatal(err)
	}
	v, _ := app.Answers.Get(id)
	if v != `{"status":"resolved","payload":{"answer":"yes"}}` {
		t.Fatal("assert failed: v != `{\"status\":\"resolved\",\"payload\":{\"answer\":\"yes\"}}`")
	}
	if !(app.Question == nil && app.Messages[0].Role == "user" && app.Messages[0].Content == "yes") {
		t.Fatal("assert failed: !(app.Question == nil && app.Messages[0].Role == \"user\" && app.Messages[0].Content == \"yes\")")
	}
	other, err := lvAsk(&app, lvFixture(`{"question":"Next?"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := lvAct(&app, "done", jsonx.Value{}); err != nil {
		t.Fatal(err)
	}
	v2, _ := app.Answers.Get(other)
	if !strings.Contains(v2, "cancelled") {
		t.Fatal("assert failed: !strings.Contains(v2, \"cancelled\")")
	}
}

func Test_LiveView_LiveViewShowsOnlyKnownVisualsAndInlineImagesAndNamesEveryClaim(t *testing.T) {
	app := LvView{Thread: "t"}
	for _, bad := range []string{`{"kind":"html","body":"<script>"}`, `{"kind":"image","src":"javascript:alert(1)"}`, `{"kind":"image","src":"data:image/png;base64,ab\"c"}`, `{"kind":"code","src":"data:image/png;base64,abcd"}`} {
		if rt.TryUnit(lvAct(&app, "visual", lvFixture(bad))).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(lvAct(&app, \"visual\", lvFixture(bad))).Err == nil")
		}
	}
	if rt.TryUnit(lvAct(&app, "proof", lvFixture(`{"kind":"code","body":"ok"}`))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(lvAct(&app, \"proof\", lvFixture(`{\"kind\":\"code\",\"body\":\"ok\"}`))).Err == nil")
	}
	if err := lvAct(&app, "visual", lvFixture(`{"kind":"image","src":"data:image/png;base64,abcd"}`)); err != nil {
		t.Fatal(err)
	}
	if err := lvAct(&app, "proof", lvFixture(`{"kind":"code","claim":"tests pass","cmd":"npm test","body":"12 passed"}`)); err != nil {
		t.Fatal(err)
	}
	frames := lvCatchUp(app, "r")
	proof := lvFixture(frames[4])
	if boardDisplay(proof, "activityType", "") != "deepmode.proof" {
		t.Fatal("assert failed: boardDisplay(proof, \"activityType\", \"\") != \"deepmode.proof\"")
	}
	v, _ := proof.Get("content")
	if boardDisplay(v, "claim", "") != "tests pass" {
		t.Fatal("assert failed: boardDisplay(v, \"claim\", \"\") != \"tests pass\"")
	}
}

func Test_LiveView_LiveViewLeavesTheFinishedStateAsSoonAsWorkStartsAgain(t *testing.T) {
	app := LvView{Thread: "t"}
	if err := lvAct(&app, "done", lvFixture(`{"text":"Shipped"}`)); err != nil {
		t.Fatal(err)
	}
	if !(app.Finished && strings.Contains(lvCatchUp(app, "r")[4], "deepmode.finished")) {
		t.Fatal("assert failed: !(app.Finished && strings.Contains(lvCatchUp(app, \"r\")[4], \"deepmode.finished\"))")
	}
	if err := lvAct(&app, "step", lvFixture(`{"phase":"start","name":"more"}`)); err != nil {
		t.Fatal(err)
	}
	if app.Finished {
		t.Fatal("assert failed: app.Finished")
	}
	if rt.TryUnit(lvAct(&app, "step", lvFixture(`{"phase":"finish","name":"other"}`))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(lvAct(&app, \"step\", lvFixture(`{\"phase\":\"finish\",\"name\":\"other\"}`))).Err == nil")
	}
}
