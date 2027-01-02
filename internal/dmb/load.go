package dmb

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const loadInside string = "DMB_LOAD_JOB"

const loadLookMs int64 = 500

type LoadHeld struct {
	Dir   string
	Fd    *sys.File
	Entry LoadEntry
}

func loadDirectory(h *Host) string {
	return nativeJoin(deepmodebotHome(h), "load")
}

func loadNowMs(h *Host) int {
	ns := h.Clock.Wall().Ns
	if ns < 0 {
		return 0
	}
	return int(ns) / 1000000
}

func loadFile(dir string, id, ext string) string {
	return nativeJoin(dir, id+"."+ext)
}

// Held while the list is read or changed, so decisions never overlap.
func loadTurn(h *Host, dir string) (_ *sys.File, err error) {
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return nil, err
	}
	fd, err := h.Fs.Open(nativeJoin(dir, "turn"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Close(fd)
		}
	}()
	if err := h.Fs.Lock(fd, sys.LockExclusive); err != nil {
		return nil, err
	}
	return fd, nil
}

func loadForget(h *Host, dir, id string) {
	_ = h.Fs.Remove(loadFile(dir, id, "json"))
	_ = h.Fs.Remove(loadFile(dir, id, "lock"))
}

func loadAlive(h *Host, path string) (bool, error) {
	fd, err := h.Fs.Open(path, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	subject := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive))
	if subject.Err == nil {
		return false, nil
	}
	errValue := subject.Err.(sys.IoError)
	if errValue.Kind != sys.WouldBlock {
		return false, errValue
	}
	return true, nil
}

// Every living command. Call it with the turn held; it clears what ended commands left behind.
func loadEntries(h *Host, dir string) ([]LoadEntry, error) {
	var found []LoadEntry
	v, err := h.Fs.List(dir)
	if err != nil {
		return nil, err
	}
	for _, file := range v {
		if !strings.HasSuffix(file.Name, ".lock") {
			continue
		}
		id := file.Name[:len(file.Name)-5]
		v2, err := loadAlive(h, nativeJoin(dir, file.Name))
		if err != nil {
			return nil, err
		}
		if !v2 {
			loadForget(h, dir, id)
			continue
		}
		raw, err := h.Fs.ReadText(loadFile(dir, id, "json"))
		if err != nil {
			continue
		}
		v3, err := jsonx.Decode[LoadEntry](raw)
		if err != nil {
			continue
		}
		found = append(found, v3)
	}
	return found, nil
}

func loadWrite(h *Host, dir string, entry LoadEntry) error {
	if err := h.Fs.WriteAtomic(loadFile(dir, entry.ID, "json"), []byte(jsonx.Encode(entry))); err != nil {
		return err
	}
	return nil
}

func loadID(h *Host) (string, error) {
	raw, err := h.Random.Bytes(16)
	if err != nil {
		return "", sys.ErrnoError(int32(5), "random numbers")
	}
	return hex.EncodeToString(rt.SHA256(raw))[:16], nil
}

func loadEnter(h *Host, dir string, machine int, kind string, cores int, who string) (_ LoadHeld, err error) {
	turn, err := loadTurn(h, dir)
	if err != nil {
		return LoadHeld{}, err
	}
	defer func() {
		_ = h.Fs.Close(turn)
	}()
	id, err := loadID(h)
	if err != nil {
		return LoadHeld{}, err
	}
	var share int
	if kind == loadAlone {
		share = machine
	} else {
		share = max(1, min(cores, loadBudget(machine)))
	}
	entry := LoadEntry{ID: id, Who: who, Kind: kind, Cores: share, Running: false, Since: loadNowMs(h)}
	fd, err := h.Fs.Open(loadFile(dir, id, "lock"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return LoadHeld{}, err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Close(fd)
		}
	}()
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		return LoadHeld{}, err
	}
	if err := loadWrite(h, dir, entry); err != nil {
		return LoadHeld{}, err
	}
	return LoadHeld{Dir: dir, Fd: fd, Entry: entry}, nil
}

