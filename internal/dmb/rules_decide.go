package dmb

import (
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const rulesBlobs string = ".deepmodebot/rules/approved"

const rulesRegistry string = ".deepmodebot/rules/repos.json"

func rulesRequire(h *Host, root string) (jsonx.Value, error) {
	found := rulesRead(h, root, false, ledgerPath)
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "rule approval is off in this repo; the owner turns it on with `deepmodebot rules init`"}
	}
	v, err := rulesParse(*found)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}

func rulesSafeTarget(h *Host, root, rel string, finalLinkOK bool) (string, error) {
	normalized := rulesNorm(rel)
	parts := rt.Split(normalized, "/")
	probe := root
	for i := range len(parts) {
		part := parts[i]
		if part == "" || part == ".." || part == "." || strings.Contains(part, ":") || strings.Contains(part, "\x00") || sys.Target() == sys.Windows && (strings.HasSuffix(part, " ") || strings.HasSuffix(part, ".")) {
			return "", UsageError{Message: "refusing path outside the repo: " + jsonx.Encode(normalized)}
		}
		probe = nativeJoin(probe, part)
		info, err := h.Fs.Lstat(probe)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				continue
			}
			if failure2, ok2 := err.(sys.IoError); ok2 {
				return "", UsageError{Message: gateMapError(failure2.Kind)}
			}
		}
		if info.Kind == sys.KindSymlink && !(finalLinkOK && i+1 == len(parts)) {
			return "", UsageError{Message: "refusing to write through the symlink " + probe}
		}
	}
	if normalized == "" {
		return "", UsageError{Message: "refusing path outside the repo: \"\""}
	}
	return probe, nil
}

func rulesPrepareWrite(h *Host, root, rel string, allowLink bool) (string, error) {
	path, err := rulesSafeTarget(h, root, rel, allowLink)
	if err != nil {
		return "", err
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return "", UsageError{Message: "invalid path: " + path}
	}
	if !(parent == "") {
		if err := h.Fs.MakeDirAll(parent); err != nil {
			failure := err.(sys.IoError)
			return "", UsageError{Message: gateMapError(failure.Kind)}
		}
	}
	v, err := rulesSafeTarget(h, root, rel, allowLink)
	if err != nil {
		return "", err
	}
	return v, nil
}

