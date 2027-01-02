package dmb

import (
	"slices"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// `.deepmodebot/world.json`: how to start, probe and reset copies of the app.
type WorldSettings struct {
	Slots        uint16  `json:"slots,required"`
	Port         uint16  `json:"port,required"`
	Start        string  `json:"start,required"`
	Ready        *string `json:"ready"`
	ReadySeconds int     `json:"ready_seconds"`
	Reset        *string `json:"reset"`
	Live         bool    `json:"live"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *WorldSettings) SetDefaults() {
	v.ReadySeconds = 60
}

type WorldPool struct {
	Root     string
	Dir      string
	Settings WorldSettings
}

type WorldLease struct {
	Copy WorldCopy
	Lock *sys.File
}

type WorldSlot struct {
	Slot uint16
	Port uint16
	Runs bool
	Lent bool
}

// The path of an address on this machine, or None when it points elsewhere.
func worldAddress(url string) *string {
	if !strings.HasPrefix(url, "http://") {
		return nil
	}
	rest := url[7:len(url)]
	slash, ok := rt.Find(rest, "/")
	if !ok {
		slash = len(rest)
	}
	host := rest[:slash]
	v, ok2 := rt.Find(host, ":")
	if !ok2 {
		v = len(host)
	}
	name := host[:v]
	if name != "127.0.0.1" && name != "localhost" {
		return nil
	}
	var v2 string
	if slash < len(rest) {
		v2 = rest[slash:len(rest)]
	} else {
		v2 = "/"
	}
	return new(v2)
}

func worldParse(text string) (WorldSettings, error) {
	value, err := jsonx.Decode[jsonx.Value](text)
	if err != nil {
		return WorldSettings{}, UsageError{Message: "the file is not valid JSON"}
	}
	if !value.IsObject() {
		return WorldSettings{}, UsageError{Message: "expected a JSON object"}
	}
	keys := value.Keys()
	known := []string{"slots", "port", "start", "ready", "ready_seconds", "reset", "live"}
	needed := []string{"slots", "port", "start"}
	var given []string
	for i := range len(keys) {
		key := keys[i]
		if !slices.Contains(known, key) {
			return WorldSettings{}, UsageError{Message: "unknown field `" + key + "`, expected one of `" + strings.Join(known, "`, `") + "`"}
		}
		given = append(given, key)
	}
	for _, name := range needed {
		if !slices.Contains(given, name) {
			return WorldSettings{}, UsageError{Message: "missing field `" + name + "`"}
		}
	}
	settings, err := jsonx.Decode[WorldSettings](text)
	if err != nil {
		return WorldSettings{}, UsageError{Message: "a field has the wrong type"}
	}
	if settings.Slots == 0 {
		return WorldSettings{}, UsageError{Message: "slots must be at least 1"}
	}
	if settings.Port < 1024 || uint32(settings.Port)+uint32(settings.Slots)-1 > 65535 {
		return WorldSettings{}, UsageError{Message: "the ports must be between 1024 and 65535"}
	}
	if settings.Slots > 1 && !strings.Contains(settings.Start, "{port}") {
		return WorldSettings{}, UsageError{Message: "start must contain {port}, or all copies would use the same one"}
	}
	if settings.Ready != nil && worldAddress(*settings.Ready) == nil {
		return WorldSettings{}, UsageError{Message: "ready must be an http:// address on 127.0.0.1 or localhost"}
	}
	return settings, nil
}

func worldOpen(h *Host, at string) (WorldPool, error) {
	root, err := realPath(h, at)
	if err != nil {
		failure := err.(sys.IoError)
		return WorldPool{}, UsageError{Message: at + ": " + gateMapError(failure.Kind)}
	}
	path := nativeJoin(nativeJoin(root, ".deepmodebot"), "world.json")
	text, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return WorldPool{}, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		default:
			return WorldPool{}, UsageError{Message: path + ": the file is not text"}
		}
	}
	settings, err := worldParse(text)
	if err != nil {
		failure := err.(UsageError)
		return WorldPool{}, UsageError{Message: path + ": " + failure.Message}
	}
	scratch, err := scratchDir(h, root)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return WorldPool{}, UsageError{Message: gateMapError(failure.Kind)}
		case DbError:
			return WorldPool{}, UsageError{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	dir := nativeJoin(scratch, "world")
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return WorldPool{}, UsageError{Message: dir + ": " + gateMapError(failure.Kind)}
	}
	return WorldPool{Root: root, Dir: dir, Settings: settings}, nil
}

func worldCopy(pool WorldPool, slot uint16) WorldCopy {
	return WorldCopy{Root: pool.Root, Dir: pool.Dir, Settings: pool.Settings, Slot: slot, Port: pool.Settings.Port + slot}
}

// The lock that lends a copy, or None while another command holds it.
func worldTryLock(h *Host, copyValue WorldCopy) (**sys.File, error) {
	path := worldFile(copyValue, "lock")
	fd, err := h.Fs.Open(path, sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	subject := rt.TryUnit(h.Fs.Lock(fd, sys.TryLockExclusive))
	if subject.Err == nil {
		return new(fd), nil
	}
	errValue := subject.Err.(sys.IoError)
	_ = h.Fs.Close(fd)
	if errValue.Kind != sys.WouldBlock {
		return nil, UsageError{Message: path + ": " + gateMapError(errValue.Kind)}
	}
	return nil, nil
}

// A copy nobody uses, one that already runs if possible.
func worldFree(h *Host, pool WorldPool) (*WorldLease, error) {
	var order []uint16
	var idle []uint16
	for slot := range pool.Settings.Slots {
		if worldAnswers(h, worldCopy(pool, slot)) {
			order = append(order, slot)
		} else {
			idle = append(idle, slot)
		}
	}
	for _, slot := range idle {
		order = append(order, slot)
	}
	for _, slot2 := range order {
		copyValue := worldCopy(pool, slot2)
		v, err := worldTryLock(h, copyValue)
		if err != nil {
			return nil, err
		}
		if v != nil {
			return new(WorldLease{Copy: copyValue, Lock: *v}), nil
		}
	}
	return nil, nil
}

// Waits for a free copy and puts it into the wanted world. The copy is lent until the lock closes.
func worldLend(h *Host, pool WorldPool, world string) (WorldLease, error) {
	told := false
	for {
		v, err := worldFree(h, pool)
		if err != nil {
			return WorldLease{}, err
		}
		if v != nil {
			subject := rt.TryUnit(worldPrepare(h, v.Copy, world, v.Lock))
			if subject.Err == nil {
				return WorldLease{Copy: v.Copy, Lock: v.Lock}, nil
			}
			errorValue := subject.Err.(UsageError)
			_ = h.Fs.Close(v.Lock)
			return WorldLease{}, errorValue
		}
		if !told {
			h.Stdio.Eprintln("world: all copies are lent, waiting for one")
			told = true
		}
		h.Clock.Sleep(time.Duration(200) * time.Millisecond)
	}
}

func worldSlots(h *Host, pool WorldPool) ([]WorldSlot, error) {
	var out []WorldSlot
	for slot := range pool.Settings.Slots {
		copyValue := worldCopy(pool, slot)
		var lent bool
		v, err := worldTryLock(h, copyValue)
		if err != nil {
			return nil, err
		}
		if v != nil {
			_ = h.Fs.Close(*v)
			lent = false
		} else {
			lent = true
		}
		out = append(out, WorldSlot{Slot: slot, Port: copyValue.Port, Runs: worldAnswers(h, copyValue), Lent: lent})
	}
	return out, nil
}

// Ends the copies no test uses: how many ended and how many are still lent.
func worldStopAll(h *Host, pool WorldPool) (int, int, error) {
	ended := 0
	lent := 0
	for slot := range pool.Settings.Slots {
		copyValue := worldCopy(pool, slot)
		v, err := worldTryLock(h, copyValue)
		if err != nil {
			return 0, 0, err
		}
		if v != nil {
			stopped := rt.Try(worldStop(h, copyValue))
			_ = h.Fs.Close(*v)
			if stopped.Err == nil {
				if stopped.Value {
					ended++
				}
			} else {
				errorValue := stopped.Err.(UsageError)
				return 0, 0, errorValue
			}
		} else {
			lent++
		}
	}
	return ended, lent, nil
}

func worldRefusal(text string) string {
	subject := rt.Try(worldParse(text))
	if subject.Err == nil {
		return ""
	}
	errorValue := subject.Err.(UsageError)
	return errorValue.Message
}
