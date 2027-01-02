package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_LearnApply_ALessonThatDoesNotHelpIsTurnedOffAndOneThatHelpsIsNewOrWasAllowedStays(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Env.Set("HOME", "/home")
	h.Env.Set("DEEPMODEBOT_HOME", "/home/.deepmodebot")
	if err := h.Fs.MakeDirAll("/home/.omp/agent"); err != nil {
		t.Fatal(err)
	}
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
	old := learnAgo(h, learnTrialHours+48)
	live := learnAgo(h, learnTrialHours+24)
	young := learnAgo(h, learnTrialHours-24)
	for n := 1; n < 21; n++ {
		var at string
		if n <= 10 {
			at = old
		} else {
			at = learnAgo(h, 1)
		}
		if err := executeBound(db, "INSERT INTO turns VALUES(?1,?1,'omp',?1,'/r',?2,'p','r',?1,1,'read')", []Param{ParamInteger{int64(n)}, ParamText{at}}); err != nil {
			t.Fatal(err)
		}
	}
	for caseValue := 1; caseValue < 6; caseValue++ {
		if err := executeBound(db, "INSERT INTO cases VALUES(?1,'t','s','c','open','','x')", []Param{ParamInteger{int64(caseValue)}}); err != nil {
			t.Fatal(err)
		}
		v3 := "INSERT INTO lessons(id,case_id,text,triggers,scope,state,reason,created,live_at) VALUES(?1,?1,'Lesson '||?1,'[]','everywhere',CASE ?1 WHEN 5 THEN 'hint' ELSE 'live' END,CASE ?1 WHEN 3 THEN '" + learnAllowed + "' ELSE '' END,'x',?2)"
		v2 := ParamInteger{int64(caseValue)}
		var v string
		if caseValue == 4 {
			v = young
		} else {
			v = live
		}
		if err := executeBound(db, v3, []Param{v2, ParamText{v}}); err != nil {
			t.Fatal(err)
		}
		if err := executeBound(db, "INSERT INTO evidence SELECT ?1,id,'struggle','q' FROM turns WHERE id<=CASE ?1 WHEN 2 THEN 6 ELSE 3 END OR id BETWEEN 11 AND 13", []Param{ParamInteger{int64(caseValue)}}); err != nil {
			t.Fatal(err)
		}
	}
	use, err := learnUse(db, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !(use.Before == 6 && use.BeforeAll == 10 && use.Since == 3 && use.SinceAll == 10) {
		t.Fatal("assert failed: !(use.Before == 6 && use.BeforeAll == 10 && use.Since == 3 && use.SinceAll == 10)")
	}
	v, err := learnRetire(h, db)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(v, []string{"1. Lesson 1", "5. Lesson 5"}) {
		t.Fatal("assert failed: !rt.Equal(v, []string{\"1. Lesson 1\", \"5. Lesson 5\"})")
	}
	v2, err := learnText(db, "SELECT reason FROM lessons WHERE id=1", []Param{})
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "did not help: in 3 of 10 chats before, in 3 of 10 since" {
		t.Fatal("assert failed: v2 != \"did not help: in 3 of 10 chats before, in 3 of 10 since\"")
	}
	rules, err := h.Fs.ReadText(learnUserRules(h))
	if err != nil {
		t.Fatal(err)
	}
	if !(!strings.Contains(rules, "Lesson 1") && strings.Contains(rules, "Lesson 2") && strings.Contains(rules, "Lesson 3") && strings.Contains(rules, "Lesson 4")) {
		t.Fatal("assert failed: !(!strings.Contains(rules, \"Lesson 1\") && strings.Contains(rules, \"Lesson 2\") && strings.Contains(rules, \"Lesson 3\") && strings.Contains(rules, \"Lesson 4\"))")
	}
	v3, err := h.Fs.ReadText(learnFile(h, "cards.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(v3, "Lesson 5") {
		t.Fatal("assert failed: strings.Contains(v3, \"Lesson 5\")")
	}
	v4, err := learnAllow(h, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !v4 {
		t.Fatal("assert failed: !v4")
	}
	v5, err := learnRetire(h, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(v5) != 0 {
		t.Fatal("assert failed: len(v5) != 0")
	}
	if err := executeBound(db, "UPDATE lessons SET live_at=?1 WHERE id=1", []Param{ParamText{live}}); err != nil {
		t.Fatal(err)
	}
	v6, err := learnRetire(h, db)
	if err != nil {
		t.Fatal(err)
	}
	if len(v6) != 0 {
		t.Fatal("assert failed: len(v6) != 0")
	}
}

func Test_LearnApply_AChatThatWasOpenBeforeTheLessonDoesNotCountAgainstIt(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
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
	if err := execute(db, "INSERT INTO turns VALUES(1,'a','omp','s','/r','2026-01-01','p','r','b',1,'read'),(2,'b','omp','s','/r','2026-01-05','p','r','b',1,'read'),(3,'c','omp','t','/r','2026-01-06','p','r','b',1,'new');\n            INSERT INTO cases VALUES(1,'t','s','c','open','','x'); INSERT INTO evidence VALUES(1,2,'struggle','q');\n            INSERT INTO lessons(id,case_id,text,triggers,scope,state,created,live_at) VALUES(1,1,'x','[]','everywhere','live','x','2026-01-03')"); err != nil {
		t.Fatal(err)
	}
	use, err := learnUse(db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !(use.Before == 1 && use.BeforeAll == 1 && use.Since == 0 && use.SinceAll == 0) {
		t.Fatal("assert failed: !(use.Before == 1 && use.BeforeAll == 1 && use.Since == 0 && use.SinceAll == 0)")
	}
}

func Test_LearnApply_TheLessonsBlockIsAddedReplacedAndRemovedWithoutTouchingOtherText(t *testing.T) {
	old := "# Mine\n\nkeep\n"
	one := rt.Or(learnBlockInto(old, []string{"- a"}), "")
	if !(strings.HasPrefix(one, `# Mine

keep

`+learnBegin+"\n") && strings.HasSuffix(one, "- a\n"+learnEnd+"\n")) {
		t.Fatal("assert failed: !(strings.HasPrefix(one, `# Mine\n\nkeep\n\n` + learnBegin + \"\\n\") && strings.HasSuffix(one, \"- a\\n\" + learnEnd + \"\\n\"))")
	}
	two := rt.Or(learnBlockInto(one+"after\n", []string{"- b"}), "")
	if !(!strings.Contains(two, "- a\n") && strings.Contains(two, "- b\n") && strings.HasSuffix(two, learnEnd+"\nafter\n")) {
		t.Fatal("assert failed: !(!strings.Contains(two, \"- a\\n\") && strings.Contains(two, \"- b\\n\") && strings.HasSuffix(two, learnEnd + \"\\nafter\\n\"))")
	}
	if !rt.Equal(learnBlockInto(one, []string{}), new(old)) {
		t.Fatal("assert failed: !rt.Equal(learnBlockInto(one, []string{}), new(old))")
	}
	if learnBlockInto("x\n"+learnBegin+"\n- a\n", []string{"- b"}) != nil {
		t.Fatal("assert failed: learnBlockInto(\"x\\n\" + learnBegin + \"\\n- a\\n\", []string{\"- b\"}) != nil")
	}
}

func Test_LearnApply_TurningALessonOffRemovesItFromTheRuleFileAtOnce(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	h.Clock = sys.FixedClock()
	h.Env.Set("HOME", "/home")
	h.Env.Set("DEEPMODEBOT_HOME", "/home/.deepmodebot")
	if err := h.Fs.MakeDirAll("/home/.omp/agent"); err != nil {
		t.Fatal(err)
	}
	rules := learnUserRules(h)
	if err := h.Fs.WriteText(rules, "mine\n"); err != nil {
		t.Fatal(err)
	}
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
	if err := execute(db, "INSERT INTO cases VALUES(1,'t','s','c','open','','x'); INSERT INTO lessons(id,case_id,text,triggers,scope,state,created,live_at) VALUES(1,1,'Finish it.','[]','everywhere','live','x','x'),(2,1,'Hint only.','[]','everywhere','hint','x','x')"); err != nil {
		t.Fatal(err)
	}
	v, err := learnApply(h, db)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	text, err := h.Fs.ReadText(rules)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(text, "- Finish it.") && !strings.Contains(text, "Hint only")) {
		t.Fatal("assert failed: !(strings.Contains(text, \"- Finish it.\") && !strings.Contains(text, \"Hint only\"))")
	}
	v2, err := h.Fs.ReadText(learnFile(h, "cards.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v2, "Hint only") {
		t.Fatal("assert failed: !strings.Contains(v2, \"Hint only\")")
	}
	v3, err := learnDrop(h, db, 1, "test")
	if err != nil {
		t.Fatal(err)
	}
	if !v3 {
		t.Fatal("assert failed: !v3")
	}
	v4, err := h.Fs.ReadText(rules)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "mine\n" {
		t.Fatal("assert failed: v4 != \"mine\\n\"")
	}
	v5, err := learnAllow(h, db, 1)
	if err != nil {
		t.Fatal(err)
	}
	if !v5 {
		t.Fatal("assert failed: !v5")
	}
	v6, err := h.Fs.ReadText(rules)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v6, "- Finish it.") {
		t.Fatal("assert failed: !strings.Contains(v6, \"- Finish it.\")")
	}
	v7, err := learnAllow(h, db, 2)
	if err != nil {
		t.Fatal(err)
	}
	if v7 {
		t.Fatal("assert failed: v7")
	}
}
