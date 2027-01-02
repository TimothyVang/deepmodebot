package dmb

import (
	"testing"
)

func Test_LearnReplay_TheStruggleSeenInTheMostChatsIsTestedFirst(t *testing.T) {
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
	if err := execute(db, "INSERT INTO turns VALUES(1,'a','omp','s','/r','1','p','r','b',1,'read'),(2,'b','omp','t','/r','2','p','r','b2',1,'read');\n            INSERT INTO cases VALUES(1,'once','','','open','',''),(2,'twice','','','open','','');\n            INSERT INTO evidence VALUES(1,1,'struggle','p'),(2,1,'struggle','p'),(2,2,'struggle','p');\n            INSERT INTO lessons(id,case_id,text,triggers,scope,state,created) VALUES(1,1,'x','[]','everywhere','checked',''),(2,2,'y','[]','everywhere','checked','')"); err != nil {
		t.Fatal(err)
	}
	v, err := learnText(db, "SELECT group_concat(id) FROM (SELECT l.id FROM lessons l ORDER BY "+learnWorstFirst+")", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v != "2,1" {
		t.Fatal("assert failed: v != \"2,1\"")
	}
	if err := execute(db, "UPDATE lessons SET always=1 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	v2, err := learnText(db, "SELECT group_concat(id) FROM (SELECT l.id FROM lessons l ORDER BY "+learnWorstFirst+")", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "1,2" {
		t.Fatal("assert failed: v2 != \"1,2\"")
	}
}

func Test_LearnReplay_ALessonGoesLiveOnlyWhenTheBlindComparisonFavoursIt(t *testing.T) {
	verdict := LearnBlind{Avoids: "A", Harms: "neither", Reason: ""}
	if !(learnReplayResult(verdict, "A") == "better" && learnReplayResult(verdict, "B") == "worse") {
		t.Fatal("assert failed: !(learnReplayResult(verdict, \"A\") == \"better\" && learnReplayResult(verdict, \"B\") == \"worse\")")
	}
	verdict.Harms = "A"
	if learnReplayResult(verdict, "A") != "worse" {
		t.Fatal("assert failed: learnReplayResult(verdict, \"A\") != \"worse\"")
	}
	verdict = LearnBlind{Avoids: "both", Harms: "neither", Reason: ""}
	if learnReplayResult(verdict, "B") != "same" {
		t.Fatal("assert failed: learnReplayResult(verdict, \"B\") != \"same\"")
	}
	if !(learnNextState("better", false, false) == "live" && learnNextState("same", false, false) == "hint") {
		t.Fatal("assert failed: !(learnNextState(\"better\", false, false) == \"live\" && learnNextState(\"same\", false, false) == \"hint\")")
	}
	if !(learnNextState("better", true, true) == "asks" && learnNextState("worse", true, false) == "rejected") {
		t.Fatal("assert failed: !(learnNextState(\"better\", true, true) == \"asks\" && learnNextState(\"worse\", true, false) == \"rejected\")")
	}
}
