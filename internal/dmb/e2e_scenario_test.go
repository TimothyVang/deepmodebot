package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_E2eScenario_E2EEvidenceRejectsDuplicateDecodedKeysOverflowAndMalformedUTF8(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	path := "/repo/input.json"
	if err := h.Fs.WriteText(path, `{"z":[{"b":2,"a":1}],"a":null}`); err != nil {
		t.Fatal(err)
	}
	v, err := e2eRead(h, path)
	if err != nil {
		t.Fatal(err)
	}
	if orderedJSON(v) != `{"a":null,"z":[{"a":1,"b":2}]}` {
		t.Fatal("assert failed: orderedJSON(v) != `{\"a\":null,\"z\":[{\"a\":1,\"b\":2}]}`")
	}
	if err := h.Fs.WriteText(path, `{"a":[{"x":1,"\u0078":2}]}`); err != nil {
		t.Fatal(err)
	}
	if rt.Try(e2eRead(h, path)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eRead(h, path)).Err == nil")
	}
	if err := h.Fs.WriteText(path, "1e999"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(e2eRead(h, path)).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eRead(h, path)).Err == nil")
	}
	if rt.Try(e2eParse([]byte{255})).Err == nil {
		t.Fatal("assert failed: rt.Try(e2eParse([]byte{255})).Err == nil")
	}
}

func Test_E2eScenario_E2EOriginsNormalizeHTTPHostDefaultPortAndCompactIPv4(t *testing.T) {
	v, err := e2eOrigin("HTTPS://Example.Test:443/p?q=@a")
	if err != nil {
		t.Fatal(err)
	}
	if v != "https://example.test" {
		t.Fatal("assert failed: v != \"https://example.test\"")
	}
	v2, err := e2eOrigin("http://127.1:8080/")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "http://127.0.0.1:8080" {
		t.Fatal("assert failed: v2 != \"http://127.0.0.1:8080\"")
	}
	for _, raw := range []string{"ftp://example.test", "http://a@example.test", "https://example.test/x y", "https://[::1]/", "http://a\\b"} {
		if rt.Try(e2eOrigin(raw)).Err == nil {
			t.Fatal("assert failed: rt.Try(e2eOrigin(raw)).Err == nil")
		}
	}
}

func Test_E2eScenario_E2EScenarioValidatesTheFirstNavigationSelectorsFieldsAndPortableStepNames(t *testing.T) {
	raw := `{"schema_version":1,"intent":"test","allowed_origins":["https://a.test"],"steps":[{"id":"start","action":{"type":"open","url":"https://a.test/page"},"expected":{"text":[{"selector":"h1","contains":"ready"}]}},{"id":"go","action":{"type":"fill","selector":"input","text":""},"expected":{"url":"https://a.test/"}}]}`
	v, err := jsonx.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := e2eValidate(v); err != nil {
		t.Fatal(err)
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "go", B: "START"}, rt.Tuple2[string, string]{A: "go", B: "lPt0"}, rt.Tuple2[string, string]{A: "input", B: "@1"}, rt.Tuple2[string, string]{A: "input", B: "--flag"}, rt.Tuple2[string, string]{A: "ready", B: "  "}, rt.Tuple2[string, string]{A: "a.test/page", B: "b.test/page"}, rt.Tuple2[string, string]{A: "schema_version", B: "version"}, rt.Tuple2[string, string]{A: "fill", B: "click"}} {
		invalid, err := jsonx.Parse(rt.Replace(raw, item.A, item.B))
		if err != nil {
			t.Fatal(err)
		}
		if rt.TryUnit(e2eValidate(invalid)).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(e2eValidate(invalid)).Err == nil")
		}
	}
}

func Test_E2eScenario_E2EAssertionsPreserveURLThenTextThenStateOrderWithStrictValueTypes(t *testing.T) {
	data, err := jsonx.Parse(`{"state":[{"selector":"x","property":"enabled","equals":true}],"text":[{"selector":"p","equals":""},{"selector":"h1","contains":"yes"}],"url":"http://localhost"}`)
	if err != nil {
		t.Fatal(err)
	}
	specs := e2eSpecs(data)
	if len(specs) != 4 {
		t.Fatal("assert failed: len(specs) != 4")
	}
	if !e2ePasses(specs[0], cockpitStr("http://localhost")) {
		t.Fatal("assert failed: !e2ePasses(specs[0], cockpitStr(\"http://localhost\"))")
	}
	if !e2ePasses(specs[1], cockpitStr("")) {
		t.Fatal("assert failed: !e2ePasses(specs[1], cockpitStr(\"\"))")
	}
	if !e2ePasses(specs[2], cockpitStr("say yes")) {
		t.Fatal("assert failed: !e2ePasses(specs[2], cockpitStr(\"say yes\"))")
	}
	v2 := specs[3]
	v, err := jsonx.Parse("true")
	if err != nil {
		t.Fatal(err)
	}
	if !e2ePasses(v2, v) {
		t.Fatal("assert failed: !e2ePasses(v2, v)")
	}
	if e2ePasses(specs[3], cockpitStr("true")) {
		t.Fatal("assert failed: e2ePasses(specs[3], cockpitStr(\"true\"))")
	}
}
