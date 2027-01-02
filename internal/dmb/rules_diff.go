package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RuleOp struct {
	I1    int
	I2    int
	J1    int
	J2    int
	Equal bool
}

func rulesLines(text string) []string {
	var lines []string
	i := 0
	start := 0
	for i < len(text) {
		c := text[i]
		i++
		if c != 10 && c != 13 {
			continue
		}
		if c == 13 && i < len(text) && text[i] == 10 {
			i++
		}
		lines = append(lines, text[start:i])
		start = i
	}
	if start < len(text) {
		lines = append(lines, text[start:len(text)])
	}
	return lines
}

func rulesAsText(data []byte) *string {
	v, err := rt.Text(data)
	if err != nil {
		return nil
	}
	return new(v)
}

func rulesSegment(data *[]byte, missing bool) []string {
	if data != nil {
		if found := rulesAsText(*data); found != nil {
			if !missing || !(*found == "") {
				return rulesLines(*found)
			}
		} else {
			hash := hex.EncodeToString(rt.SHA256(*data))
			return []string{"<binary, " + strconv.Itoa(len(*data)) + " bytes, sha256 " + hash[:12] + ">\n"}
		}
	}
	if missing {
		return []string{"<approved copy missing>\n"}
	}
	return []string{}
}

// Keep the earliest old/new occurrence when longest matches tie.
func rulesLongest(a, b []string, area RuleOp) (int, int, int) {
	var positions rt.Map[string, []int]
	end := area.J2
	for j := area.J1; j < end; j++ {
		indices, _ := positions.GetClone(b[j])
		indices = append(indices, j)
		positions.Insert(b[j], indices)
	}
	var previous rt.Map[int, int]
	best := 0
	x := 0
	y := 0
	end2 := area.I2
	for i := area.I1; i < end2; i++ {
		var next rt.Map[int, int]
		if found := positions.Lookup(a[i]); found != nil {
			for _, j := range *found {
				v, _ := previous.Get(j)
				size := v + 1
				next.Insert(j+1, size)
				if size > best {
					x = i + 1 - size
					y = j + 1 - size
					best = size
				}
			}
		}
		previous = next
	}
	return x, y, best
}

// Traverse left, match, right. Equal blocks occupy indices too, so that
// partial approvals and rejections refer to the exact same numbered edits.
func rulesOps(a, b []string) []RuleOp {
	stack := []RuleOp{RuleOp{I1: 0, I2: len(a), J1: 0, J2: len(b)}}
	var ops []RuleOp
	for !(len(stack) == 0) {
		area, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		if area.Equal || area.I1 == area.I2 || area.J1 == area.J2 {
			if area.I1 < area.I2 || area.J1 < area.J2 {
				ops = append(ops, area)
			}
			continue
		}
		i, j, n := rulesLongest(a, b, area)
		if n == 0 {
			ops = append(ops, area)
			continue
		}
		stack = append(stack, RuleOp{I1: i + n, I2: area.I2, J1: j + n, J2: area.J2})
		stack = append(stack, RuleOp{I1: i, I2: i + n, J1: j, J2: j + n, Equal: true})
		stack = append(stack, RuleOp{I1: area.I1, I2: i, J1: area.J1, J2: j})
	}
	return ops
}

func rulesMerge(old, updated []byte, take rt.Set[int], inverse bool) []byte {
	a := rulesLines(rt.Lossy(old))
	b := rulesLines(rt.Lossy(updated))
	ops := rulesOps(a, b)
	result := []byte(nil)
	for i := range len(ops) {
		op := ops[i]
		if !op.Equal && take.Has(i) != inverse {
			end := op.J2
			for j := op.J1; j < end; j++ {
				result = append(result, []byte(b[j])...)
			}
		} else {
			end := op.I2
			for j := op.I1; j < end; j++ {
				result = append(result, []byte(a[j])...)
			}
		}
	}
	return result
}