func rulesSafeWrite(h *Host, root, rel string, data []byte) error {
	path, err := rulesPrepareWrite(h, root, rel, false)
	if err != nil {
		return err
	}
	if err := h.Fs.WriteAtomic(path, data); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func rulesUnlink(h *Host, root, rel string) error {
	path, err := rulesSafeTarget(h, root, rel, true)
	if err != nil {
		return err
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return UsageError{Message: gateMapError(failure2.Kind)}
		}
	}
	if info.Kind == sys.KindDir {
		return UsageError{Message: "refusing to remove directory " + path}
	}
	if err := h.Fs.Remove(path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func rulesWriteItem(h *Host, root, item string, data *[]byte, link bool) error {
	if strings.HasPrefix(item, "memory:") {
		if err := rulesMemoryWrite(h, root, item, data); err != nil {
			return err
		}
		return nil
	}
	if !rulesPath(h, root, item) {
		return UsageError{Message: "refusing to write non-rule path " + item}
	}
	if data == nil {
		if err := rulesUnlink(h, root, item); err != nil {
			return err
		}
		return nil
	}
	if !link {
		if err := rulesSafeWrite(h, root, item, *data); err != nil {
			return err
		}
		return nil
	}
	path, err := rulesPrepareWrite(h, root, item, true)
	if err != nil {
		return err
	}
	if err := rulesUnlink(h, root, item); err != nil {
		return err
	}
	if err := h.Fs.Symlink(rt.Lossy(*data), path); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	return nil
}

func rulesWriteJSON(h *Host, root, rel string, obj jsonx.Value) error {
	if err := rulesSafeWrite(h, root, rel, rulesBytes(prettyJSON(orderedJSON(obj))+"\n")); err != nil {
		return err
	}
	return nil
}

func rulesDecoded(raw string) (jsonx.Value, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot serialize rule approval data"}
	}
	return v, nil
}

type RuleEdits struct {
	Fields   rt.Map[string, jsonx.Value]
	Approved rt.Map[string, jsonx.Value]
	Links    rt.Map[string, bool]
	History  []jsonx.Value
}

func rulesEdits(ledger jsonx.Value) RuleEdits {
	v2 := decisionFields(ledger)
	v, _ := ledger.Get("approved")
	edits := RuleEdits{Fields: v2, Approved: decisionFields(v), Links: rt.Map[string, bool]{}}
	v3, _ := ledger.Get("history")
	if v3.IsList() {
		items := v3.Items()
		for i := range len(items) {
			edits.History = append(edits.History, items[i])
		}
	}
	v4, _ := ledger.Get("links")
	if v4.IsList() {
		items2 := v4.Items()
		for i := range len(items2) {
			if found := items2[i].AsString(); found != nil {
				edits.Links.Insert(*found, true)
			}
		}
	}
	return edits
}

func rulesApproveData(h *Host, root string, edits *RuleEdits, item string, data []byte, link bool) error {
	sha := hex.EncodeToString(rt.SHA256(data))
	rel := rulesBlobs + "/" + sha
	path, err := rulesSafeTarget(h, root, rel, false)
	if err != nil {
		return err
	}
	if len(data) <= 1048576 || !rulesUser(h, root) {
		intact := false
		if fileExists(h, path) {
			if result := rt.Try(h.Fs.Read(path)); result.Err == nil {
				normalized := rulesEol(result.Value)
				intact = hex.EncodeToString(rt.SHA256(normalized)) == sha
			}
		}
		if !intact {
			if err := rulesSafeWrite(h, root, rel, data); err != nil {
				return err
			}
		}
	}
	edits.Approved.Insert(item, jsonx.String(sha))
	if link {
		edits.Links.Insert(item, true)
	} else {
		_ = rt.Or(edits.Links.Remove(item), false)
	}
	return nil
}

func rulesSave(h *Host, root string, edits *RuleEdits) (jsonx.Value, error) {
	folder, err := rulesSafeTarget(h, root, rulesBlobs, false)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := rulesDecoded("2")
	if err != nil {
		return jsonx.Value{}, err
	}
	edits.Fields.Insert("version", v)
	for _, key := range []string{"owner", "signature", "links"} {
		found := edits.Fields.Remove(key)
		if found == nil {
			found = new(jsonx.Value{})
		}
	}
	if edits.Links.Len() > 0 {
		links := slices.Clone(edits.Links.Keys())
		rt.Sort(links)
		v2, err := rulesDecoded(jsonx.Encode(links))
		if err != nil {
			return jsonx.Value{}, err
		}
		edits.Fields.Insert("links", v2)
	}
	v3, err := rulesDecoded(jsonx.Encode(edits.Approved))
	if err != nil {
		return jsonx.Value{}, err
	}
	edits.Fields.Insert("approved", v3)
	v4, err := rulesDecoded(jsonx.Encode(edits.History))
	if err != nil {
		return jsonx.Value{}, err
	}
	edits.Fields.Insert("history", v4)
	ledger, err := rulesDecoded(jsonx.Encode(edits.Fields))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := rulesWriteJSON(h, root, ledgerPath, ledger); err != nil {
		return jsonx.Value{}, err
	}
	approved := rulesApproved(ledger)
	var keep rt.Set[string]
	for _, key2 := range slices.Clone(approved.Keys()) {
		v5, ok := approved.Get(key2)
		if !ok {
			continue
		}
		keep.Insert(v5)
	}
	v5, _ := h.Fs.List(folder)
	for _, entry := range v5 {
		if keep.Has(entry.Name) || entry.Kind != sys.KindFile {
			continue
		}
		path, err := rulesSafeTarget(h, root, rulesBlobs+"/"+entry.Name, false)
		if err != nil {
			continue
		}
		info, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindFile {
			_ = h.Fs.Remove(path)
		}
	}
	return ledger, nil
}

func rulesHistory(at, action string, change jsonx.Value) (jsonx.Value, error) {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("at", jsonx.String(at))
	fields.Insert("action", jsonx.String(action))
	v, _ := change.Get("id")
	fields.Insert("change", v)
	for _, key := range []string{"item", "kind", "added", "removed", "summary"} {
		v2, _ := change.Get(key)
		fields.Insert(key, v2)
	}
	if boardDisplay(change, "kind", "") == "proposal" {
		for _, key2 := range []string{"reason", "by"} {
			v2, _ := change.Get(key2)
			fields.Insert(key2, v2)
		}
	}
	v2, err := rulesDecoded(jsonx.Encode(fields))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func rulesItemLink(h *Host, root, item string) bool {
	return !strings.HasPrefix(item, "memory:") && rulesLink(h, root, false, item)
}

func rulesDrift(h *Host, root string, edits *RuleEdits, item string, state RuleState, blocks rt.Set[int], approve bool) error {
	wasLink, _ := edits.Links.Get(item)
	link := rulesItemLink(h, root, item)
	if !wasLink && !link && blocks.Len() > 0 {
		old, ok2 := state.Kept.GetClone(item)
		if !ok2 {
			old = []byte(nil)
		}
		fresh, ok3 := state.Current.GetClone(item)
		if !ok3 {
			fresh = []byte(nil)
		}
		merged := rulesMerge(old, fresh, blocks, !approve)
		if approve {
			if err := rulesApproveData(h, root, edits, item, merged, false); err != nil {
				return err
			}
		} else if err := rulesWriteItem(h, root, item, new(merged), false); err != nil {
			return err
		}
	} else if approve {
		v, v2 := state.Current.GetClone(item)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			if err := rulesApproveData(h, root, edits, item, result.Value, link); err != nil {
				return err
			}
		} else {
			found := edits.Approved.Remove(item)
			if found == nil {
				found = new(jsonx.Value{})
			}
			_ = rt.Or(edits.Links.Remove(item), false)
		}
	} else {
		v, v2 := state.Kept.GetClone(item)
		if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
			if err := rulesWriteItem(h, root, item, new(result.Value), wasLink); err != nil {
				return err
			}
		} else {
			if edits.Approved.Lookup(item) != nil {
				if rulesUser(h, root) {
					return UsageError{Message: item + " was approved by hash only (user files over 1 MB keep no copy), so it cannot be restored here; restore it yourself or approve the new version"}
				}
				return UsageError{Message: "the approved copy of " + item + " is missing, so it cannot be restored"}
			}
			if err := rulesWriteItem(h, root, item, nil, wasLink); err != nil {
				return err
			}
		}
	}
	return nil
}

