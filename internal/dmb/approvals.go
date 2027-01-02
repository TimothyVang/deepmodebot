package dmb

import (
	"encoding/hex"
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ledgerPath string = ".deepmodebot/rules/ledger.json"

type Ledger struct {
	Approved jsonx.Value
	History  jsonx.Value
}

func parseLedger(raw string) *Ledger {
	doc, err := jsonx.Parse(raw)
	if err != nil {
		return nil
	}
	approved, ok := doc.Get("approved")
	if !ok {
		return nil
	}
	history, ok2 := doc.Get("history")
	if !ok2 {
		return nil
	}
	if !approved.IsObject() || !history.IsList() {
		return nil
	}
	if found := doc.Lookup("links"); found != nil && !found.IsList() {
		return nil
	}
	return new(Ledger{Approved: approved, History: history})
}

// A JSON object's member order is irrelevant. History array order matters.
func sameJSON(a, b jsonx.Value) bool {
	if rt.Equal(a, b) {
		return true
	}
	if a.Len() != b.Len() {
		return false
	}
	if a.IsObject() {
		keys := a.Keys()
		values := a.Items()
		if !b.IsObject() {
			return false
		}
		for i := range a.Len() {
			found := b.Lookup(keys[i])
			if found == nil {
				return false
			}
			if !sameJSON(values[i], *found) {
				return false
			}
		}
		return true
	}
	if !a.IsList() || !b.IsList() {
		return false
	}
	for i := range a.Len() {
		found := a.LookupAt(i)
		if found == nil {
			return false
		}
		found2 := b.LookupAt(i)
		if found2 == nil {
			return false
		}
		if !sameJSON(*found, *found2) {
			return false
		}
	}
	return true

}

func trustProblem(current, committed Ledger) *string {
	n := committed.History.Len()
	if current.History.Len() < n {
		return new("rules-ledger-rollback")
	}
	for i := range n {
		found := current.History.LookupAt(i)
		if found == nil {
			return new("rules-ledger-rollback")
		}
		found2 := committed.History.LookupAt(i)
		if found2 == nil {
			return new("rules-ledger-rollback")
		}
		if !sameJSON(*found, *found2) {
			return new("rules-ledger-rollback")
		}
	}
	if current.History.Len() == n && !sameJSON(current.Approved, committed.Approved) {
		return new("rules-ledger-edited")
	}
	return nil
}

func gitText(h *Host, root string, args []string) *string {
	cmd := sys.NewCommand("git")
	cmd.Cwd = root
	cmd.Args = slices.Clone(args)
	output, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	if output.Status != sys.ExitCode(0) {
		return nil
	}
	return new(rt.Trim(output.Stdout))
}

func trustBases(h *Host, root string) []string {
	var bases []string
	found := h.Env.Var("USERPROFILE")
	if found == nil {
		found = new(rt.Or(h.Env.Var("HOME"), ""))
	}
	home := *found
	if !(home == "") && rt.NormalizePath(home) == rt.NormalizePath(root) {
		return bases
	}
	found2 := gitText(h, root, []string{"rev-parse", "--verify", "--quiet", "HEAD^{commit}"})
	if found2 == nil {
		return bases
	}
	bases = append(bases, "HEAD")
	defaultRef := rt.Or(gitText(h, root, []string{"symbolic-ref", "--quiet", "refs/remotes/origin/HEAD"}), "")
	for _, name := range []string{defaultRef, "refs/remotes/origin/main", "refs/remotes/origin/master"} {
		if name == "" {
			continue
		}
		found3 := gitText(h, root, []string{"rev-parse", "--verify", "--quiet", name + "^{commit}"})
		if found3 == nil {
			continue
		}
		if found4 := gitText(h, root, []string{"merge-base", *found2, *found3}); found4 != nil && !(*found4 == "") && *found4 != *found2 {
			bases = append(bases, *found4)
		}
		break
	}
	return bases
}

// None means approvals are disabled. A missing or malformed local ledger
// with committed history must instead yield an empty approval set.
func trustedApprovals(h *Host, start string) (*rt.Map[string, string], error) {
	root := rt.Or(gitText(h, start, []string{"rev-parse", "--show-toplevel"}), start)
	path := rt.JoinPath(root, ledgerPath)
	var approvals rt.Map[string, string]
	exists, err := h.Fs.Exists(path)
	if err != nil {
		return nil, err
	}
	var current *Ledger
	if exists {
		v, err := h.Fs.Lstat(path)
		if err != nil {
			return nil, err
		}
		if v.Kind != sys.KindFile {
			return new(approvals), nil
		}
		v2, _ := h.Fs.ReadText(path)
		current = parseLedger(v2)
	} else {
		current = nil
	}
	if exists && current == nil {
		return new(approvals), nil
	}
	for _, base := range trustBases(h, root) {
		found := gitText(h, root, []string{"show", base + ":" + ledgerPath})
		if found == nil {
			continue
		}
		if current == nil {
			return new(approvals), nil
		}
		if found2 := parseLedger(*found); found2 != nil && trustProblem(*current, *found2) != nil {
			return new(approvals), nil
		}
	}
	if current == nil {
		return nil, nil
	}
	if current.Approved.IsObject() {
		keys := current.Approved.Keys()
		values := current.Approved.Items()
		for i := range current.Approved.Len() {
			if found := values[i].AsString(); found != nil {
				approvals.Insert(keys[i], *found)
			}
		}
	}
	return new(approvals), nil
}

func conventionAllowed(approvals *rt.Map[string, string], entry MemoryEntry) bool {
	if entry.Kind != "convention" {
		return true
	}
	if approvals == nil {
		return true
	}
	found := approvals.Lookup("memory:" + entry.Key)
	if found == nil {
		return false
	}
	return *found == hex.EncodeToString(rt.SHA256([]byte(entry.Content)))
}
