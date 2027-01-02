package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_HTTPRun_HTTPRunInputsFollowLangGraphPrecedence(t *testing.T) {
	doc, err := jsonx.Parse(`{"input":{"messages":[{"content":"one"},{"content":"two"}]},"config":{"configurable":{"harness":"claude","model":"local"}},"model":"override","force_code_gates":true}`)
	if err != nil {
		t.Fatal(err)
	}
	args := httpRunArgs("abc", doc)
	if streamString(args, []string{"prompt"}) != "two" {
		t.Fatal("assert failed: streamString(args, []string{\"prompt\"}) != \"two\"")
	}
	if streamString(args, []string{"model"}) != "override" {
		t.Fatal("assert failed: streamString(args, []string{\"model\"}) != \"override\"")
	}
	if streamString(args, []string{"harness"}) != "claude" {
		t.Fatal("assert failed: streamString(args, []string{\"harness\"}) != \"claude\"")
	}
	if !mcpBool(args, "force_code_gates") {
		t.Fatal("assert failed: !mcpBool(args, \"force_code_gates\")")
	}
	nested, err := jsonx.Parse(`{"input":{"prompt":"","query":"ignored"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if streamString(httpRunArgs("id", nested), []string{"prompt"}) != "" {
		t.Fatal("assert failed: streamString(httpRunArgs(\"id\", nested), []string{\"prompt\"}) != \"\"")
	}
}