func rulesDecideItem(h *Host, root string, edits *RuleEdits, item string, group []jsonx.Value, state RuleState, approve bool) error {
	drift := false
	var blocks rt.Set[int]
	for _, change := range group {
		if boardDisplay(change, "kind", "") == "proposal" {
			continue
		}
		drift = true
		v, _ := change.Get("block")
		if found := v.AsInt(); found != nil {
			blocks.Insert(*found)
		}
	}
	if drift {
		if err := rulesDrift(h, root, edits, item, state, blocks, approve); err != nil {
			return err
		}
	}
	for _, change2 := range group {
		if boardDisplay(change2, "kind", "") != "proposal" {
			continue
		}
		if approve {
			data := rulesBytes(boardDisplay(change2, "content", ""))
			if err := rulesWriteItem(h, root, item, new(slices.Clone(data)), false); err != nil {
				return err
			}
			if err := rulesApproveData(h, root, edits, item, data, false); err != nil {
				return err
			}
		}
		v, _ := change2.Get("file")
		if found := v.AsString(); found != nil {
			if err := rulesUnlink(h, root, *found); err != nil {
				return err
			}
		}
	}
	return nil
}

func rulesLiveHash(data *[]byte) *string {
	if data != nil {
		return new(hex.EncodeToString(rt.SHA256(*data)))
	}
	return nil
}

