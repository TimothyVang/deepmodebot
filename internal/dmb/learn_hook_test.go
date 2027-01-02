package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LearnHook_FittingLessonsArePickedByPhraseBestFirstAndNeverTwice(t *testing.T) {
	cards := LearnCards{Lessons: []LearnCard{LearnCard{ID: 1, Text: "a", Triggers: []string{"finish"}, Scope: "everywhere", Written: false}, LearnCard{ID: 2, Text: "b", Triggers: []string{"finish", "merge it"}, Scope: "everywhere", Written: true}, LearnCard{ID: 3, Text: "c", Triggers: []string{"finish"}, Scope: "deepmode", Written: false}, LearnCard{ID: 4, Text: "d", Triggers: []string{"blue whale"}, Scope: "everywhere", Written: false}}}
	hits := learnPick(cards, "Please FINISH and merge it", false, []string{}, false)
	if !(len(hits) == 2 && hits[0].ID == 2 && hits[1].ID == 1) {
		t.Fatal("assert failed: !(len(hits) == 2 && hits[0].ID == 2 && hits[1].ID == 1)")
	}
	if len(learnPick(cards, "finish", true, []string{"1"}, true)) != 1 {
		t.Fatal("assert failed: len(learnPick(cards, \"finish\", true, []string{\"1\"}, true)) != 1")
	}
	if len(learnPick(cards, "hello", true, []string{}, false)) != 0 {
		t.Fatal("assert failed: len(learnPick(cards, \"hello\", true, []string{}, false)) != 0")
	}
	if !(learnWrong("no, that lesson is wrong") && !learnWrong("the build is wrong")) {
		t.Fatal("assert failed: !(learnWrong(\"no, that lesson is wrong\") && !learnWrong(\"the build is wrong\"))")
	}
}

func Test_LearnHook_ThePromptHookStaysSilentWhenOffInALearnerChatAndWithoutAUsableStore(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Clock = sys.FixedClock()
	h.Env.Set("DEEPMODEBOT_HOME", "/h")
	if learnPrompt(h, "omp", "s", "/r", "finish it") != "" {
		t.Fatal("assert failed: learnPrompt(h, \"omp\", \"s\", \"/r\", \"finish it\") != \"\"")
	}
	v, _ := h.Fs.Exists(learnFile(h, "inbox"))
	if v {
		t.Fatal("assert failed: v")
	}
	if err := h.Fs.MakeDirAll(learnDir(h)); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(learnFile(h, "config.json"), "{\"on\":true}"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(learnFile(h, "cards.json"), "{broken"); err != nil {
		t.Fatal(err)
	}
	if learnPrompt(h, "omp", "s", "/r", "finish it") != "" {
		t.Fatal("assert failed: learnPrompt(h, \"omp\", \"s\", \"/r\", \"finish it\") != \"\"")
	}
	v2, err := h.Fs.List(learnFile(h, "inbox"))
	if err != nil {
		t.Fatal(err)
	}
	if len(v2) != 1 {
		t.Fatal("assert failed: len(v2) != 1")
	}
	if err := h.Fs.WriteText(learnFile(h, "cards.json"), `{"lessons":[{"id":7,"text":"Do all of it.","triggers":["finish"],"scope":"everywhere","written":false}]}`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(learnPrompt(h, "omp", "s", "/r", "finish it"), "- [7] Do all of it.") {
		t.Fatal("assert failed: !strings.Contains(learnPrompt(h, \"omp\", \"s\", \"/r\", \"finish it\"), \"- [7] Do all of it.\")")
	}
	if learnPrompt(h, "omp", "s", "/r", "finish it") != "" {
		t.Fatal("assert failed: learnPrompt(h, \"omp\", \"s\", \"/r\", \"finish it\") != \"\"")
	}
	h.Env.Set(learnChildEnvValue, "1")
	if learnPrompt(h, "omp", "t", "/r", "finish it") != "" {
		t.Fatal("assert failed: learnPrompt(h, \"omp\", \"t\", \"/r\", \"finish it\") != \"\"")
	}
}
