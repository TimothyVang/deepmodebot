package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type InstallState struct {
	Clients          []string     `json:"clients"`
	AutoUpdate       bool         `json:"autoUpdate"`
	Version          *string      `json:"version,omitempty"`
	LastResult       *jsonx.Value `json:"lastResult,omitempty"`
	LastUpdate       *string      `json:"lastUpdate,omitempty"`
	PkgRoot          *string      `json:"pkgRoot,omitempty"`
	ExecutableSha256 *string      `json:"executableSha256,omitempty"`
	RuntimeSha256    *string      `json:"runtimeSha256,omitempty"`
}

type BinaryBackup struct {
	Destination string  `json:"destination,required"`
	Backup      *string `json:"backup"`
}

type UpgradeJournal struct {
	Previous InstallState   `json:"previous,required"`
	Binaries []BinaryBackup `json:"binaries,required"`
}

func installStatePath(h *Host, file string) string {
	return nativeJoin(deepmodebotHome(h), file)
}

func installReadState(h *Host) InstallState {
	raw, err := h.Fs.ReadText(installStatePath(h, "state.json"))
	if err != nil {
		return InstallState{}
	}
	v, err := jsonx.Decode[InstallState](raw)
	if err != nil {
		v = InstallState{}
	}
	return v
}

func installSaveJSON(h *Host, file, raw string) error {
	if err := h.Fs.MakeDirAll(deepmodebotHome(h)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	if err := h.Fs.WriteAtomic(installStatePath(h, file), []byte(prettyJSON(raw)+"\n")); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func installWriteState(h *Host, state InstallState) error {
	if err := installSaveJSON(h, "state.json", jsonx.Encode(state)); err != nil {
		return err
	}
	return nil
}

func installClearState(h *Host) {
	_ = h.Fs.Remove(installStatePath(h, "state.json"))
}

func installWriteJournal(h *Host, journal UpgradeJournal) error {
	if err := installSaveJSON(h, "upgrade-journal.json", jsonx.Encode(journal)); err != nil {
		return err
	}
	return nil
}

func installReadJournal(h *Host) (*UpgradeJournal, error) {
	raw, err := h.Fs.ReadText(installStatePath(h, "upgrade-journal.json"))
	if err != nil {
		if _, ok := err.(rt.Malformed); ok {
			return nil, UsageError{Message: "stream did not contain valid UTF-8"}
		}
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil, nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return nil, UsageError{Message: gateMapError(failure2.Kind)}
		}
	}
	journal, err := jsonx.Decode[UpgradeJournal](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, UsageError{Message: guardJSONError(raw, bad)}
	}
	return new(journal), nil
}

func installClearJournal(h *Host) error {
	if err := h.Fs.Remove(installStatePath(h, "upgrade-journal.json")); err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return UsageError{Message: gateMapError(failure2.Kind)}
		}
	}
	return nil
}

func installNowIso8601Ms(h *Host) string {
	stamp := traceIso(h.Clock.Wall())
	return stamp[:23] + "Z"
}

func installLog(h *Host, message string) {
	path := installStatePath(h, "update.log")
	_ = gapAppendLine(h, path, "["+installNowIso8601Ms(h)+"] "+message)
	body, err := h.Fs.ReadText(path)
	if err != nil {
		return
	}
	lines := rt.Split(body, "\n")
	if len(lines) > 600 {
		kept := slices.Clone(lines[(len(lines) - 500):len(lines)])
		_ = h.Fs.WriteText(path, strings.Join(kept, "\n"))
	}
}

const installStaleMs int64 = 1800000

func installLockStale(h *Host, path string, now int64) bool {
	raw, _ := h.Fs.ReadText(path)
	stamp := rt.Try(rt.ParseInt(rt.Trim(raw), int64(math.MaxInt64))).Option()
	if stamp != nil {
		return *stamp <= now-installStaleMs
	}
	meta, err := h.Fs.StatFollow(path)
	if err != nil {
		return false
	}
	return meta.Modified.Ns/1000000 <= now-installStaleMs
}

// The long-lived OS guard protects reclaiming the legacy timestamp file. Keep
// it open until the caller's deferred install_unlock, including on failures.
func installTakeTimestamp(h *Host, path string, now int64) bool {
	for attempt := range 2 {
		var out bool
		leave := func() (leave bool) {
			fd, err := h.Fs.Open(path, sys.OpenCreateNew)
			if err != nil {
				failure := err.(sys.IoError)
				if failure.Kind != sys.Exists || attempt != 0 || !installLockStale(h, path, now) {
					out = false
					return true
				}
				if err := h.Fs.Remove(path); err != nil {
					out = false
					return true
				}
				return false
			}
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			_ = h.Fs.WriteAll(fd, []byte(strconv.FormatInt(now, 10)))
			out = true
			return true
		}()
		if leave {
			return out
		}
	}
	return false
}

func installLock(h *Host) **sys.File {
	if err := h.Fs.MakeDirAll(deepmodebotHome(h)); err != nil {
		return nil
	}
	fd, err := h.Fs.Open(installStatePath(h, "upgrade.guard"), sys.OpenReadWriteCreateNoFollow)
	if err != nil {
		return nil
	}
	if err := h.Fs.Lock(fd, sys.TryLockExclusive); err != nil {
		_ = h.Fs.Close(fd)
		return nil
	}
	if !installTakeTimestamp(h, installStatePath(h, "update.lock"), h.Clock.Wall().Ns/1000000) {
		_ = h.Fs.Close(fd)
		return nil
	}
	return new(fd)
}

func installUnlock(h *Host, token *sys.File) {
	_ = h.Fs.Remove(installStatePath(h, "update.lock"))
	_ = h.Fs.Close(token)
}
