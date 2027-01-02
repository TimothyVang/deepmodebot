package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_OmpExec_OMPTimeoutAcceptsPositiveNumbersInABoundedInterval(t *testing.T) {
	v, err := parseTimeoutSeconds(nil)
	if err != nil {
		t.Fatal(err)
	}
	if v != 540.0 {
		t.Fatal("assert failed: v != 540.0")
	}
	v2, err := jsonx.Parse("0.001")
	if err != nil {
		t.Fatal(err)
	}
	v3, err := parseTimeoutSeconds(new(v2))
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 0.05 {
		t.Fatal("assert failed: v3 != 0.05")
	}
	v4, err := jsonx.Parse("9000")
	if err != nil {
		t.Fatal(err)
	}
	v5, err := parseTimeoutSeconds(new(v4))
	if err != nil {
		t.Fatal(err)
	}
	if v5 != 3300.0 {
		t.Fatal("assert failed: v5 != 3300.0")
	}
	v6, err := jsonx.Parse("false")
	if err != nil {
		t.Fatal(err)
	}
	v7, err := parseTimeoutSeconds(new(v6))
	if err != nil {
		v7 = -1.0
	}
	if v7 != -1.0 {
		t.Fatal("assert failed: v7 != -1.0")
	}
}

func Test_OmpExec_OMPEnvironmentConfinesScratchFilesAndRemovesSubscriptionAPIKeys(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("OpenAI_Api_Key", "placeholder")
	h.Env.Set("TEMP", "/old")
	if err := h.Fs.MakeDirAll("/repo"); err != nil {
		t.Fatal(err)
	}
	env := ompEnv(h, "/repo", true)
	if !(!slices.Contains(env, "OpenAI_Api_Key=placeholder") && !slices.Contains(env, "TEMP=/old")) {
		t.Fatal("assert failed: !(!slices.Contains(env, \"OpenAI_Api_Key=placeholder\") && !slices.Contains(env, \"TEMP=/old\"))")
	}
	if !slices.Contains(env, "PYTHONDONTWRITEBYTECODE=1") {
		t.Fatal("assert failed: !slices.Contains(env, \"PYTHONDONTWRITEBYTECODE=1\")")
	}
	if !slices.Contains(ompEnv(h, "/repo", false), "OpenAI_Api_Key=placeholder") {
		t.Fatal("assert failed: !slices.Contains(ompEnv(h, \"/repo\", false), \"OpenAI_Api_Key=placeholder\")")
	}
	v, err := h.Fs.Exists(nativeJoin("/repo", ".scratch/tmp"))
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	if rt.Try(ompCommand(h, "omp", []string{"a\nb"})).Err == nil {
		t.Fatal("assert failed: rt.Try(ompCommand(h, \"omp\", []string{\"a\\nb\"})).Err == nil")
	}
}
