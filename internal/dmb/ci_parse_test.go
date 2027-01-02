package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_CiParse_CIYAMLPreservesShellCommentsAndFoldsOnlyRequestedRunBlocks(t *testing.T) {
	yaml := `name: "Unit #1" # title
jobs:
  build: # job
    inputs:
      - 'app #1' # path
    steps:
      - name: first
        run: |-
          one
            two

      - run: > # join
          hello
          world

          next
        allow-zero-tests: TRUE # flag
      - run: echo ok # shell
`
	wf := ciParse(yaml)
	if err := ciValidate(wf); err != nil {
		t.Fatal(err)
	}
	job, ok := wf.Jobs.GetClone("build")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !(wf.Name == "Unit #1" && job.Inputs[0] == "app #1" && len(job.Steps) == 3) {
		t.Fatal("assert failed: !(wf.Name == \"Unit #1\" && job.Inputs[0] == \"app #1\" && len(job.Steps) == 3)")
	}
	if !(job.Steps[0].Name == "first" && job.Steps[0].Run == "one\n  two") {
		t.Fatal("assert failed: !(job.Steps[0].Name == \"first\" && job.Steps[0].Run == \"one\\n  two\")")
	}
	if !(job.Steps[1].Run == "hello world\nnext" && job.Steps[1].AllowZeroTests) {
		t.Fatal("assert failed: !(job.Steps[1].Run == \"hello world\\nnext\" && job.Steps[1].AllowZeroTests)")
	}
	if job.Steps[2].Run != "echo ok # shell" {
		t.Fatal("assert failed: job.Steps[2].Run != \"echo ok # shell\"")
	}
}

func Test_CiParse_CIValidatesCommandPresenceAndExplicitSoftFailPolicy(t *testing.T) {
	invalid := `jobs:
  lint:
    steps:
      - run: lint
        continue-on-error: true
`
	if rt.TryUnit(ciValidate(ciParse(invalid))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ciValidate(ciParse(invalid))).Err == nil")
	}
	if rt.TryUnit(ciValidate(ciParse("jobs:\n  a:\n    steps:\n      - name: empty"))).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(ciValidate(ciParse(\"jobs:\\n  a:\\n    steps:\\n      - name: empty\"))).Err == nil")
	}
	if err := ciValidate(ciParse("allow-soft-fail: true\n" + invalid)); err != nil {
		t.Fatal(err)
	}
	if err := ciValidate(ciParse(`jobs:
  lint:
    allow-soft-fail: true
    steps:
      - run: lint
        continue-on-error: true`)); err != nil {
		t.Fatal(err)
	}
}

func Test_CiParse_CIRejectsInvalidTimeoutsAndSeparatesTimedCacheEntries(t *testing.T) {
	steps := "    steps:\n      - run: echo hello"
	prefixValue := "jobs:\n  check:\n    timeout-minutes: "
	for _, value := range []string{"", "0", "-1", "0.5", "forever", "307445735"} {
		if rt.TryUnit(ciValidate(ciParse(prefixValue+value+"\n"+steps))).Err == nil {
			t.Fatal("assert failed: rt.TryUnit(ciValidate(ciParse(prefixValue + value + \"\\n\" + steps))).Err == nil")
		}
	}
	wf := ciParse(prefixValue + "2 # minutes\n" + steps)
	if err := ciValidate(wf); err != nil {
		t.Fatal(err)
	}
	job, ok := wf.Jobs.GetClone("check")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(job.TimeoutMinutes, new(2)) {
		t.Fatal("assert failed: !rt.Equal(job.TimeoutMinutes, new(2))")
	}
	plain := ciParse("jobs:\n  check:\n" + steps)
	v2 := ciJobDebug(job)
	v, ok2 := plain.Jobs.GetClone("check")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 == ciJobDebug(v) {
		t.Fatal("assert failed: v2 == ciJobDebug(v)")
	}
}

func Test_CiParse_CIWavesSortReadyJobsAndRejectUnknownOrCircularPrerequisites(t *testing.T) {
	wf := ciParse(`jobs:
  b:
  a:
  c:
    needs: [a, 'b']
  d:
    needs:
      - c`)
	waves, err := ciWaves(wf.Jobs)
	if err != nil {
		t.Fatal(err)
	}
	if !(len(waves) == 3 && len(waves[0]) == 2 && waves[0][0] == "a" && waves[0][1] == "b") {
		t.Fatal("assert failed: !(len(waves) == 3 && len(waves[0]) == 2 && waves[0][0] == \"a\" && waves[0][1] == \"b\")")
	}
	if !(waves[1][0] == "c" && waves[2][0] == "d") {
		t.Fatal("assert failed: !(waves[1][0] == \"c\" && waves[2][0] == \"d\")")
	}
	cycle := ciParse(`jobs:
  a:
    needs: b
  b:
    needs: a`)
	unknown := ciParse("jobs:\n  a:\n    needs: absent")
	if rt.Try(ciWaves(cycle.Jobs)).Err == nil {
		t.Fatal("assert failed: rt.Try(ciWaves(cycle.Jobs)).Err == nil")
	}
	if rt.Try(ciWaves(unknown.Jobs)).Err == nil {
		t.Fatal("assert failed: rt.Try(ciWaves(unknown.Jobs)).Err == nil")
	}
}
