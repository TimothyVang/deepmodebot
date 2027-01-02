package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactContractProbe_ContractProbesBoundInvocationsAndRejectOverlappingInvalidCases(t *testing.T) {
	spec, err := jsonx.Parse(`{"command":["local"],"examples":[{"input":null,"output":false}],"assumptions":[],"properties":[{"kind":"integer_range","min":1,"max":3,"invalid":[true,"2"]},{"kind":"idempotent","inputs":[1]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	_, cases, err := contractCases(spec)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(cases) == 9 && cases[8].Repeat) {
		t.Fatal("assert failed: !(len(cases) == 9 && cases[8].Repeat)")
	}
	if !(rt.Equal(cases[1].Expected.AsBool(), new(false)) && rt.Equal(cases[2].Expected.AsBool(), new(true))) {
		t.Fatal("assert failed: !(rt.Equal(cases[1].Expected.AsBool(), new(false)) && rt.Equal(cases[2].Expected.AsBool(), new(true)))")
	}
	for _, bad := range []string{`{"kind":"integer_range","min":0,"max":999,"invalid":[]}`, `{"kind":"integer_range","min":0,"max":2,"invalid":[1]}`, `{"kind":"idempotent","inputs":[]}`} {
		v, err := jsonx.Parse(bad)
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try2(contractCases(tourPut(spec, "properties", tourRows([]jsonx.Value{v})))).Err == nil {
			t.Fatal("assert failed: rt.Try2(contractCases(tourPut(spec, \"properties\", tourRows([]jsonx.Value{v})))).Err == nil")
		}
	}
}
