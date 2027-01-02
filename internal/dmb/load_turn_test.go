package dmb

import (
	"testing"
)

func Test_LoadTurn_LoadSharesCoresUpToTheBudgetInOrder(t *testing.T) {
	list := []LoadEntry{loadTestEntry("a", loadNormal, 8, true, 1), loadTestEntry("b", loadNormal, 8, true, 2), loadTestEntry("c", loadNormal, 8, false, 3), loadTestEntry("d", loadNormal, 8, false, 4)}
	if loadTestNext(list, 0.5, 5) != "c" {
		t.Fatal("assert failed: loadTestNext(list, 0.5, 5) != \"c\"")
	}
	list[2].Running = true
	if loadTestNext(list, 0.75, 5) != "" {
		t.Fatal("assert failed: loadTestNext(list, 0.75, 5) != \"\"")
	}
	list = append(list, loadTestEntry("small", loadNormal, 4, false, 5))
	if loadTestNext(list, 0.75, 6) != "small" {
		t.Fatal("assert failed: loadTestNext(list, 0.75, 6) != \"small\"")
	}
	if loadTestNext(list, 0.75, 4+loadPatienceMs) != "" {
		t.Fatal("assert failed: loadTestNext(list, 0.75, 4 + loadPatienceMs) != \"\"")
	}
}

func Test_LoadTurn_ABusyMachineSlowsHeavyWorkButNeverStopsIt(t *testing.T) {
	list := []LoadEntry{loadTestEntry("a", loadNormal, 12, true, 1), loadTestEntry("b", loadNormal, 8, false, 2), loadTestEntry("c", loadNormal, 4, false, 3)}
	if loadTestNext(list, 0.3, 4) != "b" {
		t.Fatal("assert failed: loadTestNext(list, 0.3, 4) != \"b\"")
	}
	if loadTestNext(list, 1.0, 4) != "c" {
		t.Fatal("assert failed: loadTestNext(list, 1.0, 4) != \"c\"")
	}
	if loadTestNext([]LoadEntry{loadTestEntry("a", loadNormal, 4, true, 1), loadTestEntry("b", loadNormal, 8, false, 2)}, 1.0, 3) != "b" {
		t.Fatal("assert failed: loadTestNext([]LoadEntry{loadTestEntry(\"a\", loadNormal, 4, true, 1), loadTestEntry(\"b\", loadNormal, 8, false, 2)}, 1.0, 3) != \"b\"")
	}
	if loadTestNext([]LoadEntry{loadTestEntry("big", loadNormal, 28, false, 1)}, 1.0, 2) != "big" {
		t.Fatal("assert failed: loadTestNext([]LoadEntry{loadTestEntry(\"big\", loadNormal, 28, false, 1)}, 1.0, 2) != \"big\"")
	}
}

func Test_LoadTurn_ALandingStartsFirstAndBesideRunningWork(t *testing.T) {
	if loadTestNext([]LoadEntry{loadTestEntry("a", loadNormal, 28, true, 1), loadTestEntry("b", loadNormal, 4, false, 2), loadTestEntry("land", loadLanding, 8, false, 9)}, 1.0, 10) != "land" {
		t.Fatal("assert failed: loadTestNext([]LoadEntry{loadTestEntry(\"a\", loadNormal, 28, true, 1), loadTestEntry(\"b\", loadNormal, 4, false, 2), loadTestEntry(\"land\", loadLanding, 8, false, 9)}, 1.0, 10) != \"land\"")
	}
	if loadTestNext([]LoadEntry{loadTestEntry("one", loadLanding, 8, true, 1), loadTestEntry("two", loadLanding, 8, false, 2), loadTestEntry("three", loadLanding, 8, false, 3)}, 0.2, 4) != "two" {
		t.Fatal("assert failed: loadTestNext([]LoadEntry{loadTestEntry(\"one\", loadLanding, 8, true, 1), loadTestEntry(\"two\", loadLanding, 8, false, 2), loadTestEntry(\"three\", loadLanding, 8, false, 3)}, 0.2, 4) != \"two\"")
	}
}

func Test_LoadTurn_AMeasurementWaitsForSilenceAndKeepsIt(t *testing.T) {
	list := []LoadEntry{loadTestEntry("a", loadNormal, 4, true, 1), loadTestEntry("measure", loadAlone, 32, false, 2), loadTestEntry("b", loadNormal, 1, false, 3)}
	if loadTestNext(list, 0.1, 4) != "" {
		t.Fatal("assert failed: loadTestNext(list, 0.1, 4) != \"\"")
	}
	rest := []LoadEntry{loadTestEntry("measure", loadAlone, 32, false, 2), loadTestEntry("b", loadNormal, 1, false, 3)}
	if loadTestNext(rest, 0.1, 4) != "measure" {
		t.Fatal("assert failed: loadTestNext(rest, 0.1, 4) != \"measure\"")
	}
	rest[0].Running = true
	rest = append(rest, loadTestEntry("land", loadLanding, 8, false, 5))
	if loadTestNext(rest, 0.1, 6) != "" {
		t.Fatal("assert failed: loadTestNext(rest, 0.1, 6) != \"\"")
	}
}

func Test_LoadTurn_ASmallMachineStillRunsEverything(t *testing.T) {
	for machine := 1; machine < 5; machine++ {
		for _, kind := range []string{loadNormal, loadLanding, loadAlone} {
			me := loadTestEntry("a", kind, loadBudget(machine), false, 1)
			if !loadMayStart(me, []LoadEntry{me}, machine, 1.0, 2) {
				t.Fatal("assert failed: !loadMayStart(me, []LoadEntry{me}, machine, 1.0, 2)")
			}
		}
	}
}
