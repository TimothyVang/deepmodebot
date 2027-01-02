package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HookRequestedPush_HookTargetGatesOmitOnlyEmptyDeferredRecoveryMaps(t *testing.T) {
	gates := HookTargetGates{}
	if strings.Contains(jsonx.Encode(gates), "deferred_recovery") {
		t.Fatal("assert failed: strings.Contains(jsonx.Encode(gates), \"deferred_recovery\")")
	}
	gates.DeferredRecovery.Insert("/repo", nil)
	raw := jsonx.Encode(gates)
	if !strings.Contains(raw, "deferred_recovery") {
		t.Fatal("assert failed: !strings.Contains(raw, \"deferred_recovery\")")
	}
	v, err := jsonx.Decode[HookTargetGates](raw)
	if err != nil {
		t.Fatal(err)
	}
	if v.DeferredRecovery.Len() != 1 {
		t.Fatal("assert failed: v.DeferredRecovery.Len() != 1")
	}
}

func Test_HookRequestedPush_HookPushRequiresAStandaloneExplicitPromptAndASingleDestination(t *testing.T) {
	if !rt.Equal(hookPushDestination(" /deep Please commit & push all changes to origin/Main now! "), new("main")) {
		t.Fatal("assert failed: !rt.Equal(hookPushDestination(\" /deep Please commit & push all changes to origin/Main now! \"), new(\"main\"))")
	}
	if !rt.Equal(hookPushDestination("sync completed assets to github"), new("")) {
		t.Fatal("assert failed: !rt.Equal(hookPushDestination(\"sync completed assets to github\"), new(\"\"))")
	}
	for _, prompt := range []string{"do not push", "can you push?", "push to repo", "push to main and publish"} {
		if hookPushDestination(prompt) != nil {
			t.Fatal("assert failed: hookPushDestination(prompt) != nil")
		}
	}
	if !rt.Equal(hookPushArgs(" git -C .scratch/ship push origin 0123456:refs/heads/topic/x "), new(rt.Tuple3[string, string, string]{A: ".scratch/ship", B: "0123456", C: "topic/x"})) {
		t.Fatal("assert failed: !rt.Equal(hookPushArgs(\" git -C .scratch/ship push origin 0123456:refs/heads/topic/x \"), new(rt.Tuple3[string, string, string]{A: \".scratch/ship\", B: \"0123456\", C: \"topic/x\"}))")
	}
	if !rt.Equal(hookPushArgs("cd repo && git push origin HEAD:refs/heads/main"), new(rt.Tuple3[string, string, string]{A: "repo", B: "HEAD", C: "main"})) {
		t.Fatal("assert failed: !rt.Equal(hookPushArgs(\"cd repo && git push origin HEAD:refs/heads/main\"), new(rt.Tuple3[string, string, string]{A: \"repo\", B: \"HEAD\", C: \"main\"}))")
	}
	for _, cmd := range []string{"git push --all", "git push origin HEAD:refs/heads/main\n", "git push origin HEAD:refs/heads/main && true", "git push origin +HEAD:refs/heads/main", "git push origin 123456:refs/heads/main", "git push other HEAD:refs/heads/main"} {
		if hookPushArgs(cmd) != nil {
			t.Fatal("assert failed: hookPushArgs(cmd) != nil")
		}
	}
}

func Test_HookRequestedPush_HookPushRejectsAmbiguousOriginsAndExpandedRefConfiguration(t *testing.T) {
	if hookPushOriginID("ssh://example.invalid/project\n") == nil {
		t.Fatal("assert failed: hookPushOriginID(\"ssh://example.invalid/project\\n\") == nil")
	}
	if hookPushOriginID("local/path") != nil {
		t.Fatal("assert failed: hookPushOriginID(\"local/path\") != nil")
	}
	if hookPushOriginID("ssh://one\nssh://two\n") != nil {
		t.Fatal("assert failed: hookPushOriginID(\"ssh://one\\nssh://two\\n\") != nil")
	}
	if !hookPushSingleRef(1, "") {
		t.Fatal("assert failed: !hookPushSingleRef(1, \"\")")
	}
	if !hookPushSingleRef(0, "remote.origin.mirror no\npush.followtags off\n") {
		t.Fatal("assert failed: !hookPushSingleRef(0, \"remote.origin.mirror no\\npush.followtags off\\n\")")
	}
	if hookPushSingleRef(0, "remote.origin.mirror false\npush.followtags true\n") {
		t.Fatal("assert failed: hookPushSingleRef(0, \"remote.origin.mirror false\\npush.followtags true\\n\")")
	}
	if hookPushSingleRef(2, "") {
		t.Fatal("assert failed: hookPushSingleRef(2, \"\")")
	}
}

func Test_HookRequestedPush_HookPushUsesSavedSessionAuthorityAndIgnoresInlineRequests(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Process = sys.TestProcess()
	h.Env.Set("OMP_GUARD_DATA_DIR", "/fixture")
	if err := h.Fs.MakeDirAll("/fixture/sessions"); err != nil {
		t.Fatal(err)
	}
	payload, err := jsonx.Parse(`{"ompContext":{"sessionManager":{"session_id":"../abc"},"toolName":"bash","promptHash":"hash"},"state":{"requestedPush":{"root":"/repo","branch":"main","origin":"id","prompt_hash":"hash"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if hookSavedPush(h, payload) != nil {
		t.Fatal("assert failed: hookSavedPush(h, payload) != nil")
	}
	v2 := hookOmpSessionPath(h, "abc")
	v, _ := payload.Get("state")
	if err := h.Fs.WriteText(v2, v.Encode()); err != nil {
		t.Fatal(err)
	}
	if hookSavedPush(h, payload) == nil {
		t.Fatal("assert failed: hookSavedPush(h, payload) == nil")
	}
	if hookRequestedGitPush(h, payload, "/repo", "git push origin HEAD:refs/heads/other") {
		t.Fatal("assert failed: hookRequestedGitPush(h, payload, \"/repo\", \"git push origin HEAD:refs/heads/other\")")
	}
	for _, raw := range []string{`{"ompContext":{"sessionId":"abc","toolName":"bash","promptHash":"stale"}}`, `{"ompContext":{"sessionId":"abc","toolName":"bash","promptHash":"hash","agent":{"kind":"sub"}}}`, `{"ompContext":{"sessionId":"abc","toolName":"write","promptHash":"hash"}}`} {
		v3, err := jsonx.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if hookSavedPush(h, v3) != nil {
			t.Fatal("assert failed: hookSavedPush(h, v3) != nil")
		}
	}
}
