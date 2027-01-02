package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LearnRepo_APullRequestWithoutFinishedGreenChecksIsNeverMerged(t *testing.T) {
	for _, item := range []rt.Tuple2[string, bool]{rt.Tuple2[string, bool]{A: "{}", B: false}, rt.Tuple2[string, bool]{A: "{\"statusCheckRollup\":[]}", B: false}, rt.Tuple2[string, bool]{A: `{"statusCheckRollup":[{"conclusion":"SUCCESS"},{"state":"SUCCESS"}]}`, B: true}, rt.Tuple2[string, bool]{A: `{"statusCheckRollup":[{"conclusion":"SKIPPED"},{"conclusion":"NEUTRAL"}]}`, B: false}, rt.Tuple2[string, bool]{A: `{"statusCheckRollup":[{"conclusion":"SKIPPED"},{"conclusion":"SUCCESS"}]}`, B: true}, rt.Tuple2[string, bool]{A: `{"statusCheckRollup":[{"conclusion":"SUCCESS"},{"conclusion":"","status":"IN_PROGRESS"}]}`, B: false}, rt.Tuple2[string, bool]{A: `{"statusCheckRollup":[{"conclusion":"FAILURE"}]}`, B: false}} {
		v, err := jsonx.Parse(item.A)
		if err != nil {
			t.Fatal(err)
		}
		if learnChecksGreen(v) != item.B {
			t.Fatal("assert failed: learnChecksGreen(v) != item.B")
		}
	}
}

func TestLearnLandRequiresExactUnvotedHead(t *testing.T) {
	view, err := jsonx.Parse(`{"headRefOid":"abc","baseRefName":"main","statusCheckRollup":[{"conclusion":"SUCCESS"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sent LearnSent
		want bool
	}{
		{LearnSent{Head: "abc"}, true},
		{LearnSent{Head: "other"}, false},
		{LearnSent{}, false},
		{LearnSent{Head: "abc", Voted: "abc"}, false},
	} {
		if got := learnMayLand(tc.sent, view); got != tc.want {
			t.Fatalf("head %q, voted %q: %v, want %v", tc.sent.Head, tc.sent.Voted, got, tc.want)
		}
	}
}

func Test_LearnRepo_PrivateWordsKeepALessonOutOfThePublicRepository(t *testing.T) {
	if !learnPublic("- Finish every part before you say done.") {
		t.Fatal("assert failed: !learnPublic(\"- Finish every part before you say done.\")")
	}
	for _, line := range []string{"- Open C:\\Users\\me", "- Write to me@example.com", "- See https://x.y", "- Look in ~/notes"} {
		if learnPublic(line) {
			t.Fatal("assert failed: learnPublic(line)")
		}
	}
	if !(learnSlugOf("https://github.com/a/b.git\n") == "a/b" && learnSlugOf("git@github.com:a/b") == "a/b") {
		t.Fatal("assert failed: !(learnSlugOf(\"https://github.com/a/b.git\\n\") == \"a/b\" && learnSlugOf(\"git@github.com:a/b\") == \"a/b\")")
	}
}

func Test_LearnRepo_ALessonThatRepeatsThePersonSWordsOrAccountNameIsNotPublic(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("HOME", "/home/maria")
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO turns VALUES(1,'k','omp','s','/','x','p','r','b',1,'read'); INSERT INTO cases VALUES(1,'t','s','c','open','','x'); INSERT INTO evidence VALUES(1,1,'struggle','I keep having to remind you'),(1,1,'fix','tests'),(1,1,'proof','retry export')"); err != nil {
		t.Fatal(err)
	}
	v, err := learnPersonal(h, db, "- When told \"I keep  having to remind YOU\", check first.")
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	v2, err := learnPersonal(h, db, "- Ask Maria before merging.")
	if err != nil {
		t.Fatal(err)
	}
	if !v2 {
		t.Fatal("assert failed: !v2")
	}
	two, err := learnPersonal(h, db, "- Show the retry export message.")
	if err != nil || !two {
		t.Fatalf("two-word evidence quote must not be published: %v, %v", two, err)
	}
	v3, err := learnPersonal(h, db, "- Run the tests before you say done.")
	if err != nil {
		t.Fatal(err)
	}
	if v3 {
		t.Fatal("assert failed: v3")
	}
}

func Test_LearnRepo_NothingIsSentWithoutARepositoryWithoutNewsOrTwiceInADay(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Process = sys.TestProcess()
	h.Env.Set("DEEPMODEBOT_HOME", "/h")
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, learnSchema); err != nil {
		t.Fatal(err)
	}
	if err := execute(db, "INSERT INTO cases VALUES(1,'t','s','c','open','','x'); INSERT INTO lessons(id,case_id,text,triggers,scope,state,always,created,live_at) VALUES(1,1,'Finish it.','[]','deepmode','live',1,'x','x')"); err != nil {
		t.Fatal(err)
	}
	v, err := learnPublish(h, db, LearnConfig{DailyCalls: new(uint64(60)), Finder: "anthropic/claude-opus-5-6", Challenger: "openai-codex/gpt-6.2-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if v != "" {
		t.Fatal("assert failed: v != \"\"")
	}
	if err := learnWrite(h, "sent.json", jsonx.Encode(LearnSent{Lines: []string{"- Finish it."}, At: "2000-01-01"})); err != nil {
		t.Fatal(err)
	}
	v2, err := learnPublish(h, db, LearnConfig{Repo: "/r", DailyCalls: new(uint64(60)), Finder: "anthropic/claude-opus-5-6", Challenger: "openai-codex/gpt-6.2-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "" {
		t.Fatal("assert failed: v2 != \"\"")
	}
	if err := learnWrite(h, "sent.json", jsonx.Encode(LearnSent{Lines: []string{}, At: learnNow(h)})); err != nil {
		t.Fatal(err)
	}
	v3, err := learnPublish(h, db, LearnConfig{Repo: "/r", DailyCalls: new(uint64(60)), Finder: "anthropic/claude-opus-5-6", Challenger: "openai-codex/gpt-6.2-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if v3 != "" {
		t.Fatal("assert failed: v3 != \"\"")
	}
}
