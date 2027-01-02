package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewLive_ReviewOptionsRequireAnExactModelAndLimitCaseIDsToTheChosenSplit(t *testing.T) {
	chosen, err := rvOptions([]string{"--model", "local/test", "--only", "a", "--only", "a"})
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := jsonx.Parse(`{"cases":[{"id":"a","split":"calibration"},{"id":"b","split":"holdout"}]}`)
	if err != nil {
		t.Fatal(err)
	}
	v, err := rvSelect(chosen, corpus)
	if err != nil {
		t.Fatal(err)
	}
	if len(v) != 1 {
		t.Fatal("assert failed: len(v) != 1")
	}
	wrong, err := rvOptions([]string{"--model", "local/test", "--only", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if rt.Try(rvSelect(wrong, corpus)).Err == nil {
		t.Fatal("assert failed: rt.Try(rvSelect(wrong, corpus)).Err == nil")
	}
	if rt.Try(rvOptions([]string{"--model", "test"})).Err == nil {
		t.Fatal("assert failed: rt.Try(rvOptions([]string{\"--model\", \"test\"})).Err == nil")
	}
	if rt.Try(rvOptions([]string{"--model", "local/test", "--max-cost", "0"})).Err == nil {
		t.Fatal("assert failed: rt.Try(rvOptions([]string{\"--model\", \"local/test\", \"--max-cost\", \"0\"})).Err == nil")
	}
}
