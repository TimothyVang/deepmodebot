package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_ChartAnnotateKeys_ChartAnnotationKeysNormalizeSetsTuplesAndFunctionDomains(t *testing.T) {
	v, err := jsonx.Parse(`{"kind":"set","members":[true,4,-2,1,0,1,-1,true,"a"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if chartValueKey(v) != "{-2..1,4,\"a\",TRUE}" {
		t.Fatal("assert failed: chartValueKey(v) != \"{-2..1,4,\\\"a\\\",TRUE}\"")
	}
	v2, err := jsonx.Parse(`{"kind":"interval","lo":2,"hi":1}`)
	if err != nil {
		t.Fatal(err)
	}
	if chartValueKey(v2) != "{}" {
		t.Fatal("assert failed: chartValueKey(v2) != \"{}\"")
	}
	v3, err := jsonx.Parse(`{"kind":"function","keys":[2,1],"values":[false,3]}`)
	if err != nil {
		t.Fatal(err)
	}
	if chartValueKey(v3) != "<<3,FALSE>>" {
		t.Fatal("assert failed: chartValueKey(v3) != \"<<3,FALSE>>\"")
	}
	v4, err := jsonx.Parse(`{"kind":"function","keys":["z",10,2,2],"values":[1,2,3,4]}`)
	if err != nil {
		t.Fatal(err)
	}
	if chartValueKey(v4) != "(2:>3@@10:>2@@\"z\":>1)" {
		t.Fatal("assert failed: chartValueKey(v4) != \"(2:>3@@10:>2@@\\\"z\\\":>1)\"")
	}
}
