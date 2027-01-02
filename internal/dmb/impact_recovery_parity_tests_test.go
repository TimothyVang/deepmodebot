package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Build once and execute as a real health probe in each isolated deployment.
const recoverFixture string = `package main

import (
	"fmt"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	target := os.Args[1]
	if strings.HasSuffix(target, "failed.txt") {
		os.Exit(1)
	}
	text, err := os.ReadFile(target)
	if err != nil {
		os.Exit(2)
	}
	bad := string(text) == "bad"
	if bad && strings.HasSuffix(target, "tamper.txt") && os.WriteFile("old.txt", []byte("tampered"), 0o644) != nil {
		os.Exit(3)
	}
	value := 1
	if bad || strings.HasSuffix(target, "unhealthy.txt") {
		value = 10
	}
	fmt.Printf("{\"value\":%d}\n", value)
}
`

func recoverParityCase(h *Host, parent string, probe, name string) error {
	root := nativeJoin(parent, name)
	if err := freezeNewDir(h, root); err != nil {
		return err
	}
	target := nativeJoin(root, name+".txt")
	deploy := nativeJoin(root, "new.txt")
	if err := h.Fs.WriteText(target, "good"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(nativeJoin(root, "old.txt"), "good"); err != nil {
		return err
	}
	var v string
	if name == "healthy" {
		v = "acceptable"
	} else {
		v = "bad"
	}
	if err := h.Fs.WriteText(deploy, v); err != nil {
		return err
	}
	var duration string
	if name == "healthy" {
		duration = "2"
	} else {
		duration = "6"
	}
	digest, err := recoverAction(h, root, []string{"recovery", "approve", "--target", name + ".txt", "--deploy", "new.txt", "--rollback", "old.txt", "--probe", probe, "--output", "plan.json", "--duration", duration, "--interval", "3", "--threshold", "5", "--baseline-max", "2", "--expires", rt.ShowFloat(boardNow(h) + 30.0)})
	if err != nil {
		return err
	}
	receipt := target + ".recovery-" + digest + ".json"
	run := []string{"recovery", "run", "--approval", "plan.json", "--digest", digest}
	if name == "locked" {
		wrong := []string{"recovery", "run", "--approval", "plan.json", "--digest", "0000000000000000000000000000000000000000000000000000000000000000"}
		result := rt.Try(recoverAction(h, root, wrong))
		if result.Err == nil {
			panic("assert failed: result.Err == nil")
		}
		failure, ok := result.Err.(UsageError)
		if !(ok && failure.Message == "approval digest mismatch") {
			panic("assert failed: !(ok && failure.Message == \"approval digest mismatch\")")
		}
		if err := freezeNewDir(h, target+".recovery-lock"); err != nil {
			return err
		}
		result2 := rt.Try(recoverAction(h, root, run))
		if result2.Err == nil {
			panic("assert failed: result2.Err == nil")
		}
		failure2, ok2 := result2.Err.(UsageError)
		if !(ok2 && failure2.Message == "cannot acquire target lock") {
			panic("assert failed: !(ok2 && failure2.Message == \"cannot acquire target lock\")")
		}
		v2, err := h.Fs.ReadText(target)
		if err != nil {
			return err
		}
		if !(v2 == "good" && !fileExists(h, receipt)) {
			panic("assert failed: !(v2 == \"good\" && !fileExists(h, receipt))")
		}
		return nil
	}
	if name == "drift" {
		if err := h.Fs.WriteText(deploy, "changed"); err != nil {
			return err
		}
	}
	start := h.Clock.Now()
	outcome := rt.Try(recoverAction(h, root, run))
	elapsed := h.Clock.Now() - start
	stored, err := h.Fs.ReadText(receipt)
	if err != nil {
		return err
	}
	record, err := jsonx.Parse(stored)
	if err != nil {
		return err
	}
	state := boardDisplay(record, "state", "")
	current, err := h.Fs.ReadText(target)
	if err != nil {
		return err
	}
	if name == "regression" || name == "healthy" {
		var result3 string
		if outcome.Err == nil {
			result3 = outcome.Value
		} else {
			errValue := outcome.Err.(UsageError)
			return errValue
		}
		v3, err := jsonx.Parse(result3)
		if err != nil {
			return err
		}
		if !evalJSONEqual(v3, record) {
			panic("assert failed: !evalJSONEqual(v3, record)")
		}
		v4, ok3 := record.Get("baseline")
		if !ok3 {
			return rt.NotFound{}
		}
		if !rt.Equal(v4.AsInt64(), new(int64(1))) {
			panic("assert failed: !rt.Equal(v4.AsInt64(), new(int64(1)))")
		}
		if name == "healthy" {
			if !(state == "healthy" && elapsed >= 2000000000 && current == "acceptable") {
				panic("assert failed: !(state == \"healthy\" && elapsed >= 2000000000 && current == \"acceptable\")")
			}
		} else {
			if state != "rolled_back" {
				panic("assert failed: state != \"rolled_back\"")
			}
			v5, ok4 := record.Get("observed")
			if !ok4 {
				return rt.NotFound{}
			}
			if !rt.Equal(v5.AsInt64(), new(int64(10))) {
				panic("assert failed: !rt.Equal(v5.AsInt64(), new(int64(10)))")
			}
			if current != "good" {
				panic("assert failed: current != \"good\"")
			}
			if rt.Try(recoverAction(h, root, run)).Err == nil {
				panic("assert failed: rt.Try(recoverAction(h, root, run)).Err == nil")
			}
			v6, err := h.Fs.ReadText(receipt)
			if err != nil {
				return err
			}
			if v6 != stored {
				panic("assert failed: v6 != stored")
			}
		}
		return nil
	}
	var expected string
	switch name {
	case "drift":
		expected = "deploy drifted"
	case "tamper":
		expected = "rollback drifted"
	case "unhealthy":
		expected = "baseline is not healthy"
	case "failed":
		expected = "health probe failed"
	default:
		return UsageError{Message: "unknown recovery fixture"}
	}
	if outcome.Err == nil {
		return UsageError{Message: "expected " + expected}
	}
	errValue := outcome.Err.(UsageError)
	if !(errValue.Message == expected && state == "error") {
		panic("assert failed: !(errValue.Message == expected && state == \"error\")")
	}
	var v5 string
	if name == "tamper" {
		v5 = "bad"
	} else {
		v5 = "good"
	}
	if current != v5 {
		panic("assert failed: current != v5")
	}
	return nil
}

func Test_ImpactRecoveryParityTests_ImpactRecoveryParityRunsRealProbesForRegressionMonitoringDriftLockingAndFailedBaselines(t *testing.T) {
	h := &Host{}
	h.Fs = sys.SystemFs()
	h.Process = sys.SystemProcess()
	h.Env = sys.SystemEnv()
	h.Clock = sys.LiveClock()
	h.Random = sys.LiveRandom()
	root, err := rvFixtureRoot(h)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		f2pCleanup(h, root)
	}()
	probe, err := rvFixtureBuild(h, root, recoverFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"regression", "healthy", "drift", "tamper", "locked", "unhealthy", "failed"} {
		if err := recoverParityCase(h, root, probe, name); err != nil {
			t.Fatal(err)
		}
		plan := nativeJoin(nativeJoin(root, name), "plan.json")
		v, err := h.Fs.ReadText(plan)
		if err != nil {
			t.Fatal(err)
		}
		v2, err := jsonx.Parse(v)
		if err != nil {
			t.Fatal(err)
		}
		paths, ok := v2.Get("paths")
		if !ok {
			t.Fatal(rt.NotFound{})
		}
		v4 := boardDisplay(paths, "target", "")
		v3, err := recoverPath(h, nativeJoin(root, name), name+".txt")
		if err != nil {
			t.Fatal(err)
		}
		if v4 != v3 {
			t.Fatal("assert failed: v4 != v3")
		}
	}
}
