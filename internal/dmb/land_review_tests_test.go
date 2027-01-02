package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// A reviewer that gives the findings in the file `says` and keeps each task it was asked.
type LandPretendReader struct {
	h     *Host
	world LandWorld
}

func (l LandPretendReader) Read(_ WorkJob, _, task string) (LandAnswer, error) {
	h := l.h
	if err := landTCount(h, l.world, "asked"); err != nil {
		return LandAnswer{}, err
	}
	if err := landTPut(h, l.world.Base, "task", task); err != nil {
		return LandAnswer{}, err
	}
	return LandAnswer{Model: "a/b", Findings: landTGet(h, l.world.Base, "says")}, nil
}

func landTLook(h *Host, world LandWorld, trunk, says string) (LandDecision, error) {
	if err := landTPut(h, world.Base, "says", says); err != nil {
		return LandDecision{}, err
	}
	head, err := landGit(h, world.Main, []string{"rev-parse", "HEAD"})
	if err != nil {
		return LandDecision{}, err
	}
	{
		h := h.Clone()
		h.LandReader = LandPretendReader{h: h, world: world}
		v, err := landReview(h, world.Main, jobNew("one", "One", 10, []string{}, []string{}), head, trunk)
		if err != nil {
			return LandDecision{}, err
		}
		return v, nil
	}
}

func landTSaid(answer string) string {
	return rt.Or(landVerdict(answer), "no verdict")
}

