package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_OmpHandlers_OmpRoleSelectsADefaultModelAndAnEmptyToolsListDisablesTools(t *testing.T) {
	args, err := jsonx.Parse(`{"cwd":".","prompt":"hello","role":"plan","noSkills":true,"tools":[]}`)
	if err != nil {
		t.Fatal(err)
	}
	call, err := ompCall(args, false)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(call.CLI, " ") != "-p --mode json --no-session --model @plan --no-tools --no-skills" {
		t.Fatal("assert failed: strings.Join(call.CLI, \" \") != \"-p --mode json --no-session --model @plan --no-tools --no-skills\"")
	}
	if call.Prompt != "hello" {
		t.Fatal("assert failed: call.Prompt != \"hello\"")
	}
}

func Test_OmpHandlers_OmpValidatesCLIOverridesBeforeStartingAChild(t *testing.T) {
	for _, extra := range []string{`"tools":["-v"]`, "\"tools\":[1]", `"model":"a b"`, `"role":"unknown"`, "\"thinking\":false"} {
		args, err := jsonx.Parse(`{"cwd":".","prompt":"hello",` + extra + "}")
		if err != nil {
			t.Fatal(err)
		}
		if rt.Try(ompCall(args, false)).Err == nil {
			t.Fatal("assert failed: rt.Try(ompCall(args, false)).Err == nil")
		}
	}
}