func rulesObj(fields rt.Map[string, jsonx.Value]) jsonx.Value {
	v, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func rulesChange(item, kind string, removed, added []string, seen *rt.Map[string, int], block *int, before, after string) rt.Map[string, jsonx.Value] {
	parts := []string{item, strings.Join(removed, ""), strings.Join(added, "")}
	if block != nil {
		parts = append(parts, before)
		parts = append(parts, after)
	}
	key := jsonx.Encode(parts)
	nth, _ := seen.Get(key)
	seen.Insert(key, nth+1)
	parts = append(parts, strconv.Itoa(nth))
	hash := hex.EncodeToString(rt.SHA256([]byte(strings.Join(parts, "\x00"))))
	var diff []string
	first := ""
	fallback := ""
	for _, line := range removed {
		text := rulesClean(mdTrim(line, "\r\n"))
		if fallback == "" && !(rt.Trim(text) == "") {
			fallback = "removed: " + rt.Trim(text)
		}
		diff = append(diff, "- "+text)
	}
	for _, line2 := range added {
		text := rulesClean(mdTrim(line2, "\r\n"))
		if first == "" {
			first = rt.Trim(text)
		}
		diff = append(diff, "+ "+text)
	}
	var v string
	if first == "" {
		v = fallback
	} else {
		v = first
	}
	summary := firstChars(v, 120)
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("id", jsonx.String(hash[:8]))
	fields.Insert("item", jsonx.String(item))
	fields.Insert("kind", jsonx.String(kind))
	fields.Insert("summary", jsonx.String(summary))
	v2, err := jsonx.Parse(strconv.Itoa(len(added)))
	if err != nil {
		v2 = jsonx.Value{}
	}
	fields.Insert("added", v2)
	v3, err := jsonx.Parse(strconv.Itoa(len(removed)))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("removed", v3)
	v4, err := jsonx.Parse(jsonx.Encode(diff))
	if err != nil {
		v4 = jsonx.Value{}
	}
	fields.Insert("diff", v4)
	if block != nil {
		v5, err := jsonx.Parse(strconv.Itoa(*block))
		if err != nil {
			v5 = jsonx.Value{}
		}
		fields.Insert("block", v5)
	}
	return fields
}

func rulesItemDiff(item string, current *[]byte, approved bool, old *[]byte, seen *rt.Map[string, int], changes *[]jsonx.Value) {
	if !approved {
		if current != nil {
			*changes = append(*changes, rulesObj(rulesChange(item, "new", []string{}, rulesSegment(current, false), seen, nil, "", "")))
		}
		return
	}
	if current != nil && old != nil {
		if found := rulesAsText(*old); found != nil {
			if found2 := rulesAsText(*current); found2 != nil {
				rulesTextDiff(item, *found, *found2, seen, changes)
				return
			}
		}
	}
	var kind string
	if current == nil {
		kind = "removed"
	} else {
		kind = "changed"
	}
	*changes = append(*changes, rulesObj(rulesChange(item, kind, rulesSegment(old, true), rulesSegment(current, false), seen, nil, "", "")))
}

func rulesTextDiff(item string, left, right string, seen *rt.Map[string, int], changes *[]jsonx.Value) {
	a := rulesLines(left)
	b := rulesLines(right)
	ops := rulesOps(a, b)
	for i := range len(ops) {
		op := ops[i]
		if op.Equal {
			continue
		}
		var before string
		if op.I1 > 0 {
			before = a[op.I1-1]
		} else {
			before = ""
		}
		after, _ := rt.At(a, op.I2)
		fields := rulesChange(item, "changed", slices.Clone(a[op.I1:op.I2]), slices.Clone(b[op.J1:op.J2]), seen, new(i), before, after)
		*changes = append(*changes, rulesObj(fields))
	}
}

func rulesProposals(h *Host, root string) []jsonx.Value {
	rel := ".deepmodebot/rules/proposals"
	folder := nativeJoin(root, rel)
	meta, err := h.Fs.Lstat(folder)
	if err != nil {
		return []jsonx.Value{}
	}
	if meta.Kind != sys.KindDir {
		return []jsonx.Value{}
	}
	var names []string
	v, _ := h.Fs.List(folder)
	for _, entry := range v {
		if len(entry.Name) > 5 && strings.HasSuffix(entry.Name, ".json") {
			names = append(names, entry.Name)
		}
	}
	rt.Sort(names)
	var out []jsonx.Value
	for _, name := range names {
		raw, err := h.Fs.ReadText(nativeJoin(folder, name))
		if err != nil {
			continue
		}
		prop, err := jsonx.Parse(raw)
		if err != nil {
			continue
		}
		v2, _ := prop.Get("content")
		if v2.AsString() == nil || !rulesPath(h, root, boardDisplay(prop, "item", "")) {
			continue
		}
		fields := decisionFields(prop)
		fields.Insert("file", jsonx.String(rel+"/"+name))
		out = append(out, rulesObj(fields))
	}
	return out
}

func rulesProposalDiff(prop jsonx.Value, old *[]byte, seen *rt.Map[string, int]) jsonx.Value {
	item := boardDisplay(prop, "item", "")
	content := boardDisplay(prop, "content", "")
	var removed []string
	var added []string
	var text *string
	if old != nil {
		if found := rulesAsText(*old); found != nil {
			text = new(*found)
		}
	}
	if text != nil {
		a := rulesLines(*text)
		b := rulesLines(content)
		for _, op := range rulesOps(a, b) {
			if op.Equal {
				continue
			}
			end := op.I2
			for i := op.I1; i < end; i++ {
				removed = append(removed, a[i])
			}
			end2 := op.J2
			for j := op.J1; j < end2; j++ {
				added = append(added, b[j])
			}
		}
	} else {
		removed = rulesSegment(old, true)
		added = rulesLines(content)
	}
	fields := rulesChange(item, "proposal", removed, added, seen, nil, "", "")
	reason := rulesClean(boardDisplay(prop, "reason", ""))
	who := rulesClean(boardDisplay(prop, "by", "agent"))
	fields.Insert("reason", jsonx.String(reason))
	fields.Insert("by", jsonx.String(who))
	fields.Insert("file", jsonx.String(boardDisplay(prop, "file", "")))
	v, _ := prop.Get("base_sha256")
	fields.Insert("base_sha256", v)
	fields.Insert("content", jsonx.String(content))
	id := boardDisplay(prop, "id", "")
	if !(id == "") {
		fields.Insert("id", jsonx.String(rulesClean(id)))
	}
	if !(reason == "") {
		fields.Insert("summary", jsonx.String(firstChars(reason, 120)))
	}
	return rulesObj(fields)
}

func rulesRawItem(data rt.Map[string, []byte], item string) *[]byte {
	v, ok := data.GetClone(item)
	if !ok {
		return nil
	}
	return new(v)
}

func rulesPending(h *Host, root string, staged bool, ledger jsonx.Value, memory, proposals bool) ([]jsonx.Value, error) {
	approved := rulesApproved(ledger)
	state, err := rulesState(h, root, staged, ledger, memory)
	if err != nil {
		return nil, err
	}
	var items rt.Set[string]
	for _, key := range state.Current.Keys() {
		items.Insert(key)
	}
	includeMemory := memory && !rulesUser(h, root)
	for _, key2 := range approved.Keys() {
		if includeMemory || !strings.HasPrefix(key2, "memory:") {
			items.Insert(key2)
		}
	}
	var changes []jsonx.Value
	var seen rt.Map[string, int]
	for _, item := range slopUnique(items) {
		digest := approved.Lookup(item)
		current := rulesRawItem(state.Current, item)
		if current != nil && digest != nil && hex.EncodeToString(rt.SHA256(*current)) == *digest {
			continue
		}
		rulesItemDiff(item, current, digest != nil, rulesRawItem(state.Kept, item), &seen, &changes)
	}
	if proposals {
		for _, prop := range rulesProposals(h, root) {
			item2 := boardDisplay(prop, "item", "")
			var old *[]byte
			if approved.Lookup(item2) != nil {
				old = rulesRawItem(state.Kept, item2)
			} else {
				old = new([]byte(nil))
			}
			changes = append(changes, rulesProposalDiff(prop, old, &seen))
		}
	}
	return changes, nil
}

func rulesSelect(changes []jsonx.Value, ids []string, all bool) ([]jsonx.Value, error) {
	if all {
		return slices.Clone(changes), nil
	}
	var selected rt.Set[string]
	var chosen []jsonx.Value
	var missing []string
	for _, raw := range ids {
		var exact []int
		var prefixes []int
		for i := range len(changes) {
			v, _ := changes[i].Get("id")
			found := v.AsString()
			if found == nil {
				continue
			}
			id := *found
			if id == raw {
				exact = append(exact, i)
			} else if len(raw) >= 4 && strings.HasPrefix(id, raw) {
				prefixes = append(prefixes, i)
			}
		}
		var hits []int
		if len(exact) == 0 {
			hits = prefixes
		} else {
			hits = exact
		}
		if len(hits) != 1 {
			missing = append(missing, raw)
			continue
		}
		var change jsonx.Value = changes[hits[0]]
		if selected.Insert(boardDisplay(change, "id", "")) {
			chosen = append(chosen, change)
		}
	}
	if !(len(missing) == 0) {
		names := strings.Join(missing, ", ")
		return nil, UsageError{Message: "no single pending change matches " + names + "; run `review` for the current ids"}
	}
	if len(chosen) == 0 {
		return nil, UsageError{Message: "name the change ids to decide, or pass --all"}
	}
	return chosen, nil
}
