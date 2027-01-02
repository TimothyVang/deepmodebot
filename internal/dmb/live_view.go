package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LvMessage struct {
	ID      string
	Role    string
	Content string
}

type LvTask struct {
	ID     string
	Title  string
	Status string
	Note   string
}

type LvActivity struct {
	ID      string
	Kind    string
	Content string
}

type LvPhase struct {
	Name  string
	Start int
	End   int
}

type LvQuestion struct {
	ID      string
	Text    string
	Choices []string
	Expires int
}

type LvView struct {
	Thread     string
	Now        int
	Next       int
	Goal       string
	Plan       []LvTask
	Messages   []LvMessage
	Activities []LvActivity
	Timeline   []string
	Phases     []LvPhase
	Question   *LvQuestion
	Answers    rt.Map[string, string]
	Frames     []string
	Finish     string
	Finished   bool
	Stop       bool
}

const lvSuccess string = `{"type":"success"}`

func lvOptional(text string) string {
	if text == "" {
		return "null"
	}
	return jsonx.Encode(text)
}

func lvID(app *LvView, prefixValue string) string {
	app.Next++
	return prefixValue + "_" + strconv.Itoa(app.Next)
}

func lvEvent(now int, kind, fields string) string {
	return `{"type":"` + kind + "\"," + fields + ",\"timestamp\":" + strconv.Itoa(now) + "}"
}

func lvEmit(app *LvView, kind, fields string) {
	app.Frames = append(app.Frames, lvEvent(app.Now, kind, fields))
}

func lvState(app LvView) string {
	var rows []string
	for _, row := range app.Plan {
		rows = append(rows, "{\"id\":"+jsonx.Encode(row.ID)+",\"title\":"+jsonx.Encode(row.Title)+`,"status":"`+row.Status+`","note":`+lvOptional(row.Note)+"}")
	}
	return "{\"goal\":" + lvOptional(app.Goal) + ",\"plan\":[" + strings.Join(rows, ",") + "]}"
}

func lvActivity(row LvActivity) string {
	return "\"messageId\":" + jsonx.Encode(row.ID) + `,"activityType":"` + row.Kind + `","content":` + row.Content + ",\"replace\":true"
}

func lvInterrupt(question LvQuestion) string {
	var answer string
	if len(question.Choices) == 0 {
		answer = `{"type":"string"}`
	} else {
		answer = `{"type":"string","enum":` + jsonx.Encode(question.Choices) + "}"
	}
	expires := jsonx.Encode(traceIso(rt.Timestamp{Ns: int64(question.Expires) * 1000000}))
	return `{"type":"interrupt","interrupts":[{"id":` + jsonx.Encode(question.ID) + `,"reason":"input_required","message":` + jsonx.Encode(question.Text) + `,"responseSchema":{"type":"object","properties":{"answer":` + answer + `},"required":["answer"]},"expiresAt":` + expires + "}]}"
}

func lvRun(app LvView, run, outcome string) string {
	fields := "\"threadId\":" + jsonx.Encode(app.Thread) + ",\"runId\":" + jsonx.Encode(run)
	if outcome == "" {
		return lvEvent(app.Now, "RUN_STARTED", fields)
	}
	return lvEvent(app.Now, "RUN_FINISHED", fields+",\"outcome\":"+outcome)
}

// A page that connects late receives the whole session as snapshots.
func lvCatchUp(app LvView, run string) []string {
	var messages []string
	for _, row := range app.Messages {
		messages = append(messages, "{\"id\":"+jsonx.Encode(row.ID)+`,"role":"`+row.Role+`","content":`+jsonx.Encode(row.Content)+"}")
	}
	var phases []string
	for _, row2 := range app.Phases {
		var end string
		if row2.End == 0 {
			end = ""
		} else {
			end = ",\"end\":" + strconv.Itoa(row2.End)
		}
		phases = append(phases, "{\"name\":"+jsonx.Encode(row2.Name)+",\"start\":"+strconv.Itoa(row2.Start)+end+"}")
	}
	out := []string{lvRun(app, run, ""), lvEvent(app.Now, "MESSAGES_SNAPSHOT", "\"messages\":["+strings.Join(messages, ",")+"]"), lvEvent(app.Now, "STATE_SNAPSHOT", "\"snapshot\":"+lvState(app))}
	for _, row3 := range app.Activities {
		out = append(out, lvEvent(app.Now, "ACTIVITY_SNAPSHOT", lvActivity(row3)))
	}
	out = append(out, lvEvent(app.Now, "CUSTOM", `"name":"deepmode.timeline","value":`+jsonx.Encode(app.Timeline)))
	if !(len(phases) == 0) {
		out = append(out, lvEvent(app.Now, "CUSTOM", `"name":"deepmode.steps","value":[`+strings.Join(phases, ",")+"]"))
	}
	if app.Finished {
		out = append(out, lvEvent(app.Now, "CUSTOM", `"name":"deepmode.finished","value":true`))
	}
	if app.Question != nil {
		out = append(out, lvRun(app, run, lvInterrupt(*app.Question)))
	}
	return out
}

