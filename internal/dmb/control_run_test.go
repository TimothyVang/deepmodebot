package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_ControlRun_ControlRunOnlyForwardsArgumentsAfterTheSeparator(t *testing.T) {
	opt, err := controlArgs([]string{"--id", "pilot-2", "impact", "--", "scheduler", "status", "--id", "second"})
	if err != nil {
		t.Fatal(err)
	}
	if !(opt.ID == "pilot-2" && len(opt.Extra) == 4) {
		t.Fatal("assert failed: !(opt.ID == \"pilot-2\" && len(opt.Extra) == 4)")
	}
	if rt.Try(controlArgs([]string{"--id", "../run"})).Err == nil {
		t.Fatal("assert failed: rt.Try(controlArgs([]string{\"--id\", \"../run\"})).Err == nil")
	}
	if rt.Try(controlArgs([]string{"--id", "demo", "--", "extra"})).Err == nil {
		t.Fatal("assert failed: rt.Try(controlArgs([]string{\"--id\", \"demo\", \"--\", \"extra\"})).Err == nil")
	}
	if rt.Try(controlArgs([]string{"--id", "Demo"})).Err == nil {
		t.Fatal("assert failed: rt.Try(controlArgs([]string{\"--id\", \"Demo\"})).Err == nil")
	}
}

func Test_ControlRun_ControlMapsSchedulingAndJudgeActionsWithoutInterceptingHelp(t *testing.T) {
	if controlAction("impact", "scheduler", []string{"claim"}) != "impact-schedule" {
		t.Fatal("assert failed: controlAction(\"impact\", \"scheduler\", []string{\"claim\"}) != \"impact-schedule\"")
	}
	if controlAction("impact", "scheduler", []string{"start"}) != "impact-scheduler" {
		t.Fatal("assert failed: controlAction(\"impact\", \"scheduler\", []string{\"start\"}) != \"impact-scheduler\"")
	}
	if controlAction("outcome", "judge", []string{"--dry-run"}) != "outcome-judge-preview" {
		t.Fatal("assert failed: controlAction(\"outcome\", \"judge\", []string{\"--dry-run\"}) != \"outcome-judge-preview\"")
	}
	if controlAction("outcome", "judge", []string{"--reparse", "--dry-run"}) != "outcome-judge-reparse" {
		t.Fatal("assert failed: controlAction(\"outcome\", \"judge\", []string{\"--reparse\", \"--dry-run\"}) != \"outcome-judge-reparse\"")
	}
	if controlAction("outcome", "judge", []string{"--reparse", "--help"}) != "outcome-judge" {
		t.Fatal("assert failed: controlAction(\"outcome\", \"judge\", []string{\"--reparse\", \"--help\"}) != \"outcome-judge\"")
	}
}