func rulesGroup(chosen []jsonx.Value, state RuleState, approve bool) (rt.Map[string, []jsonx.Value], error) {
	var groups rt.Map[string, []jsonx.Value]
	var proposals rt.Set[string]
	for _, change := range chosen {
		item := boardDisplay(change, "item", "")
		if approve && boardDisplay(change, "kind", "") == "proposal" {
			if proposals.Has(item) {
				return rt.Map[string, []jsonx.Value]{}, UsageError{Message: "approve one proposal for " + item + " at a time"}
			}
			proposals.Insert(item)
			var live *string
			if found := state.Current.Lookup(item); found != nil {
				live = new(hex.EncodeToString(rt.SHA256(*found)))
			} else {
				live = nil
			}
			v, _ := change.Get("base_sha256")
			if !rt.Equal(live, v.AsString()) {
				id := boardDisplay(change, "id", "")
				return rt.Map[string, []jsonx.Value]{}, UsageError{Message: item + " changed after proposal " + id + " was made; reject it and propose again"}
			}
		}
		found := groups.Remove(item)
		if found == nil {
			found = new([]jsonx.Value{})
		}
		group := *found
		group = append(group, change)
		groups.Insert(item, group)
	}
	return groups, nil
}

func rulesDecide(h *Host, root string, ids []string, approve, all bool) ([]jsonx.Value, error) {
	ledger, err := rulesRequire(h, root)
	if err != nil {
		return nil, err
	}
	changes, err := rulesPending(h, root, false, ledger, true, true)
	if err != nil {
		return nil, err
	}
	chosen, err := rulesSelect(changes, ids, all)
	if err != nil {
		return nil, err
	}
	state, err := rulesState(h, root, false, ledger, true)
	if err != nil {
		return nil, err
	}
	groups, err := rulesGroup(chosen, state, approve)
	if err != nil {
		return nil, err
	}
	edits := rulesEdits(ledger)
	keys := slices.Clone(groups.Keys())
	rt.Sort(keys)
	at := cqIso(h)
	var action string
	if approve {
		action = "approve"
	} else {
		action = "reject"
	}
	for _, item := range keys {
		group, ok := groups.GetClone(item)
		if !ok {
			continue
		}
		if err := rulesDecideItem(h, root, &edits, item, group, state, approve); err != nil {
			return nil, err
		}
		for _, change := range group {
			v, err := rulesHistory(at, action, change)
			if err != nil {
				return nil, err
			}
			edits.History = append(edits.History, v)
		}
	}
	if _, err := rulesSave(h, root, &edits); err != nil {
		return nil, err
	}
	return slices.Clone(chosen), nil
}

func rulesRegistered(h *Host) []string {
	path, err := rulesSafeTarget(h, rulesHome(h), rulesRegistry, false)
	if err != nil {
		return []string{}
	}
	v, _ := h.Fs.ReadText(path)
	data, err := jsonx.Parse(v)
	if err != nil {
		data = jsonx.Value{}
	}
	var repos []string
	v2, _ := data.Get("repos")
	if v2.IsList() {
		items := v2.Items()
		for i := range len(items) {
			if found := items[i].AsString(); found != nil {
				repos = append(repos, *found)
			}
		}
	}
	return repos
}

func rulesRegister(h *Host, root string) {
	var repos rt.Map[string, bool]
	for _, path := range rulesRegistered(h) {
		info, err := h.Fs.StatFollow(path)
		if err != nil {
			continue
		}
		if info.Kind == sys.KindDir {
			repos.Insert(path, true)
		}
	}
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	repos.Insert(v, true)
	paths := slices.Clone(repos.Keys())
	rt.Sort(paths)
	body, err := rulesDecoded("{\"repos\":" + jsonx.Encode(paths) + "}")
	if err != nil {
		return
	}
	_ = rulesWriteJSON(h, rulesHome(h), rulesRegistry, body)
}