func lvSay(app *LvView, text string) {
	id := lvID(app, "msg")
	app.Messages = append(app.Messages, LvMessage{ID: id, Role: "assistant", Content: text})
	app.Timeline = append(app.Timeline, id)
	key := `"messageId":"` + id + "\""
	lvEmit(app, "TEXT_MESSAGE_START", key+`,"role":"assistant"`)
	lvEmit(app, "TEXT_MESSAGE_CONTENT", key+",\"delta\":"+jsonx.Encode(text))
	lvEmit(app, "TEXT_MESSAGE_END", key)
}

func lvStatusKnown(status string) bool {
	return ciIn([]string{"pending", "active", "done", "blocked"}, status)
}

func lvPlan(app *LvView, body jsonx.Value) error {
	rows := rulesRows(body, "steps")
	if len(rows) == 0 {
		return UsageError{Message: "a plan needs at least one step"}
	}
	var plan []LvTask
	for i := range len(rows) {
		found := rows[i].AsString()
		if found == nil {
			found = new(boardDisplay(rows[i], "title", ""))
		}
		title := *found
		if rt.Trim(title) == "" {
			return UsageError{Message: "plan step " + strconv.Itoa(i+1) + " has no title"}
		}
		status := boardDisplay(rows[i], "status", "pending")
		if !lvStatusKnown(status) {
			return UsageError{Message: "status must be pending, active, done or blocked"}
		}
		id := boardDisplay(rows[i], "id", "s"+strconv.Itoa(i+1))
		for _, prior := range plan {
			if prior.ID == id {
				return UsageError{Message: "two plan steps share the id \"" + id + "\""}
			}
		}
		plan = append(plan, LvTask{ID: id, Title: firstChars(title, 300), Status: status, Note: firstChars(boardDisplay(rows[i], "note", ""), 500)})
	}
	goal := boardDisplay(body, "goal", "")
	if !(goal == "") {
		app.Goal = firstChars(goal, 500)
	}
	app.Plan = plan
	lvEmit(app, "STATE_SNAPSHOT", "\"snapshot\":"+lvState(*app))
	return nil
}

func lvStatus(app *LvView, body jsonx.Value) error {
	id := boardDisplay(body, "id", "")
	status := boardDisplay(body, "status", "")
	if !lvStatusKnown(status) {
		return UsageError{Message: "status must be pending, active, done or blocked"}
	}
	for i := range len(app.Plan) {
		if app.Plan[i].ID != id {
			continue
		}
		note := firstChars(boardDisplay(body, "note", ""), 500)
		if !(note == "") {
			app.Plan[i].Note = note
		}
		app.Plan[i].Status = status
		shown := lvOptional(app.Plan[i].Note)
		lvEmit(app, "STATE_DELTA", `"delta":[{"op":"replace","path":"/plan/`+strconv.Itoa(i)+`/status","value":"`+status+`"},{"op":"replace","path":"/plan/`+strconv.Itoa(i)+`/note","value":`+shown+"}]")
		return nil
	}
	return UsageError{Message: "no plan step \"" + id + "\""}
}

func lvPhase(app *LvView, body jsonx.Value) error {
	name := firstChars(rt.Trim(boardDisplay(body, "name", "")), 200)
	phase := boardDisplay(body, "phase", "")
	if name == "" || !ciIn([]string{"start", "finish"}, phase) {
		return UsageError{Message: "step needs start or finish, and a name"}
	}
	if phase == "start" {
		app.Phases = append(app.Phases, LvPhase{Name: name, Start: app.Now})
		lvEmit(app, "STEP_STARTED", "\"stepName\":"+jsonx.Encode(name))
		return nil
	}
	i := len(app.Phases)
	for i > 0 {
		i--
		if app.Phases[i].Name != name || app.Phases[i].End != 0 {
			continue
		}
		app.Phases[i].End = app.Now
		lvEmit(app, "STEP_FINISHED", "\"stepName\":"+jsonx.Encode(name))
		return nil
	}
	return UsageError{Message: "no running step \"" + name + "\""}
}

func lvImage(src string) bool {
	for _, kind := range []string{"png", "jpeg", "webp", "gif", "svg+xml"} {
		prefixValue := "data:image/" + kind + ";base64,"
		if !strings.HasPrefix(src, prefixValue) || len(src) == len(prefixValue) {
			continue
		}
		data := []byte(src)
		for _, b := range data[len(prefixValue):len(data)] {
			if !(b >= 48 && b <= 57 || b >= 65 && b <= 90 || b >= 97 && b <= 122 || b == 43 || b == 47 || b == 61) {
				return false
			}
		}
		return true
	}
	return false
}

