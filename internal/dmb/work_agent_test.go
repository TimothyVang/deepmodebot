package dmb

import (
	"strconv"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_WorkAgent_ADearerWorkerComesOnlyAfterAFailureOrWhenTheCheapOneCannotWork(t *testing.T) {
	if !(workerChoose(3, 0, []int{}) == 0 && workerChoose(3, 1, []int{}) == 1 && workerChoose(3, 9, []int{}) == 2) {
		t.Fatal("assert failed: !(workerChoose(3, 0, []int{}) == 0 && workerChoose(3, 1, []int{}) == 1 && workerChoose(3, 9, []int{}) == 2)")
	}
	if !(workerChoose(3, 0, []int{0}) == 1 && workerChoose(3, 1, []int{0}) == 2 && workerChoose(3, 9, []int{2}) == 1) {
		t.Fatal("assert failed: !(workerChoose(3, 0, []int{0}) == 1 && workerChoose(3, 1, []int{0}) == 2 && workerChoose(3, 9, []int{2}) == 1)")
	}
	if workerChoose(3, 4, []int{0, 1, 2}) != 0 {
		t.Fatal("assert failed: workerChoose(3, 4, []int{0, 1, 2}) != 0")
	}
}

func Test_WorkAgent_AModelNameCannotSmuggleInACommand(t *testing.T) {
	for _, name := range []string{"", "sonnet", "a/b & del", "a/b\"", "-a/b", "a/$(b)"} {
		if rt.Try(workerModel(name)).Err == nil {
			t.Fatal("assert failed: rt.Try(workerModel(name)).Err == nil")
		}
	}
	if rt.Try(workerModel("openrouter/vendor/model-1.5@route:high")).Err != nil {
		t.Fatal("assert failed: rt.Try(workerModel(\"openrouter/vendor/model-1.5@route:high\")).Err != nil")
	}
}

func Test_WorkAgent_WhatATryUsedIsAddedUpOverAllItsSessions(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/s/inner"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteAtomic("/s/a.jsonl", []byte(`{"message":{"usage":{"input":1,"cacheRead":20,"cacheWrite":300,"output":4000}}}
noise "usage"
{"message":{}}
`)); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteAtomic("/s/inner/b.jsonl", []byte(`{"message":{"usage":{"output":5}}}`)); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteAtomic("/s/c.txt", []byte(`{"message":{"usage":{"output":5}}}`)); err != nil {
		t.Fatal(err)
	}
	v := workMeter()
	sum := workUsed(h, &v, "/s")
	if !(sum.Tokens == 4326 && sum.Steps == 2) {
		t.Fatal("assert failed: !(sum.Tokens == 4326 && sum.Steps == 2)")
	}
	v2 := workMeter()
	if workUsed(h, &v2, "/none").Steps != 0 {
		t.Fatal("assert failed: workUsed(h, &v2, \"/none\").Steps != 0")
	}
}

func Test_WorkAgent_ALineThatIsStillBeingWrittenCountsOnceOverSeveralBudgetChecks(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/s/inner"); err != nil {
		t.Fatal(err)
	}
	path := "/s/inner/a.jsonl"
	line := `{"message":{"usage":{"input":2,"output":3,"cacheRead":5,"cacheWrite":7}}}`
	meter := workMeter()
	var seen []string
	for _, text := range []string{"{}\n" + line + "\n" + line[:20], "{}\n" + line + "\n" + line, "{}\n" + line + "\n" + line + "\n", "{}\n" + line + "\n" + line + "\n", ""} {
		if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
			t.Fatal(err)
		}
		sum := workUsed(h, &meter, "/s")
		seen = append(seen, strconv.Itoa(sum.Steps)+":"+strconv.Itoa(sum.Tokens))
	}
	if !rt.Equal(seen, []string{"1:17", "2:34", "2:34", "2:34", "0:0"}) {
		t.Fatal("assert failed: !rt.Equal(seen, []string{\"1:17\", \"2:34\", \"2:34\", \"2:34\", \"0:0\"})")
	}
	if err := h.Fs.WriteAtomic("/s/b.jsonl", []byte(line+"\n")); err != nil {
		t.Fatal(err)
	}
	if workUsed(h, &meter, "/s").Tokens != 17 {
		t.Fatal("assert failed: workUsed(h, &meter, \"/s\").Tokens != 17")
	}
}

func Test_WorkAgent_ABudgetCheckDoesNotReadAgainWhatItAlreadyCounted(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/s"); err != nil {
		t.Fatal(err)
	}
	line := "{\"message\":{\"usage\":{\"output\":5}}}\n"
	meter := workMeter()
	if err := h.Fs.WriteAtomic("/s/a.jsonl", []byte(line)); err != nil {
		t.Fatal(err)
	}
	if workUsed(h, &meter, "/s").Tokens != 5 {
		t.Fatal("assert failed: workUsed(h, &meter, \"/s\").Tokens != 5")
	}
	if err := h.Fs.WriteAtomic("/s/a.jsonl", []byte(rt.Replace(line, "5", "9")+line)); err != nil {
		t.Fatal(err)
	}
	if workUsed(h, &meter, "/s").Tokens != 10 {
		t.Fatal("assert failed: workUsed(h, &meter, \"/s\").Tokens != 10")
	}
}
