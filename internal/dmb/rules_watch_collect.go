package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func watchObject(h *Host, path string) rt.Map[string, jsonx.Value] {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		raw = "{}"
	}
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return decisionFields(v)
}

func watchSave(h *Host, path string, data rt.Map[string, jsonx.Value]) {
	if result := rt.Try(rt.ParentPath(path)); result.Err == nil {
		if err := h.Fs.MakeDirAll(result.Value); err != nil {
			return
		}
	}
	_ = boardReplace(h, path, jsonx.Encode(data), 384)
}

func watchSha(h *Host, home, rel string, size, stamp int64, cache *rt.Map[string, jsonx.Value]) *string {
	row, _ := cache.Get(rel)
	if row.IsList() && row.Len() == 3 {
		v, _ := row.At(0)
		if rt.Equal(v.AsInt64(), new(size)) {
			v2, _ := row.At(1)
			if rt.Equal(v2.AsInt64(), new(stamp)) {
				v3, _ := row.At(2)
				if found := v3.AsString(); found != nil {
					return new(*found)
				}
			}
		}
	}
	found := rulesRead(h, home, false, rel)
	if found == nil {
		return nil
	}
	data := *found
	sha := hex.EncodeToString(rt.SHA256(data))
	v2, err := jsonx.Parse("[" + strconv.FormatInt(size, 10) + "," + strconv.FormatInt(stamp, 10) + ",\"" + sha + "\"]")
	if err != nil {
		v2 = jsonx.Value{}
	}
	cache.Insert(rel, v2)
	return new(sha)
}

func watchString(row jsonx.Value, key string) string {
	v, _ := row.Get(key)
	return rt.Or(v.AsString(), "")
}

func watchProposal(row jsonx.Value) WatchChange {
	return WatchChange{Kind: "proposal", Item: watchString(row, "item"), Sha: watchString(row, "id")}
}

func watchChangeOrder(a, b WatchChange) int {
	if a.Item < b.Item {
		return -1
	}
	if a.Item > b.Item {
		return 1
	}
	if a.Kind < b.Kind {
		return -1
	}
	if a.Kind > b.Kind {
		return 1
	}
	return 0
}

func watchUserEntry(h *Host) WatchEntry {
	home := rulesHome(h)
	entry := WatchEntry{Scope: "user", Root: home, Label: "~", Initialized: true}
	found := rulesRead(h, home, false, ledgerPath)
	if found == nil {
		entry.Initialized = false
		entry.Files = len(rulesFiles(h, home, false))
		return entry
	}
	ledger, err := rulesParse(*found)
	if err != nil {
		failure := err.(UsageError)
		entry.Problem = failure.Message
		return entry
	}
	path := nativeJoin(home, ".deepmodebot/rules/hash-cache.json")
	cache := watchObject(h, path)
	approved := rulesApproved(ledger)
	var present rt.Set[string]
	for _, rel := range rulesFiles(h, home, false) {
		info, err := h.Fs.Lstat(nativeJoin(home, rel))
		if err != nil {
			continue
		}
		stamp := max(0, info.Modified.Ns)
		if found2 := approved.Lookup(rel); found2 != nil {
			found3 := watchSha(h, home, rel, int64(info.Len), stamp, &cache)
			if found3 == nil {
				continue
			}
			if *found3 != *found2 {
				entry.Changes = append(entry.Changes, WatchChange{Kind: "changed", Item: rel, Sha: *found3})
			}
		} else {
			entry.Changes = append(entry.Changes, WatchChange{Kind: "new", Item: rel, Sha: strconv.Itoa(info.Len) + ":" + strconv.FormatInt(stamp, 10)})
		}
		present.Insert(rel)
	}
	for _, key := range slices.Clone(cache.Keys()) {
		if approved.Lookup(key) == nil {
			found2 := cache.Remove(key)
			if found2 == nil {
				found2 = new(jsonx.Value{})
			}
		}
	}
	watchSave(h, path, cache)
	for _, rel2 := range slices.Clone(approved.Keys()) {
		if !present.Has(rel2) {
			entry.Changes = append(entry.Changes, WatchChange{Kind: "removed", Item: rel2})
		}
	}
	slices.SortStableFunc(entry.Changes, watchChangeOrder)
	for _, proposal := range rulesProposals(h, home) {
		entry.Changes = append(entry.Changes, watchProposal(proposal))
	}
	return entry
}

func watchRepoEntry(root string, status jsonx.Value) *WatchEntry {
	v, _ := status.Get("enabled")
	if !rt.Or(v.AsBool(), false) {
		return nil
	}
	items, _ := status.Get("items")
	entry := WatchEntry{Scope: "repo", Root: root, Label: root, Files: items.Len(), Problem: watchString(status, "problem"), Initialized: true}
	for i := range items.Len() {
		found := items.LookupAt(i)
		if found == nil {
			continue
		}
		state := watchString(*found, "state")
		if state == "approved" {
			continue
		}
		ids, _ := found.Get("ids")
		var names []string
		for j := range ids.Len() {
			v2, _ := ids.At(j)
			if found2 := v2.AsString(); found2 != nil {
				names = append(names, *found2)
			}
		}
		entry.Changes = append(entry.Changes, WatchChange{Kind: state, Item: watchString(*found, "item"), Sha: strings.Join(names, ",")})
	}
	proposals, _ := status.Get("proposals")
	for i := range proposals.Len() {
		if found := proposals.LookupAt(i); found != nil {
			entry.Changes = append(entry.Changes, watchProposal(*found))
		}
	}
	return new(entry)
}

func watchCollect(h *Host, cwd string) []WatchEntry {
	entries := []WatchEntry{watchUserEntry(h)}
	var roots rt.Map[string, string]
	for _, root := range rulesRegistered(h) {
		v, err := normCompareKey(h, root)
		if err != nil {
			v = root
		}
		roots.Insert(v, root)
	}
	if !(cwd == "") {
		here := rulesRoot(h, cwd)
		if !rulesUser(h, here) && rulesEnabled(h, here) {
			key, err := normCompareKey(h, here)
			if err != nil {
				key = here
			}
			if roots.Lookup(key) == nil {
				roots.Insert(key, here)
			}
		}
	}
	keys := slices.Clone(roots.Keys())
	rt.Sort(keys)
	for _, key := range keys {
		root2, ok := roots.Get(key)
		if !ok {
			continue
		}
		if !wsIsDir(h, root2) {
			continue
		}
		status, err := rulesStatus(h, root2)
		if err != nil {
			continue
		}
		if found := watchRepoEntry(root2, status); found != nil {
			entries = append(entries, *found)
		}
	}
	return entries
}
