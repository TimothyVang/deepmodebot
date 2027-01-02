package dmb

import (
	"encoding/hex"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func rewardLockIssue(file string, message, fix string) SlopFinding {
	return SlopFinding{Severity: "P0", Rule: "reward-hack-contract-tampered", File: file, Line: 1, Message: message, Fix: fix}
}

func rewardLockDigest(h *Host, root, rel string) string {
	path := nativeJoin(root, rel)
	v, _ := inside(h, path, root)
	if !v {
		return "MISSING"
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return "MISSING"
	}
	return hex.EncodeToString(rt.SHA256(bytesValue))
}

func rewardLockSection(h *Host, root string, section jsonx.Value, out *[]SlopFinding) {
	if !section.IsObject() {
		return
	}
	keys := section.Keys()
	values := section.Items()
	var names []string
	var hashes rt.Map[string, string]
	for i := range len(keys) {
		if hashes.Lookup(keys[i]) == nil {
			names = append(names, keys[i])
		}
		hashes.Insert(keys[i], rt.Or(values[i].AsString(), ""))
	}
	rt.Sort(names)
	for _, rel := range names {
		expected, ok := hashes.Get(rel)
		if !ok {
			continue
		}
		if len(expected) != 64 && utf8.RuneCountInString(expected) != 64 {
			continue
		}
		live := rewardLockDigest(h, root, rel)
		if live != expected {
			actual := firstChars(live, 10)
			wanted := firstChars(expected, 10)
			*out = append(*out, rewardLockIssue(rel, "Locked contract file `"+rel+"` was modified or deleted (`"+actual+"` != `"+wanted+"`).", "Revert edits to locked gate/test/reference files so the builder never weakens its own oracle."))
		}
	}
}

func rewardContracts(h *Host, root string) []SlopFinding {
	var out []SlopFinding
	parent := nativeJoin(root, ".scratch/reward-guard")
	v, _ := h.Fs.List(parent)
	for _, entry := range v {
		slug := entry.Name
		dir := nativeJoin(parent, slug)
		meta, err := h.Fs.StatFollow(dir)
		if err != nil {
			continue
		}
		if meta.Kind != sys.KindDir {
			continue
		}
		rel := ".scratch/reward-guard/" + slug + "/contract-lock.json"
		path := nativeJoin(dir, "contract-lock.json")
		if fileExists(h, nativeJoin(dir, "reward-guard.db")) && !fileExists(h, path) {
			out = append(out, rewardLockIssue(rel, "Contract lock file for `"+slug+"` was deleted while SQLite contract exists.", "Restore contract-lock.json or re-lock only with explicit operator --force."))
			continue
		}
		text, err := h.Fs.ReadText(path)
		if err != nil {
			continue
		}
		doc, err := jsonx.Parse(text)
		if err != nil {
			out = append(out, rewardLockIssue(rel, "Contract lock file for `"+slug+"` contains malformed JSON.", "Restore valid contract-lock.json or re-lock only with explicit operator --force."))
			continue
		}
		for _, key := range []string{"gates", "references"} {
			if found := doc.Lookup(key); found != nil {
				rewardLockSection(h, root, *found, &out)
			}
		}
	}
	return out
}
