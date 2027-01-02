package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rulesBytes(text string) []byte {
	raw := []byte(text)
	return raw
}

type RuleState struct {
	Current rt.Map[string, []byte]
	Kept    rt.Map[string, []byte]
}

func rulesApproved(ledger jsonx.Value) rt.Map[string, string] {
	var out rt.Map[string, string]
	v, _ := ledger.Get("approved")
	if v.IsObject() {
		keys := v.Keys()
		values := v.Items()
		for i := range len(keys) {
			if found := values[i].AsString(); found != nil {
				out.Insert(keys[i], *found)
			}
		}
	}
	return out
}

func rulesParse(raw []byte) (jsonx.Value, error) {
	text, err := rt.Text(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: ledgerPath + " is not valid JSON: invalid UTF-8"}
	}
	var data jsonx.Value
	subject := rt.Try(jsonx.Parse(text))
	if subject.Err == nil {
		data = subject.Value
	} else {
		bad := subject.Err.(jsonx.Bad)
		reason := guardJSONError(text, bad)
		return jsonx.Value{}, UsageError{Message: ledgerPath + " is not valid JSON: " + reason}
	}
	v, _ := data.Get("approved")
	ok3 := !v.IsObject()
	if !ok3 {
		v2, _ := data.Get("history")
		ok3 = !v2.IsList()
	}
	ok6 := ok3
	if !ok6 {
		ok5 := data.Lookup("links") != nil
		if ok5 {
			v3, _ := data.Get("links")
			ok5 = !v3.IsList()
		}
		ok6 = ok5
	}
	if ok6 {
		return jsonx.Value{}, UsageError{Message: ledgerPath + " is malformed"}
	}
	return data, nil
}

func rulesProblem(ledger jsonx.Value, raw *[]byte, base string) *rt.Tuple2[string, string] {
	if raw == nil {
		return nil
	}
	v, _ := rt.Text(*raw)
	found := parseLedger(v)
	if found == nil {
		return nil
	}
	v2, _ := ledger.Get("approved")
	v3, _ := ledger.Get("history")
	current := Ledger{Approved: v2, History: v3}
	found2 := trustProblem(current, *found)
	if found2 == nil {
		return nil
	}
	var message string
	if *found2 == "rules-ledger-rollback" {
		message = "The rule ledger drops decisions recorded at " + base + " (an older ledger was restored)."
	} else {
		message = "The approvals differ from " + base + " with no decision recorded (the ledger was edited)."
	}
	return new(rt.Tuple2[string, string]{A: *found2, B: message})
}

func rulesGitResolves(h *Host, root, base string) bool {
	return gitText(h, root, []string{"rev-parse", "--verify", "--quiet", "--end-of-options", base + "^{commit}"}) != nil
}

func rulesCommitted(h *Host, root, base string) *[]byte {
	return rulesGitBytes(h, root, []string{"cat-file", "blob", "--", base + ":" + ledgerPath})
}

func rulesWarning(h *Host, root string, ledger jsonx.Value) string {
	for _, base := range trustBases(h, root) {
		var short string
		if len(base) > 12 {
			short = base[:12]
		} else {
			short = base
		}
		if found := rulesProblem(ledger, rulesCommitted(h, root, base), short); found != nil {
			_, message := (*found).A, (*found).B
			return message
		}
	}
	return ""
}

func rulesEnabled(h *Host, root string) bool {
	path, err := realPath(h, root)
	if err != nil {
		path = root
	}
	if rt.Try(h.Fs.Lstat(rt.JoinPath(path, ledgerPath))).Err == nil {
		return true
	}
	if rulesUser(h, path) {
		return false
	}
	roots, _ := gitProjectRoots(h, path)
	found := roots
	if found == nil {
		found = new([]string{})
	}
	dirs := *found
	cur := path
	for !(cur == "") {
		if !rulesUser(h, cur) && rt.Try(h.Fs.Lstat(rt.JoinPath(cur, ledgerPath))).Err == nil {
			return true
		}
		if slices.Contains(dirs, cur) {
			break
		}
		next, err := rt.ParentPathIn(rt.HostFlavor(), cur)
		if err != nil {
			break
		}
		if next == cur {
			break
		}
		cur = next
	}
	for _, dir := range dirs {
		if !rulesUser(h, dir) && rt.Try(h.Fs.Lstat(rt.JoinPath(dir, ledgerPath))).Err == nil {
			return true
		}
	}
	if len(dirs) == 0 {
		return false
	}
	for _, name := range []string{"HEAD", "refs/remotes/origin/HEAD", "refs/remotes/origin/main", "refs/remotes/origin/master"} {
		if gitText(h, dirs[0], []string{"cat-file", "-e", name + ":" + ledgerPath}) != nil {
			return true
		}
	}
	return false
}
