package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_CiPool_CIPoolConfinesWorkerSettingsAndRetainsUnrelatedCommandVariables(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Process = sys.TestProcess()
	h.Env.Set("PATH", "original")
	cfg := CiPoolConfig{Worker: "worker", Cargo: "/tools/cargo", Rustc: "compiler", Common: "common", Identity: "test"}
	pool := CiPool{Config: cfg, Storage: "store", Port: 3456}
	env, err := ciPoolEnv(h, pool, "/repo", "targets", new([]string{"CUSTOM=yes", "SCCACHE_BUCKET=old", "RUSTC_WORKSPACE_WRAPPER=old", "PATH=bad"}))
	if err != nil {
		t.Fatal(err)
	}
	if !(slices.Contains(env, "CUSTOM=yes") && slices.Contains(env, "RUSTC_WRAPPER=worker")) {
		t.Fatal("assert failed: !(slices.Contains(env, \"CUSTOM=yes\") && slices.Contains(env, \"RUSTC_WRAPPER=worker\"))")
	}
	if !(slices.Contains(env, "SCCACHE_SERVER_PORT=3456") && slices.Contains(env, "CARGO_INCREMENTAL=0")) {
		t.Fatal("assert failed: !(slices.Contains(env, \"SCCACHE_SERVER_PORT=3456\") && slices.Contains(env, \"CARGO_INCREMENTAL=0\"))")
	}
	if !(!slices.Contains(env, "SCCACHE_BUCKET=old") && !slices.Contains(env, "RUSTC_WORKSPACE_WRAPPER=old")) {
		t.Fatal("assert failed: !(!slices.Contains(env, \"SCCACHE_BUCKET=old\") && !slices.Contains(env, \"RUSTC_WORKSPACE_WRAPPER=old\"))")
	}
}

func Test_CiPool_CIPoolRejectsRelativeExecutablesAndNonemptyConfiguration(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if rt.Try(ciPoolExecutable(h, "sccache", "/project", true)).Err == nil {
		t.Fatal("assert failed: rt.Try(ciPoolExecutable(h, \"sccache\", \"/project\", true)).Err == nil")
	}
	if err := h.Fs.MakeDirAll("/pool"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText(nativeJoin("/pool", "sccache.toml"), "unsafe"); err != nil {
		t.Fatal(err)
	}
	if rt.TryUnit(ciPoolConf(h, "/pool")).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ciPoolConf(h, \"/pool\")).Err == nil")
	}
	if rt.Try(ciPoolDirectory(h, "/pool", "sccache.toml")).Err == nil {
		t.Fatal("assert failed: rt.Try(ciPoolDirectory(h, \"/pool\", \"sccache.toml\")).Err == nil")
	}
}
