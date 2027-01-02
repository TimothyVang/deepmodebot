package dmb

import (
	"slices"
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_Child_HarnessCredentialsAreScrubbedCaseInsensitively(t *testing.T) {
	if !(childScrub("dmb_STUDIO_token", false) && childScrub("Gh_Token", false)) {
		t.Fatal("assert failed: !(childScrub(\"dmb_STUDIO_token\", false) && childScrub(\"Gh_Token\", false))")
	}
	if !(childScrub("OPENAI_API_KEY", true) && !childScrub("openai_api_key", false)) {
		t.Fatal("assert failed: !(childScrub(\"OPENAI_API_KEY\", true) && !childScrub(\"openai_api_key\", false))")
	}
	if childScrub("PATH", true) {
		t.Fatal("assert failed: childScrub(\"PATH\", true)")
	}
}

func Test_Child_CLIHarnessArgumentsSeparateInputAndRouteEffortToTheSelectedHarness(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	req := ChildRequest{
		Harness:         "codex",
		WorkDir:         ".",
		Prompt:          "never in argv",
		Model:           "model",
		NativeSessionID: "thread",
		ExtraArgs:       []string{"--dmb-routed-effort=high"},
	}
	v, err := childArgs(h, req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(v, " ") != "exec --json --sandbox workspace-write --model model -c model_reasoning_effort=\"high\" -" {
		t.Fatal("assert failed: strings.Join(v, \" \") != \"exec --json --sandbox workspace-write --model model -c model_reasoning_effort=\\\"high\\\" -\"")
	}
	req.Harness = "claude"
	v2, err := childArgs(h, req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(v2, " ") != "-p --output-format stream-json --verbose --permission-mode acceptEdits --resume thread --model model --effort high" {
		t.Fatal("assert failed: strings.Join(v2, \" \") != \"-p --output-format stream-json --verbose --permission-mode acceptEdits --resume thread --model model --effort high\"")
	}
	h.Env.Set("CLAUDE_CODE_EFFORT_LEVEL", "medium")
	v3, err := childArgs(h, req)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(v3, "--effort") {
		t.Fatal("assert failed: slices.Contains(v3, \"--effort\")")
	}
	req.Harness = "agy"
	v4, err := childArgs(h, req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(v4, " ") != "-p --output-format stream-json --dangerously-skip-permissions --conversation thread --model model" {
		t.Fatal("assert failed: strings.Join(v4, \" \") != \"-p --output-format stream-json --dangerously-skip-permissions --conversation thread --model model\"")
	}
	req.Harness = "omp"
	req.ExtraArgs = append(req.ExtraArgs, "--thinking=low")
	v5, err := childArgs(h, req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(v5, " ") != "-p --mode json --no-title --model model --thinking=low" {
		t.Fatal("assert failed: strings.Join(v5, \" \") != \"-p --mode json --no-title --model model --thinking=low\"")
	}
}

func Test_Child_OnlyGlobalConfigControlsPerProcessEnvironmentOverrides(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Fs = sys.NewMemFs()
	h.Env.Set("DEEPMODEBOT_HOME", "/home")
	h.Env.Set("DMB_STUDIO_TOKEN", "placeholder")
	h.Env.Set("GEMINI_API_KEY", "placeholder")
	h.Env.Set("SSL_CERT_FILE", "previous")
	if err := h.Fs.MakeDirAll("/home"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/runtime.json", `{"extra_env":{"EXAMPLE":"yes","GH_TOKEN":"placeholder"},"ca_bundle":"new"}`); err != nil {
		t.Fatal(err)
	}
	vars := childEnv(h)
	if !(slices.Contains(vars, "EXAMPLE=yes") && slices.Contains(vars, "SSL_CERT_FILE=new") && !slices.Contains(vars, "SSL_CERT_FILE=previous")) {
		t.Fatal("assert failed: !(slices.Contains(vars, \"EXAMPLE=yes\") && slices.Contains(vars, \"SSL_CERT_FILE=new\") && !slices.Contains(vars, \"SSL_CERT_FILE=previous\"))")
	}
	if !slices.Contains(vars, "NODE_EXTRA_CA_CERTS=new") {
		t.Fatal("assert failed: !slices.Contains(vars, \"NODE_EXTRA_CA_CERTS=new\")")
	}
	if !(!slices.Contains(vars, "GH_TOKEN=placeholder") && !slices.Contains(vars, "DMB_STUDIO_TOKEN=placeholder")) {
		t.Fatal("assert failed: !(!slices.Contains(vars, \"GH_TOKEN=placeholder\") && !slices.Contains(vars, \"DMB_STUDIO_TOKEN=placeholder\"))")
	}
	if slices.Contains(vars, "GEMINI_API_KEY=placeholder") {
		t.Fatal("assert failed: slices.Contains(vars, \"GEMINI_API_KEY=placeholder\")")
	}
}

func Test_Child_LiveChildPreservesSplitUTF8RecordsAndAFinalLineWithoutNewline(t *testing.T) {
	h := &Host{}
	h.Clock = sys.FixedClock()
	h.Stdio = sys.NullStdio()
	result := ChildResult{Harness: "codex"}
	pending := []byte(nil)
	bytesValue := []byte("café\r\nsecond\nlast")
	childChunk(h, &result, &pending, bytesValue[:4], false)
	if len(result.Events) != 0 {
		t.Fatal("assert failed: len(result.Events) != 0")
	}
	childChunk(h, &result, &pending, bytesValue[4:len(bytesValue)], false)
	if len(result.Events) != 2 {
		t.Fatal("assert failed: len(result.Events) != 2")
	}
	childLine(h, &result, rt.Lossy(pending), false)
	childFinish(&result, "")
	if result.FinalText != "café\nsecond\nlast" {
		t.Fatal("assert failed: result.FinalText != \"café\\nsecond\\nlast\"")
	}
}
