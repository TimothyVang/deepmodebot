package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ProviderGateway_GatewayBindsModelPathsAndRefusesControlCharactersInHeaders(t *testing.T) {
	for _, name := range []string{"a/../b", "/model", "model?x", "a b", "foo/", "a%2Fb"} {
		if pvValidModel(name) {
			t.Fatal("assert failed: pvValidModel(name)")
		}
	}
	if !pvValidModel("family/model-1.0") {
		t.Fatal("assert failed: !pvValidModel(\"family/model-1.0\")")
	}
	if pvDialect("example", "openai-codex-responses") != "responses" {
		t.Fatal("assert failed: pvDialect(\"example\", \"openai-codex-responses\") != \"responses\"")
	}
	cfg := ""
	if rt.TryUnit(pvHeader(&cfg, "bad", "one\ntwo")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(pvHeader(&cfg, \"bad\", \"one\\ntwo\")).Err == nil")
	}
	if cfg != "" {
		t.Fatal("assert failed: cfg != \"\"")
	}
}
