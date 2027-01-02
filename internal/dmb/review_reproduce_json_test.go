package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ReviewReproduceJSON_RegressionChecksDecodeWideJSONAndDistinguishTheDocumentFromAnEmptyProperty(t *testing.T) {
	utf16, err := rt.HexDecode("fffe22003dd842de2200")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(rvJSONText(utf16), new("\"🙂\"")) {
		t.Fatal("assert failed: !rt.Equal(rvJSONText(utf16), new(\"\\\"🙂\\\"\"))")
	}
	utf32, err := rt.HexDecode("0000feff0000003100000032")
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(rvJSONText(utf32), new("12")) {
		t.Fatal("assert failed: !rt.Equal(rvJSONText(utf32), new(\"12\"))")
	}
	bad, err := rt.HexDecode("fffe00d8")
	if err != nil {
		t.Fatal(err)
	}
	if rvJSONText(bad) != nil {
		t.Fatal("assert failed: rvJSONText(bad) != nil")
	}
	input, err := jsonx.Parse(`{"":{"a/b":[42]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if !rt.Equal(rvPointer(input, ""), new(input)) {
		t.Fatal("assert failed: !rt.Equal(rvPointer(input, \"\"), new(input))")
	}
	if !rt.Equal(rvPointer(input, "//a~1b/0"), new(cockpitNum(42))) {
		t.Fatal("assert failed: !rt.Equal(rvPointer(input, \"//a~1b/0\"), new(cockpitNum(42)))")
	}
	if rvPointer(input, "//a~1b/00") != nil {
		t.Fatal("assert failed: rvPointer(input, \"//a~1b/00\") != nil")
	}
}

func Test_ReviewReproduceJSON_ApprovedConsumerResultRequiresAnExactIdentityAndABooleanVerdict(t *testing.T) {
	data := []byte(`{"schema":1,"test_id":"title","passed":false}`)
	v, err := rvConsumerResult(data, "title")
	if err != nil {
		t.Fatal(err)
	}
	if v {
		t.Fatal("assert failed: v")
	}
	if rt.Try(rvConsumerResult(data, "unknown")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvConsumerResult(data, \"unknown\")).Err == nil")
	}
	if rt.Try(rvConsumerResult([]byte(`{"schema":1,"test_id":"title","passed":1}`), "title")).Err == nil {
		t.Fatal("assert failed: rt.Try(rvConsumerResult([]byte(`{\"schema\":1,\"test_id\":\"title\",\"passed\":1}`), \"title\")).Err == nil")
	}
}
