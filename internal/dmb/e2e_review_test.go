package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_E2eReview_E2eReviewTiesEveryObservationToTheRightBundleAndScreenshot(t *testing.T) {
	raw := `{"schema_version":1,"bundle_sha256":"snapshot","lens":"workflow","vision_available":true,"vote":"approve","steps":[{"id":"entry","verdict":"approve","findings":["Title visible"],"evidence_refs":["step:entry"]}],"images":[{"ref":"step:entry","finding":"Title visible"},{"ref":"frame:0","finding":"Page loaded"}],"limitations":["Sampled"]}`
	vote, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	panel := E2ePanel{Dir: "/bundle", Manifest: vote, Hash: "snapshot", Images: rulesRows(vote, "images")}
	if err := e2eValidateVote(vote, panel, "workflow"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(e2eValidateVote(vote, panel, "different")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(e2eValidateVote(vote, panel, \"different\")).Err == nil")
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "snapshot", B: "old"}, rt.Tuple2[string, string]{A: "true", B: "false"}, rt.Tuple2[string, string]{A: "Sampled", B: " "}, rt.Tuple2[string, string]{A: "frame:0", B: "step:entry"}, rt.Tuple2[string, string]{A: "frame:0", B: "frame:99"}, rt.Tuple2[string, string]{A: `"verdict":"approve"`, B: `"verdict":"revise"`}, rt.Tuple2[string, string]{A: "[\"step:entry\"]", B: "[\"frame:0\"]"}, rt.Tuple2[string, string]{A: "Page loaded", B: ""}} {
		changed, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(e2eValidateVote(changed, panel, "workflow")).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(e2eValidateVote(changed, panel, \"workflow\")).Err == nil")
		}
	}
	prompt, err := e2eReviewPrompt(panel, "workflow")
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(prompt, "image-000.png") && strings.Contains(prompt, "image-001.png")) {
		t.Fatal("assert failed: !(strings.Contains(prompt, \"image-000.png\") && strings.Contains(prompt, \"image-001.png\"))")
	}
}

func Test_E2eReview_E2eReviewDoesNotCountInvalidReviewersAndPreservesDissent(t *testing.T) {
	yes, err := jsonx.Parse(`{"state":"valid","vote":{"vote":"approve"}}`)
	if err != nil {
		t.Fatal(err)
	}
	no, err := jsonx.Parse(`{"state":"valid","vote":{"vote":"revise"}}`)
	if err != nil {
		t.Fatal(err)
	}
	var result rt.Map[string, jsonx.Value]
	e2eTally(&result, []jsonx.Value{yes, yes, jsonx.Value{}})
	if !(boardDisplay(rulesObj(result), "state", "") == "incomplete_panel" && result.Lookup("majority") == nil) {
		t.Fatal("assert failed: !(boardDisplay(rulesObj(result), \"state\", \"\") == \"incomplete_panel\" && result.Lookup(\"majority\") == nil)")
	}
	e2eTally(&result, []jsonx.Value{yes, no, yes})
	if !mcpBool(rulesObj(result), "accepted") {
		t.Fatal("assert failed: !mcpBool(rulesObj(result), \"accepted\")")
	}
	dissent := rulesRows(rulesObj(result), "minority_report")
	if !(len(dissent) == 1 && boardDisplay(dissent[0], "vote", "") == "revise") {
		t.Fatal("assert failed: !(len(dissent) == 1 && boardDisplay(dissent[0], \"vote\", \"\") == \"revise\")")
	}
	e2eTally(&result, []jsonx.Value{no, yes, no})
	if !(boardDisplay(rulesObj(result), "state", "") == "revise" && !mcpBool(rulesObj(result), "accepted")) {
		t.Fatal("assert failed: !(boardDisplay(rulesObj(result), \"state\", \"\") == \"revise\" && !mcpBool(rulesObj(result), \"accepted\"))")
	}
}

func Test_E2eReview_E2eReviewEnforcesImageCapsAndSeparateOutputDirectoriesOffline(t *testing.T) {
	png := brandEncodePng(1, 1, []byte{0, 0, 0, 0})
	if err := e2ePngSize(png); err != nil {
		t.Fatal(err)
	}
	large := brandEncodePng(6000, 6000, []byte{0, 0, 0, 0})
	if rt.TryUnit(e2ePngSize(large)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(e2ePngSize(large)).Err == nil")
	}
	if rt.TryUnit(e2ePngSize([]byte("file.png"))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(e2ePngSize([]byte(\"file.png\"))).Err == nil")
	}
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/bundle"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(e2eReview(h, "/bundle", "/bundle/sub", nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eReview(h, \"/bundle\", \"/bundle/sub\", nil)).Err == nil")
	}
	if rt.Try(e2eReview(h, "/bundle", "/bundle", nil)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eReview(h, \"/bundle\", \"/bundle\", nil)).Err == nil")
	}
	if rt.Try(e2eVoteFile(h, nil, "workflow")).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eVoteFile(h, nil, \"workflow\")).Err == nil")
	}
	failed, err := jsonx.Parse(`{"state":"failed"}`)
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(e2eImageInventory(h, "/bundle", failed)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eImageInventory(h, \"/bundle\", failed)).Err == nil")
	}
}

func Test_E2eReview_E2eReviewRechecksStepAndTimelineImageHashesBeforeUse(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/bundle"); err != nil {
		t.Fatal(err)
	}
	png := brandEncodePng(1, 1, []byte{0, 90, 100, 110})
	if err := h.Fs.WriteAtomic("/bundle/home.png", png); err != nil {
		t.Fatal(err)
	}
	image, err := e2eDescriptor(h, "/bundle", "home.png")
	if err != nil {
		t.Fatal(err)
	}
	step := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr("home")}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("passed")}, rt.Tuple2[string, jsonx.Value]{A: "screenshot", B: image}})
	frame := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "at_ms", B: cockpitNum(0)}, rt.Tuple2[string, jsonx.Value]{A: "image", B: image}})
	manifest := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr("passed")}, rt.Tuple2[string, jsonx.Value]{A: "sampling", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "coverage", B: cockpitStr("complete")}})}, rt.Tuple2[string, jsonx.Value]{A: "steps", B: tourRows([]jsonx.Value{step})}, rt.Tuple2[string, jsonx.Value]{A: "frames", B: tourRows([]jsonx.Value{frame})}})
	images, err := e2eImageInventory(h, "/bundle", manifest)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(images) == 2 && boardDisplay(images[0], "ref", "") == "step:home" && boardDisplay(images[1], "ref", "") == "frame:0") {
		t.Fatal("assert failed: !(len(images) == 2 && boardDisplay(images[0], \"ref\", \"\") == \"step:home\" && boardDisplay(images[1], \"ref\", \"\") == \"frame:0\")")
	}
	if err := h.Fs.WriteText("/bundle/home.png", "changed"); err != nil {
		t.Fatal(err)
	}
	result := rt.Try(e2eImageInventory(h, "/bundle", manifest))
	if result.Err == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	errValue := result.Err.(DbError)
	if errValue.Message != "image changed after bundle validation" {
		t.Fatal("assert failed: errValue.Message != \"image changed after bundle validation\"")
	}
}
