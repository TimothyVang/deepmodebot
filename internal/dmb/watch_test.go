package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Watch_ChecksStayPinnedToTheReviewedHead(t *testing.T) {
	empty := `{"headRefOid":"abc","state":"OPEN","statusCheckRollup":[]}`
	v, err := checkState(empty, "abc", 89)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.(ChecksWaiting); !ok {
		t.Fatal("assert failed: !ok")
	}
	v2, err := checkState(empty, "abc", 90)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v2.(ChecksBlocked); !ok {
		t.Fatal("assert failed: !ok")
	}
	v3, err := checkState(empty, "def", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v3.(ChecksBlocked); !ok {
		t.Fatal("assert failed: !ok")
	}
	ok := rt.Replace(empty, "[]", `[{"conclusion":"SUCCESS"}]`)
	v4, err := checkState(ok, "abc", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v4.(ChecksFinished); !ok {
		t.Fatal("assert failed: !ok")
	}
	v5, err := checkState(rt.Replace(ok, "SUCCESS", "FAILURE"), "abc", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v5.(ChecksBlocked); !ok {
		t.Fatal("assert failed: !ok")
	}
}

func Test_Watch_CheckFieldsCanPrecedeTheHead(t *testing.T) {
	sample := `{"statusCheckRollup":[{"conclusion":"SUCCESS","detailsUrl":"example","name":"tests"}],"headRefOid":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","state":"OPEN"}`
	v, err := checkState(sample, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := v.(ChecksFinished); !ok {
		t.Fatal("assert failed: !ok")
	}
}
