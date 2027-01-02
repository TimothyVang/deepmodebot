package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ImpactRegression_RegressionPointersDistinguishAbsentValuesNullsEscapedNamesAndNumericJSONTypes(t *testing.T) {
	raw := `[{"expected":null,"op":"equals","pointer":"/a~1b/~0/0"},{"op":"absent","pointer":"/a~1b/~0/01"},{"expected":1,"op":"equals","pointer":"/n"}]`
	checks, err := regressionAssertions(raw)
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := jsonx.Parse(`{"a/b":{"~":[null,1]},"n":1.0}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(regressionFailed(artifact, checks), []string{"test_002"}) {
		t.Fatal("assert failed: !rt.Equal(regressionFailed(artifact, checks), []string{\"test_002\"})")
	}
	if rt.Try(regressionAssertions(`[{"op":"absent","pointer":"/bad~"}]`)).Err == nil {
		t.Fatal("assert failed: rt.Try(regressionAssertions(`[{\"op\":\"absent\",\"pointer\":\"/bad~\"}]`)).Err == nil")
	}
	if rt.Try(regressionAssertions(`[{"op":"absent","pointer":""},{"op":"absent","pointer":""}]`)).Err == nil {
		t.Fatal("assert failed: rt.Try(regressionAssertions(`[{\"op\":\"absent\",\"pointer\":\"\"},{\"op\":\"absent\",\"pointer\":\"\"}]`)).Err == nil")
	}
}
