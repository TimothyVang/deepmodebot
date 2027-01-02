package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPCLI_HTTPCLIFlagsSupportAliasesOverridesAndEqualsInRepoPaths(t *testing.T) {
	opts, err := httpOptions([]string{"-addr", "localhost:123", "--repo=x=y", "--addr=127.0.0.1:0", "-no-open", "--if-not-running"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opts.Addr == "127.0.0.1:0" && opts.Repo == "x=y") {
		t.Fatal("assert failed: !(opts.Addr == \"127.0.0.1:0\" && opts.Repo == \"x=y\")")
	}
	if !(opts.NoOpen && opts.IfNotRunning) {
		t.Fatal("assert failed: !(opts.NoOpen && opts.IfNotRunning)")
	}
	v, err := httpOptions([]string{"help"})
	if err != nil {
		t.Fatal(err)
	}
	if !v.Help {
		t.Fatal("assert failed: !v.Help")
	}
}

func Test_HTTPCLI_HTTPCLIRejectsInvalidAddressesAndMissingValues(t *testing.T) {
	if rt.Try(httpOptions([]string{"-repo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpOptions([]string{\"-repo\"})).Err == nil")
	}
	if rt.Try(httpOptions([]string{"--addr", "localhost:65536"})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpOptions([]string{\"--addr\", \"localhost:65536\"})).Err == nil")
	}
	if rt.Try(httpOptions([]string{"--addr", "localhost:8\r\nX:0"})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpOptions([]string{\"--addr\", \"localhost:8\\r\\nX:0\"})).Err == nil")
	}
	if rt.Try(httpOptions([]string{"--no-open=no"})).Err == nil {
		t.Fatal("assert failed: rt.Try(httpOptions([]string{\"--no-open=no\"})).Err == nil")
	}
}

func Test_HTTPCLI_HTTPCLIBrowserAcceptsWebURLsOnly(t *testing.T) {
	if !httpBrowserURL("http://127.0.0.1:8765") {
		t.Fatal("assert failed: !httpBrowserURL(\"http://127.0.0.1:8765\")")
	}
	if !httpBrowserURL("https://localhost:8888/") {
		t.Fatal("assert failed: !httpBrowserURL(\"https://localhost:8888/\")")
	}
	if httpBrowserURL("file:///etc/passwd") {
		t.Fatal("assert failed: httpBrowserURL(\"file:///etc/passwd\")")
	}
	if httpBrowserURL("http://localhost/\n") {
		t.Fatal("assert failed: httpBrowserURL(\"http://localhost/\\n\")")
	}
	if httpBrowserURL("javascript:alert(1)") {
		t.Fatal("assert failed: httpBrowserURL(\"javascript:alert(1)\")")
	}
}

func Test_HTTPCLI_HTTPCLIEnvironmentOverridesPrivateRuntimeTokenWithoutExposingIt(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("DEEPMODEBOT_HOME", "/home")
	if err := h.Fs.MakeDirAll("/home"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/runtime.json", `{"auth_token":"fixture-file","bind_addr":"localhost:7654"}`); err != nil {
		t.Fatal(err)
	}
	if httpServerToken(h) != "fixture-file" {
		t.Fatal("assert failed: httpServerToken(h) != \"fixture-file\"")
	}
	h.Env.Set("DMB_STUDIO_TOKEN", "fixture-env")
	if httpServerToken(h) != "fixture-env" {
		t.Fatal("assert failed: httpServerToken(h) != \"fixture-env\"")
	}
	cfg := studioConfig(h, "/repo")
	if cfg.BindAddr != "localhost:7654" {
		t.Fatal("assert failed: cfg.BindAddr != \"localhost:7654\"")
	}
	if strings.Contains(jsonx.Encode(cfg), "fixture-") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(cfg), \"fixture-\")")
	}
}