func rulesInit(h *Host, root string, accept bool) (jsonx.Value, error) {
	if rulesRead(h, root, false, ledgerPath) != nil {
		return jsonx.Value{}, UsageError{Message: "rule approval is already on here"}
	}
	links := rulesUntracked(h, root, false)
	if links.Len() > 0 {
		names := slices.Clone(links.Keys())
		rt.Sort(names)
		var listed []string
		for _, rel := range names {
			v, _ := links.Get(rel)
			listed = append(listed, rel+" -> "+v)
		}
		return jsonx.Value{}, UsageError{Message: "these rule symlinks point at files that are not rule paths, so their content could change unseen: " + strings.Join(listed, ", ") + ". Replace each link with the real file (or link it to a rule path), then run init again."}
	}
	empty, err := rulesDecoded(`{"version":2,"approved":{},"history":[]}`)
	if err != nil {
		return jsonx.Value{}, err
	}
	edits := rulesEdits(empty)
	state, err := rulesState(h, root, false, empty, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	if accept {
		keys := slices.Clone(state.Current.Keys())
		rt.Sort(keys)
		for _, item := range keys {
			data, ok := state.Current.GetClone(item)
			if !ok {
				continue
			}
			if err := rulesApproveData(h, root, &edits, item, data, rulesItemLink(h, root, item)); err != nil {
				return jsonx.Value{}, err
			}
		}
	}
	items := slices.Clone(edits.Approved.Keys())
	rt.Sort(items)
	v, err := rulesDecoded(`{"at":"` + cqIso(h) + `","action":"init","items":` + jsonx.Encode(items) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	edits.History = append(edits.History, v)
	ledger, err := rulesSave(h, root, &edits)
	if err != nil {
		return jsonx.Value{}, err
	}
	if !rulesUser(h, root) {
		rulesRegister(h, root)
	}
	return ledger, nil
}

type RuleProposal struct {
	ID         string  `json:"id,required"`
	Item       string  `json:"item,required"`
	BaseSha256 *string `json:"base_sha256"`
	Content    string  `json:"content,required"`
	Reason     string  `json:"reason,required"`
	By         string  `json:"by,required"`
	ProposedAt string  `json:"proposed_at,required"`
}

func rulesPropose(h *Host, root, item string, content []byte, reason, by string) (jsonx.Value, error) {
	rel := rulesNorm(item)
	if !rulesPath(h, root, rel) {
		return jsonx.Value{}, UsageError{Message: rel + " is not an agent rule file (see rule-paths.json), so it needs no approval"}
	}
	if rulesRead(h, root, false, ledgerPath) == nil {
		return jsonx.Value{}, UsageError{Message: "rule approval is off here, so there is nothing to propose to"}
	}
	text, err := rt.Text(content)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "a proposal must be UTF-8 text"}
	}
	if rt.Trim(reason) == "" {
		return jsonx.Value{}, UsageError{Message: "say why the rule is needed with --reason"}
	}
	base := rulesLiveHash(rulesRead(h, root, false, rel))
	digest := hex.EncodeToString(rt.SHA256([]byte(rel + "\x00" + text)))
	id := "p" + digest[:7]
	v2 := rulesClean(rt.Trim(reason))
	var v string
	if rt.Trim(by) == "" {
		v = "agent"
	} else {
		v = rt.Trim(by)
	}
	proposal := RuleProposal{ID: id, Item: rel, BaseSha256: base, Content: text, Reason: v2, By: rulesClean(v), ProposedAt: cqIso(h)}
	result, err := rulesDecoded(jsonx.Encode(proposal))
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := rulesWriteJSON(h, root, ".deepmodebot/rules/proposals/"+id+".json", result); err != nil {
		return jsonx.Value{}, err
	}
	return result, nil
}
