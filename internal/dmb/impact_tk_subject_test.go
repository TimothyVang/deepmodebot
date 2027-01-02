package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactTkSubject_TkSubjectObservationsPreserveTypesAndRetainTheFailingState(t *testing.T) {
	v, err := jsonx.Parse(`{"property":"checked","equals":true}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(`{"property":"count","min":2}`)
	if err != nil {
		t.Fatal(err)
	}
	v3, err := jsonx.Parse(`{"property":"text","equals":"1"}`)
	if err != nil {
		t.Fatal(err)
	}
	rows := []jsonx.Value{v, v2, v3}
	journal := ""
	v4, err := tkSubjectJudge("OK|MQ==|Mg==|MQ==", rows, &journal)
	if err != nil {
		t.Fatal(err)
	}
	if v4 != "[true,2,\"1\"]" {
		t.Fatal("assert failed: v4 != \"[true,2,\\\"1\\\"]\"")
	}
	if rt.Try(tkSubjectJudge("OK|MA==|Mg==|MQ==", rows, &journal)).Err == nil {
		t.Fatal("assert failed: rt.Try(tkSubjectJudge(\"OK|MA==|Mg==|MQ==\", rows, &journal)).Err == nil")
	}
	if !strings.Contains(journal, `"observed":[false,2,"1"]`) {
		t.Fatal("assert failed: !strings.Contains(journal, `\"observed\":[false,2,\"1\"]`)")
	}
	if rt.Try(tkSubjectJudge("OK|MQ==|Mg==", rows, &journal)).Err == nil {
		t.Fatal("assert failed: rt.Try(tkSubjectJudge(\"OK|MQ==|Mg==\", rows, &journal)).Err == nil")
	}
	if rt.Try(tkSubjectJudge("OK|Mg==|Mg==|MQ==", rows, &journal)).Err == nil {
		t.Fatal("assert failed: rt.Try(tkSubjectJudge(\"OK|Mg==|Mg==|MQ==\", rows, &journal)).Err == nil")
	}
	if len(rt.Lines(journal)) != 2 {
		t.Fatal("assert failed: len(rt.Lines(journal)) != 2")
	}
}