func loadTryStart(h *Host, held *LoadHeld, machine int, busy float64) (bool, error) {
	turn, err := loadTurn(h, held.Dir)
	if err != nil {
		return false, err
	}
	defer func() {
		_ = h.Fs.Close(turn)
	}()
	v, err := loadEntries(h, held.Dir)
	if err != nil {
		return false, err
	}
	if !loadMayStart(held.Entry, v, machine, busy, loadNowMs(h)) {
		return false, nil
	}
	held.Entry.Running = true
	if err := loadWrite(h, held.Dir, held.Entry); err != nil {
		return false, err
	}
	return true, nil
}

func loadRelease(h *Host, held LoadHeld) {
	turn := rt.Try(loadTurn(h, held.Dir))
	_ = h.Fs.Close(held.Fd)
	loadForget(h, held.Dir, held.Entry.ID)
	if turn.Err == nil {
		_ = h.Fs.Close(turn.Value)
	}
}

// Waits until the command may start and says once that it waits.
func loadTake(h *Host, dir string, machine int, kind string, cores int, who string) (_ LoadHeld, err error) {
	held, err := loadEnter(h, dir, machine, kind, cores, who)
	if err != nil {
		return LoadHeld{}, err
	}
	defer func() {
		if err != nil {
			loadRelease(h, held)
		}
	}()
	told := false
	for {
		v, err := loadTryStart(h, &held, machine, loadBusy(h, loadLookMs))
		if err != nil {
			return LoadHeld{}, err
		}
		if v {
			break
		}
		if !told {
			told = true
			h.Stdio.Eprintln("load: " + held.Entry.Who + " waits for " + strconv.Itoa(held.Entry.Cores) + " cores (dmb load show)")
		}
		h.Clock.Sleep(time.Duration(loadLookMs) * time.Millisecond)
	}
	return held, nil
}

// Tells programs that split their own work how many cores this command holds.
func loadLimits(h *Host, held LoadHeld, cargoAlways bool) []string {
	vars := []string{loadInside + "=" + held.Entry.ID}
	for _, name := range []string{"CARGO_BUILD_JOBS", "RUST_TEST_THREADS", "RAYON_NUM_THREADS"} {
		if cargoAlways && name == "CARGO_BUILD_JOBS" || h.Env.Var(name) == nil {
			vars = append(vars, name+"="+strconv.Itoa(held.Entry.Cores))
		}
	}
	return vars
}

func loadCores(vars []string) int {
	for _, pair := range vars {
		if strings.HasPrefix(pair, "CARGO_BUILD_JOBS=") {
			v, err := rt.ParseCount(pair[17:len(pair)])
			if err != nil {
				v = math.MaxInt
			}
			return v
		}
	}
	return math.MaxInt
}

// Counts this whole process as one heavy command until it ends. Work goes on uncounted when the list is unusable.
func loadHoldForProcess(h *Host, who string) []string {
	if h.Env.Var(loadInside) != nil {
		return []string{}
	}
	machine := h.Tasks.Width()
	held, err := loadTake(h, loadDirectory(h), machine, loadNormal, max(1, machine/4), who)
	if err != nil {
		failure := err.(sys.IoError)
		h.Stdio.Eprintln("load: running uncounted: " + gateMapError(failure.Kind))
		return []string{}
	}
	vars := loadLimits(h, held, true)
	held.Fd.Number()
	return vars
}

// The environment of this process with `extra` set in it.
func loadEnv(h *Host, extra []string) []string {
	var vars []string
	var set rt.Set[string]
	for _, pair := range extra {
		v, _ := rt.At(rt.Split(pair, "="), 0)
		set.Insert(v)
	}
	for _, entry := range h.Env.Entries() {
		key, err := rt.Text(entry.Key)
		if err != nil {
			continue
		}
		value, err := rt.Text(entry.Value)
		if err != nil {
			continue
		}
		if !set.Has(key) {
			vars = append(vars, key+"="+value)
		}
	}
	for _, pair2 := range extra {
		vars = append(vars, pair2)
	}
	return vars
}