func lvVisual(app *LvView, body jsonx.Value, proof bool) error {
	kind := boardDisplay(body, "kind", "")
	if !ciIn([]string{"mermaid", "table", "markdown", "code", "image"}, kind) {
		return UsageError{Message: "a visual is mermaid, table, markdown, code or image"}
	}
	src := boardDisplay(body, "src", "")
	if kind == "image" && !lvImage(src) {
		return UsageError{Message: "the image must be PNG, JPEG, WebP, GIF or SVG"}
	}
	if kind != "image" && !(src == "") {
		return UsageError{Message: "only an image has a source"}
	}
	claim := boardDisplay(body, "claim", "")
	if proof && rt.Trim(claim) == "" {
		return UsageError{Message: "proof needs a claim"}
	}
	var text string
	if kind == "image" {
		text = "null"
	} else {
		text = jsonx.Encode(boardDisplay(body, "body", ""))
	}
	at := jsonx.Encode(traceIso(rt.Timestamp{Ns: int64(app.Now) * 1000000}))
	content := `{"kind":"` + kind + `","title":` + lvOptional(firstChars(boardDisplay(body, "title", ""), 200)) + ",\"body\":" + text + ",\"src\":" + lvOptional(src) + ",\"claim\":" + lvOptional(claim) + ",\"cmd\":" + lvOptional(boardDisplay(body, "cmd", "")) + ",\"at\":" + at + "}"
	v2 := lvID(app, "act")
	var v string
	if proof {
		v = "deepmode.proof"
	} else {
		v = "deepmode.visual"
	}
	row := LvActivity{ID: v2, Kind: v, Content: content}
	app.Timeline = append(app.Timeline, row.ID)
	lvEmit(app, "ACTIVITY_SNAPSHOT", lvActivity(row))
	app.Activities = append(app.Activities, row)
	return nil
}

func lvAsk(app *LvView, body jsonx.Value) (string, error) {
	text := rt.Trim(boardDisplay(body, "question", ""))
	if text == "" {
		return "", UsageError{Message: "ask needs a question"}
	}
	if app.Question != nil {
		return "", UsageError{Message: "a question is already waiting for an answer"}
	}
	var choices []string
	for _, row := range rulesRows(body, "choices") {
		choice := rt.Or(row.AsString(), "")
		if !(choice == "") && len(choices) < 8 {
			choices = append(choices, choice)
		}
	}
	v, _ := body.Get("timeout")
	seconds := rt.Or(relayDemoInteger(v), 900)
	question := LvQuestion{ID: lvID(app, "int"), Text: text, Choices: choices, Expires: app.Now + min(seconds, 86400)*1000}
	app.Finish = lvInterrupt(question)
	id := question.ID
	app.Question = new(question)
	return id, nil
}

func lvCancel(app *LvView, reason string) {
	if app.Question == nil {
		return
	}
	app.Answers.Insert(app.Question.ID, `{"status":"cancelled","reason":"`+reason+"\"}")
	app.Question = nil
}

func lvResume(app *LvView, input jsonx.Value) error {
	rows := rulesRows(input, "resume")
	if app.Question == nil {
		return nil
	}
	if len(rows) == 0 {
		return nil
	}
	for _, row := range rows {
		if boardDisplay(row, "interruptId", "") != app.Question.ID {
			continue
		}
		if boardDisplay(row, "status", "") != "resolved" {
			lvCancel(app, "skipped")
			return nil
		}
		payload, _ := row.Get("payload")
		answer := firstChars(boardDisplay(payload, "answer", ""), 4000)
		id := "you_" + app.Question.ID
		app.Messages = append(app.Messages, LvMessage{ID: id, Role: "user", Content: answer})
		app.Timeline = append(app.Timeline, id)
		app.Answers.Insert(app.Question.ID, `{"status":"resolved","payload":{"answer":`+jsonx.Encode(answer)+"}}")
		app.Question = nil
		return nil
	}
	return UsageError{Message: "the answer does not match the waiting question"}
}

func lvAct(app *LvView, name string, body jsonx.Value) error {
	if app.Finished && name != "done" && name != "stop" {
		app.Finished = false
		lvEmit(app, "CUSTOM", `"name":"deepmode.finished","value":false`)
	}
	switch name {
	case "say":
		text := rt.Trim(boardDisplay(body, "text", ""))
		if text == "" {
			return UsageError{Message: "say needs text"}
		}
		lvSay(app, text)
	case "plan":
		if err := lvPlan(app, body); err != nil {
			return err
		}
	case "status":
		if err := lvStatus(app, body); err != nil {
			return err
		}
	case "step":
		if err := lvPhase(app, body); err != nil {
			return err
		}
	case "visual":
		if err := lvVisual(app, body, false); err != nil {
			return err
		}
	case "proof":
		if err := lvVisual(app, body, true); err != nil {
			return err
		}
	case "done":
		text2 := rt.Trim(boardDisplay(body, "text", ""))
		if !(text2 == "") {
			lvSay(app, text2)
		}
		lvCancel(app, "finished")
		app.Finished = true
		app.Finish = lvSuccess
	case "stop":
		lvCancel(app, "stopped")
		app.Finish = lvSuccess
		app.Stop = true
	default:
		return UsageError{Message: "unknown action \"" + name + "\""}
	}
	return nil
}

func lvFixture(raw string) jsonx.Value {
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}
