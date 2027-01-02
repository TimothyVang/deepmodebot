package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const simRel string = ".deepmodebot/sim.json"

const simShards string = ".deepmodebot/sim/shards"

const simPaper string = "https://arxiv.org/abs/2611.18856"

const simInitValue string = "Run `dmb sim init` and record harness edits."

const simRecordValue string = "Run `dmb sim read`, `dmb sim propose` before evaluating, then `dmb sim record` with the evolve-set outcome."

const simRestore string = "Restore the store from git."

type SimArgs struct {
	Cmd           string
	Root          string
	Force         bool
	AsJSON        bool
	Role          string
	Fmt           string
	Problem       *string
	RootCause     *string
	What          string
	Files         []string
	Predicted     []string
	Domain        string
	Benchmark     string
	Policy        string
	RoundNum      int64
	Sample        string
	Split         string
	ProposalID    *string
	Accepted      bool
	Fixed         *[]string
	Missed        *[]string
	Passed        *int64
	Total         *int64
	CheckCmd      *string
	Source        *string
	Dest          *string
	Into          string
	SourceArm     string
	Mode          string
	Staged        bool
	Advisory      bool
	Base          *string
	ExplicitFiles bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *SimArgs) SetDefaults() {
	v.Cmd = "check"
	v.Root = "."
	v.Role = "proposer"
	v.Fmt = "prompt"
	v.RoundNum = 1
	v.Sample = "s1"
	v.Split = "evolve"
	v.Accepted = true
	v.Mode = "full"
}

func simFinding(rule string, level RuleSeverity, file string, message, fix string) SlopFinding {
	var severity string
	switch level {
	case RuleSeverityP0:
		severity = "P0"
	case RuleSeverityP1:
		severity = "P1"
	case RuleSeverityP2:
		severity = "P2"
	}
	return SlopFinding{Severity: severity, Rule: rule, File: file, Line: 1, Message: message, Fix: fix}
}

func simEmpty(carried jsonx.Value) jsonx.Value {
	v, err := jsonx.Parse(`{"aliases":{},"carried_from":` + jsonx.Encode(carried) + `,"next_id":1,"paper":"` + simPaper + `","problems":[],"schema_version":1}`)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func simLoadOrEmpty(h *Host, root string) (SimStore, error) {
	store, err := simLoad(h, root, SimSourceDisk{})
	if err != nil {
		failure := err.(SimError)
		return SimStore{}, UsageError{Message: failure.Message}
	}
	found := store
	if found == nil {
		found = new(SimStore{Value: simEmpty(jsonx.Value{}), Sha: "empty"})
	}
	return *found, nil
}

func simDir(h *Host, path, label string) error {
	if result := rt.Try(h.Fs.Lstat(path)); result.Err == nil && result.Value.Kind == sys.KindSymlink {
		return UsageError{Message: "refusing symlinked " + label + " directory: " + path}
	}
	if err := h.Fs.MakeDirAll(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func simScratch(h *Host, root string) (string, error) {
	scratch := nativeJoin(simMain(h, root), ".scratch")
	if err := simDir(h, scratch, "scratch"); err != nil {
		return "", err
	}
	ignore := nativeJoin(scratch, ".gitignore")
	if rt.Try(h.Fs.Lstat(ignore)).Err != nil {
		_ = h.Fs.WriteAtomic(ignore, []byte("*\n"))
	}
	dir := nativeJoin(scratch, "sim")
	if err := simDir(h, dir, "SIM scratch"); err != nil {
		return "", err
	}
	if err := simDir(h, nativeJoin(dir, "proposals"), "SIM proposals"); err != nil {
		return "", err
	}
	return dir, nil
}

// Stable object order keeps Rust and Blood read receipts interchangeable.
func simJSON(value jsonx.Value) string {
	var parts []string
	if value.IsObject() {
		fields := decisionFields(value)
		names := slices.Clone(fields.Keys())
		rt.Sort(names)
		for _, key := range names {
			found := fields.Lookup(key)
			if found == nil {
				continue
			}
			var item jsonx.Value = *found
			parts = append(parts, jsonx.Encode(key)+":"+simJSON(item))
		}
		return "{" + strings.Join(parts, ",") + "}"
	}
	if value.IsList() {
		items := value.Items()
		for i := range len(items) {
			parts = append(parts, simJSON(items[i]))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	return jsonx.Encode(value)
}

func simWrite(h *Host, path string, value jsonx.Value) (string, error) {
	if result := rt.Try(h.Fs.Lstat(path)); result.Err == nil && result.Value.Kind == sys.KindSymlink {
		return "", UsageError{Message: "refusing symlinked SIM file: " + path}
	}
	if result2 := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result2.Err == nil && !(result2.Value == "") {
		if err := simDir(h, result2.Value, "SIM"); err != nil {
			return "", err
		}
	}
	encoded := prettyJSON(simJSON(value)) + "\n"
	if err := h.Fs.WriteAtomic(path, []byte(encoded)); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	return hex.EncodeToString(rt.SHA256([]byte(encoded))), nil
}

func simStamp(h *Host, root string, sha, role string) error {
	dir, err := simScratch(h, root)
	if err != nil {
		return err
	}
	rec, err := jsonx.Parse(`{"read_at":"` + cqIso(h) + `","role":` + jsonx.Encode(role) + ",\"sim_sha256\":" + jsonx.Encode(sha) + "}")
	if err != nil {
		return UsageError{Message: "invalid SIM receipt"}
	}
	if _, err := simWrite(h, nativeJoin(dir, "read-receipt.json"), rec); err != nil {
		return err
	}
	return nil
}
