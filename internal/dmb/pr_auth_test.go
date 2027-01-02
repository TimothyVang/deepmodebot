package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_PrAuth_PREvaluatorScrubsProviderAndCredentialVariablesWithAnOptionalGitHubException(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("PATH", "fixture")
	h.Env.Set("openai_endpoint", "fixture")
	h.Env.Set("SERVICE_KEY_ID", "fixture")
	h.Env.Set("GH_ENTERPRISE_TOKEN", "fixture")
	stripped := prScrubbedEnv(h, false)
	v, ok := stripped.Get("PATH")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if v != "fixture" {
		t.Fatal("assert failed: v != \"fixture\"")
	}
	if stripped.Lookup("openai_endpoint") != nil {
		t.Fatal("assert failed: stripped.Lookup(\"openai_endpoint\") != nil")
	}
	if stripped.Lookup("SERVICE_KEY_ID") != nil {
		t.Fatal("assert failed: stripped.Lookup(\"SERVICE_KEY_ID\") != nil")
	}
	if stripped.Lookup("GH_ENTERPRISE_TOKEN") != nil {
		t.Fatal("assert failed: stripped.Lookup(\"GH_ENTERPRISE_TOKEN\") != nil")
	}
	retained := prScrubbedEnv(h, true)
	v2, ok2 := retained.Get("GH_ENTERPRISE_TOKEN")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "fixture" {
		t.Fatal("assert failed: v2 != \"fixture\"")
	}
	if retained.Lookup("SERVICE_KEY_ID") != nil {
		t.Fatal("assert failed: retained.Lookup(\"SERVICE_KEY_ID\") != nil")
	}
}

func Test_PrAuth_PREvaluatorAcceptsOnlyActiveOAuthMetadataForTheRequestedProvider(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE auth_credentials(id,provider TEXT,credential_type TEXT,disabled_cause TEXT);\n            INSERT INTO auth_credentials VALUES (2,'fixture','oauth',NULL),('10','fixture','oauth',NULL),\n                (3,'fixture','api_key','disabled'),(4,'other','api_key',NULL),(NULL,'empty','oauth',NULL);"); err != nil {
		t.Fatal(err)
	}
	ids, err := prOauthIds(db, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	if !(len(ids) == 2 && ids[0] == "10" && ids[1] == "2") {
		t.Fatal("assert failed: !(len(ids) == 2 && ids[0] == \"10\" && ids[1] == \"2\")")
	}
	if rt.Try(prOauthIds(db, "other")).Err == nil {
		t.Fatal("assert failed: rt.Try(prOauthIds(db, \"other\")).Err == nil")
	}
	if rt.Try(prOauthIds(db, "empty")).Err == nil {
		t.Fatal("assert failed: rt.Try(prOauthIds(db, \"empty\")).Err == nil")
	}
	if rt.Try(prOauthIds(db, "absent")).Err == nil {
		t.Fatal("assert failed: rt.Try(prOauthIds(db, \"absent\")).Err == nil")
	}
	if err := execute(db, "UPDATE auth_credentials SET disabled_cause=NULL WHERE id=3"); err != nil {
		t.Fatal(err)
	}
	if rt.Try(prOauthIds(db, "fixture")).Err == nil {
		t.Fatal("assert failed: rt.Try(prOauthIds(db, \"fixture\")).Err == nil")
	}
}

func Test_PrAuth_PREvaluatorReportsPolicyKeyNamesOnlyAndRefusesModelOverrides(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/home/fixture"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.MakeDirAll("/workspace"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/home", ".env"), "GH_TOKEN=fixture\n"); err != nil {
		t.Fatal(err)
	}
	if err := prLoginPolicy(h, "/home/fixture", "other", []string{}); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(prLoginPolicy(h, "/home/fixture", "github-test", []string{})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(prLoginPolicy(h, \"/home/fixture\", \"github-test\", []string{})).Err == nil")
	}
	if err := h.Fs.WriteText(nativeJoin("/workspace", ".env"), "export SERVICE_KEY=fixture\nAWS_REGION = fixture\nSERVICE_KEY=fixture\n"); err != nil {
		t.Fatal(err)
	}
	refused := false
	if err := prLoginPolicy(h, "/home/fixture", "other", []string{"/workspace"}); err != nil {
		switch failure := err.(type) {
		case UsageError:
			refused = true
			if !strings.Contains(failure.Message, "AWS_REGION, SERVICE_KEY") {
				t.Fatal("assert failed: !strings.Contains(failure.Message, \"AWS_REGION, SERVICE_KEY\")")
			}
			if strings.Contains(failure.Message, "fixture") {
				t.Fatal("assert failed: strings.Contains(failure.Message, \"fixture\")")
			}
		}
	}
	if !refused {
		t.Fatal("assert failed: !refused")
	}
	if err := h.Fs.WriteText(nativeJoin("/home/fixture", "models.json"), "{}"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(prLoginPolicy(h, "/home/fixture", "other", []string{})).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(prLoginPolicy(h, \"/home/fixture\", \"other\", []string{})).Err == nil")
	}
}

func Test_PrAuth_PREvaluatorRejectsAmbiguousProvidersAndBrokerRoutingBeforeOpeningAStore(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	h.Env = sys.NewEnv()
	if rt.Try(prVerifyOauthStore(h, "/agent", "model", []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try(prVerifyOauthStore(h, \"/agent\", \"model\", []string{})).Err == nil")
	}
	if rt.Try(prVerifyOauthStore(h, "/agent", "native/model", []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try(prVerifyOauthStore(h, \"/agent\", \"native/model\", []string{})).Err == nil")
	}
	h.Env.Set("OMP_AUTH_BROKER_URL", "fixture")
	if rt.Try(prVerifyOauthStore(h, "/agent", "fixture/model", []string{})).Err == nil {
		t.Fatal("assert failed: rt.Try(prVerifyOauthStore(h, \"/agent\", \"fixture/model\", []string{})).Err == nil")
	}
}