func Test_LandReviewTests_AChangeIsReviewedOnceAndTheNextReviewKnowsTheLastFindings(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	trunk, err := landGit(h, world.Main, []string{"rev-parse", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := landTRun(h, world.Main, []string{"checkout", "-q", "-b", "job/one"}); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Main, "work", "the work\n"); err != nil {
		t.Fatal(err)
	}
	if err := landTCommit(h, world.Main); err != nil {
		t.Fatal(err)
	}
	first, err := landTLook(h, world, trunk, "work:1 is wrong")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.Refusal, "work:1 is wrong") {
		t.Fatal("assert failed: !strings.Contains(first.Refusal, \"work:1 is wrong\")")
	}
	if !strings.Contains(first.News, "a/b: work:1 is wrong") {
		t.Fatal("assert failed: !strings.Contains(first.News, \"a/b: work:1 is wrong\")")
	}
	task := landTGet(h, world.Base, "task")
	if !strings.Contains(task, "+the work") {
		t.Fatal("assert failed: !strings.Contains(task, \"+the work\")")
	}
	if strings.Contains(task, "earlier review") {
		t.Fatal("assert failed: strings.Contains(task, \"earlier review\")")
	}
	same, err := landTLook(h, world, trunk, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(same.Refusal, "work:1 is wrong") {
		t.Fatal("assert failed: !strings.Contains(same.Refusal, \"work:1 is wrong\")")
	}
	if same.News != "" {
		t.Fatal("assert failed: same.News != \"\"")
	}
	if _, err := landTRun(h, world.Main, []string{"commit", "-q", "--allow-empty", "-m", "It is right, because of this."}); err != nil {
		t.Fatal(err)
	}
	v, err := landTLook(h, world, trunk, "")
	if err != nil {
		t.Fatal(err)
	}
	if v.Refusal != "" {
		t.Fatal("assert failed: v.Refusal != \"\"")
	}
	again := landTGet(h, world.Base, "task")
	if !strings.Contains(again, "work:1 is wrong") {
		t.Fatal("assert failed: !strings.Contains(again, \"work:1 is wrong\")")
	}
	if !strings.Contains(again, "because of this") {
		t.Fatal("assert failed: !strings.Contains(again, \"because of this\")")
	}
	if _, err := landTRun(h, world.Main, []string{"checkout", "-q", "main"}); err != nil {
		t.Fatal(err)
	}
	if err := landTPut(h, world.Main, "other", "other\n"); err != nil {
		t.Fatal(err)
	}
	if err := landTCommit(h, world.Main); err != nil {
		t.Fatal(err)
	}
	newer, err := landGit(h, world.Main, []string{"rev-parse", "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := landTRun(h, world.Main, []string{"checkout", "-q", "job/one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := landTRun(h, world.Main, []string{"merge", "-q", "--no-edit", "main"}); err != nil {
		t.Fatal(err)
	}
	v2, err := landTLook(h, world, newer, "again")
	if err != nil {
		t.Fatal(err)
	}
	if v2.Refusal != "" {
		t.Fatal("assert failed: v2.Refusal != \"\"")
	}
	if landTGet(h, world.Base, "asked") != ".." {
		t.Fatal("assert failed: landTGet(h, world.Base, \"asked\") != \"..\"")
	}
}

func Test_LandReviewTests_OnlyAClearLastLineIsAVerdict(t *testing.T) {
	if landTSaid("Looks fine.\n\n**VERDICT: PASS**\n") != "" {
		t.Fatal("assert failed: landTSaid(\"Looks fine.\\n\\n**VERDICT: PASS**\\n\") != \"\"")
	}
	if landTSaid("VERDICT: PASS") != "" {
		t.Fatal("assert failed: landTSaid(\"VERDICT: PASS\") != \"\"")
	}
	if landTSaid("- a.rs:3 divides by zero\nVERDICT: CHANGES") != "- a.rs:3 divides by zero" {
		t.Fatal("assert failed: landTSaid(\"- a.rs:3 divides by zero\\nVERDICT: CHANGES\") != \"- a.rs:3 divides by zero\"")
	}
	unclear := []string{"", "usage limit reached", "VERDICT: CHANGES", "VERDICT: PASS\nor maybe not", "I would say VERDICT: PASS"}
	for _, answer := range unclear {
		if landTSaid(answer) != "no verdict" {
			t.Fatal("assert failed: landTSaid(answer) != \"no verdict\"")
		}
	}
}

func Test_LandReviewTests_MergingWithoutAReviewHasToBeSaid(t *testing.T) {
	if rt.Try(landOptions([]string{"--watch"})).Err == nil {
		t.Fatal("assert failed: rt.Try(landOptions([]string{\"--watch\"})).Err == nil")
	}
	if rt.Try(landOptions([]string{"--no-review", "--reviewer", "someone"})).Err == nil {
		t.Fatal("assert failed: rt.Try(landOptions([]string{\"--no-review\", \"--reviewer\", \"someone\"})).Err == nil")
	}
	if rt.Try(landOptions([]string{"--no-review", "--review-model", "a/b"})).Err == nil {
		t.Fatal("assert failed: rt.Try(landOptions([]string{\"--no-review\", \"--review-model\", \"a/b\"})).Err == nil")
	}
	if rt.Try(landOptions([]string{"--review-model", "b"})).Err == nil {
		t.Fatal("assert failed: rt.Try(landOptions([]string{\"--review-model\", \"b\"})).Err == nil")
	}
	v, err := landOptions([]string{"--review-model", "a/b", "--reviewer", "someone"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Models) != 1 {
		t.Fatal("assert failed: len(v.Models) != 1")
	}
	v2, err := landOptions([]string{"--no-review"})
	if err != nil {
		t.Fatal(err)
	}
	if len(v2.Reviewers) != 0 {
		t.Fatal("assert failed: len(v2.Reviewers) != 0")
	}
	options, err := landOptions([]string{"--reviewer", "bot=@bot review", "--reviewer", "other"})
	if err != nil {
		t.Fatal(err)
	}
	if len(options.Reviewers) != 2 {
		t.Fatal("assert failed: len(options.Reviewers) != 2")
	}
	if options.Reviewers[0].Login != "bot" {
		t.Fatal("assert failed: options.Reviewers[0].Login != \"bot\"")
	}
	if rt.Or(options.Reviewers[0].Ask, "") != "@bot review" {
		t.Fatal("assert failed: rt.Or(options.Reviewers[0].Ask, \"\") != \"@bot review\"")
	}
	if options.Reviewers[1].Login != "other" {
		t.Fatal("assert failed: options.Reviewers[1].Login != \"other\"")
	}
	if options.Reviewers[1].Ask != nil {
		t.Fatal("assert failed: options.Reviewers[1].Ask != nil")
	}
}

func Test_LandReviewTests_AProjectThatNamesNoChecksIsToldAtOnce(t *testing.T) {
	h := &Host{}
	h.Tasks = rt.PoolTasks()
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	h.Stdio = sys.CaptureStdio()
	world, err := landTWorld(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		landTEnd(h, world)
	}()
	told := ""
	if _, err := landCheckCommand(h, nil, world.Main); err != nil {
		switch failure := err.(type) {
		case DbError:
			told = failure.Message
			sys.NewCommand("none")
		}
	}
	if !strings.Contains(told, "--check") {
		t.Fatal("assert failed: !strings.Contains(told, \"--check\")")
	}
	if rt.Try(landCheckCommand(h, new("true"), world.Main)).Err != nil {
		t.Fatal("assert failed: rt.Try(landCheckCommand(h, new(\"true\"), world.Main)).Err != nil")
	}
}
