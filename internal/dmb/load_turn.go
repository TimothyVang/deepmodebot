package dmb

import (
	"strings"
)

// How long smaller work may pass a command that needs more cores than are free.
const loadPatienceMs int = 300000

const loadNormal string = "normal"

const loadLanding string = "landing"

const loadAlone string = "alone"

type LoadEntry struct {
	ID      string `json:"id,required"`
	Who     string `json:"who,required"`
	Kind    string `json:"kind,required"`
	Cores   int    `json:"cores,required"`
	Running bool   `json:"running,required"`
	Since   int    `json:"since,required"`
}

// Cores that normal work may hold together. The rest keeps the machine usable.
func loadBudget(machine int) int {
	return max(1, machine-machine/8)
}

// Cores that heavy commands may always hold, however busy other programs keep the machine.
func loadFloor(machine int) int {
	return max(1, machine*3/8)
}

// Other programs share the processor with new work, so their load counts half.
func loadFits(cores int, held, machine int, busy float64) bool {
	outside := busy*float64(machine) - float64(held)
	var counted float64
	if outside > 0.0 {
		counted = outside / 2.0
	} else {
		counted = 0.0
	}
	return held == 0 || held+cores <= loadFloor(machine) || float64(held+cores)+counted <= float64(loadBudget(machine))
}

func loadBefore(a, b LoadEntry) bool {
	return a.Since < b.Since || a.Since == b.Since && a.ID < b.ID
}

type LoadRunning struct {
	All     int
	Landing int
	Alone   bool
}

type LoadQueued struct {
	Landing      bool
	LandingAhead bool
	AloneAhead   bool
}

func loadHeld(entries []LoadEntry) LoadRunning {
	held := LoadRunning{}
	for _, entry := range entries {
		if !entry.Running {
			continue
		}
		held.All += entry.Cores
		if entry.Kind == loadLanding {
			held.Landing += entry.Cores
		}
		if entry.Kind == loadAlone {
			held.Alone = true
		}
	}
	return held
}

func loadWaiting(me LoadEntry, entries []LoadEntry) LoadQueued {
	waiting := LoadQueued{}
	for _, entry := range entries {
		if entry.Running {
			continue
		}
		ahead := loadBefore(entry, me)
		if entry.Kind == loadLanding {
			waiting.Landing = true
			waiting.LandingAhead = waiting.LandingAhead || ahead
		}
		if entry.Kind == loadAlone && ahead {
			waiting.AloneAhead = true
		}
	}
	return waiting
}

func loadFirstInLine(me LoadEntry, entries []LoadEntry, held, machine int, busy float64, now int) bool {
	for _, other := range entries {
		if other.Running || other.Kind != loadNormal || !loadBefore(other, me) {
			continue
		}
		var waited int
		if now > other.Since {
			waited = now - other.Since
		} else {
			waited = 0
		}
		if loadFits(other.Cores, held, machine, busy) || waited >= loadPatienceMs {
			return false
		}
	}
	return true
}

func loadMayStart(me LoadEntry, entries []LoadEntry, machine int, busy float64, now int) bool {
	held := loadHeld(entries)
	if held.Alone {
		return false
	}
	waiting := loadWaiting(me, entries)
	if me.Kind == loadLanding {
		return !waiting.LandingAhead && (held.Landing == 0 || held.Landing+me.Cores <= machine/2)
	}
	if waiting.Landing || waiting.AloneAhead {
		return false
	}
	if me.Kind == loadAlone {
		return held.All == 0
	}
	return loadFits(me.Cores, held.All, machine, busy) && loadFirstInLine(me, entries, held.All, machine, busy, now)
}

func loadTestEntry(id, kind string, cores int, running bool, since int) LoadEntry {
	return LoadEntry{ID: id, Who: id, Kind: kind, Cores: cores, Running: running, Since: since}
}

func loadTestNext(entries []LoadEntry, busy float64, now int) string {
	var names []string
	for _, me := range entries {
		if !me.Running && loadMayStart(me, entries, 32, busy, now) {
			names = append(names, me.ID)
		}
	}
	return strings.Join(names, ",")
}

func loadOrder(a, b LoadEntry) int {
	if a.Running != b.Running {
		if a.Running {
			return -1
		}
		return 1
	}
	if a.Since == b.Since {
		return 0
	}
	if a.Since < b.Since {
		return -1
	}
	return 1
}
