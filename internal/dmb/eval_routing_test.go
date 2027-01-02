package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_EvalRouting_RoutingAnswersNormalizePlaybooksAndRetainTheLastValidFlatObject(t *testing.T) {
	if routingRoute("`skill://deepmodebot/bug-fix.md`") != "bug-fix" {
		t.Fatal("assert failed: routingRoute(\"`skill://deepmodebot/bug-fix.md`\") != \"bug-fix\"")
	}
	if routingRoute(" **PR Review** ") != "pr-review" {
		t.Fatal("assert failed: routingRoute(\" **PR Review** \") != \"pr-review\"")
	}
	if !(routingSize("`m`") == "M" && routingSize("NONE") == "none") {
		t.Fatal("assert failed: !(routingSize(\"`m`\") == \"M\" && routingSize(\"NONE\") == \"none\")")
	}
	answer := routingAnswer(`Thinking...
{"route":"earlier"}
{"route":"PR Review"} {broken} {"size":"L"}`)
	if !(answer != nil && answer.Route == "pr-review" && answer.Size == "none") {
		t.Fatal("assert failed: !(answer != nil && answer.Route == \"pr-review\" && answer.Size == \"none\")")
	}
	if routingAnswer("{\"route\":42}") != nil {
		t.Fatal("assert failed: routingAnswer(\"{\\\"route\\\":42}\") != nil")
	}
}

func Test_EvalRouting_RoutingOMPEventsRetainTheLatestAssistantTextAndRoundAggregateCost(t *testing.T) {
	rows := []string{"not json", `{"type":"message_end","message":{"role":"assistant","provider":"fixture","model":"small","usage":{"cost":{"total":0.0100004}},"content":[{"type":"text","text":"old"}]}}`, `{"type":"message_end","message":{"role":"user","usage":{"cost":{"total":1}}}}`, `{"type":"message_end","message":{"role":"assistant","usage":{"cost":{"total":0.0200004}},"content":[{"type":"text","text":"a"},{"type":"thinking","text":"skip"},{"type":"text","text":"b"}]}}`}
	text, model, cost := routingOmpEvents(strings.Join(rows, "\n"))
	if !(text == "ab" && rt.Equal(model, new("fixture/small")) && cost == 0.030001) {
		t.Fatal("assert failed: !(text == \"ab\" && rt.Equal(model, new(\"fixture/small\")) && cost == 0.030001)")
	}
}

func Test_EvalRouting_RoutingPreviewFiltersBeforeSizeValidationAndRespectsCaseSpecificContext(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.WriteText("/skill", "  Skill text\n"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/cases", `{"context":"repo","cases":[{"id":"one","request":"check","route":"pr-review","size":"none"},{"id":"bad","size":"XL"},{"id":"two","request":"fix","route":"bug-fix","size":"S","context":"special"}]}`); err != nil {
		t.Fatal(err)
	}
	args := []string{"/skill", "--cases", "/cases", "--only", "two", "--only", "one", "--dry-run", "--predictions", "/missing", "--json"}
	found := routingOptions(args, "/repo")
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	v, err := routingRun(h, *found)
	if err != nil {
		t.Fatal(err)
	}
	report, err := jsonx.Parse(v)
	if err != nil {
		t.Fatal(err)
	}
	prompts := rulesRows(report, "prompts")
	if !(len(prompts) == 2 && boardDisplay(prompts[0], "id", "") == "one") {
		t.Fatal("assert failed: !(len(prompts) == 2 && boardDisplay(prompts[0], \"id\", \"\") == \"one\")")
	}
	if !strings.Contains(boardDisplay(prompts[0], "prompt", ""), `
Skill text
</skill>

Repo context: repo

Request: /deep check
`) {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(prompts[0], \"prompt\", \"\"), `\nSkill text\n</skill>\n\nRepo context: repo\n\nRequest: /deep check\n`)")
	}
	if !strings.Contains(boardDisplay(prompts[1], "prompt", ""), "Repo context: special") {
		t.Fatal("assert failed: !strings.Contains(boardDisplay(prompts[1], \"prompt\", \"\"), \"Repo context: special\")")
	}
	found.Only = []string{}
	if rt.Try(routingRun(h, *found)).Err == nil {
		t.Fatal("assert failed: rt.Try(routingRun(h, *found)).Err == nil")
	}
}

func Test_EvalRouting_RoutingReportsScoreNormalizedPredictionsSeparatelyAndRetainMissingAnswers(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Clock = sys.FixedClock()
	if err := h.Fs.WriteText("/skill", "abc"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/cases", `{"cases":[{"id":"one","route":"pr-review","size":"none"},{"id":"two","route":"bug-fix","size":"S"},{"id":"three","route":"contribute","size":"L"},{"id":"four","route":"bug-fix","size":"M"}]}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/pred", `{"one":"route: {\"route\":\"PR Review\"}","two":{"route":"bug-fix.md","size":"l"},"three":{"route":"other","size":"L"}}`); err != nil {
		t.Fatal(err)
	}
	opts := RoutingOptions{Skill: "/skill", Cases: "/cases", Predictions: new("/pred"), Out: new("/reports/results.json")}
	v, err := routingRun(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	if v != "route 2/4  size 2/4  both 1/4\n" {
		t.Fatal("assert failed: v != \"route 2/4  size 2/4  both 1/4\\n\"")
	}
	saved, err := h.Fs.ReadText("/reports/results.json")
	if err != nil {
		t.Fatal(err)
	}
	opts.JSON = true
	v2, err := routingRun(h, opts)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != saved {
		t.Fatal("assert failed: v2 != saved")
	}
	report, err := jsonx.Parse(saved)
	if err != nil {
		t.Fatal(err)
	}
	if boardDisplay(report, "skill_sha256", "") != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatal("assert failed: boardDisplay(report, \"skill_sha256\", \"\") != \"ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad\"")
	}
	results := rulesRows(report, "results")
	if len(results) != 4 {
		t.Fatal("assert failed: len(results) != 4")
	}
	v3, ok := results[3].Get("answer")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !v3.IsNull() {
		t.Fatal("assert failed: !v3.IsNull()")
	}
	if err := h.Fs.WriteText("/pred", "[]"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(routingRun(h, opts)).Err == nil {
		t.Fatal("assert failed: rt.Try(routingRun(h, opts)).Err == nil")
	}
}
