package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func Test_OutcomeEventsBlind_BlindingRemovesNestedSkillHintsAndScrubsProjectAliasesAndWorkflowNames(t *testing.T) {
	rules, err := outcomeBlinding("C:\\Repo (one)\\task-1", "task")
	if err != nil {
		t.Fatal(err)
	}
	v, err := jsonx.Parse(`{"name":"Read","args":{"nested":[{"path":".omp/./skills/x"}]}}`)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := jsonx.Parse(`{"name":"Run","helper":"x","args":{"command":"c:/repo (ONE)//task-1/z\ny"}} `)
	if err != nil {
		t.Fatal(err)
	}
	trace := OutcomeTrace{Reply: "task-99 Light-panel DeepMode playbooks skill://notes/demo", Calls: []jsonx.Value{v, v2}, Tokens: new(0)}
	transcript := outcomeRender(rules, trace)
	if transcript.Reply != "<project> the workflow checklists <skill>\n" {
		t.Fatal("assert failed: transcript.Reply != \"<project> the workflow checklists <skill>\\n\"")
	}
	if transcript.Actions != "[helper] Run: <project>/z y\n" {
		t.Fatal("assert failed: transcript.Actions != \"[helper] Run: <project>/z y\\n\"")
	}
	v3, err := outcomeBlinding(`\\host\share`, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if outcomeScrub(v3, "//HOST/share") != "<project>" {
		t.Fatal("assert failed: outcomeScrub(v3, \"//HOST/share\") != \"<project>\"")
	}
}
