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

type BoardInput struct {
	ID         string
	Title      string
	ProofKind  string
	ProofCmd   string
	Subchecks  []BoardCheck
	GapTo100   string
	NextAction string
}

func boardSafeID(id string) bool {
	if id == "" || len(id) > 48 || !rt.IsASCIIAlnum(id[0]) {
		return false
	}
	for _, c := range []byte(id) {
		if !rt.IsASCIIAlnum(c) && c != 46 && c != 95 && c != 45 {
			return false
		}
	}
	return true
}

func boardMulti(args []string, flag string) []string {
	var values []string
	i := 0
	prefixValue := flag + "="
	for i < len(args) {
		if args[i] == flag {
			if i+1 < len(args) {
				values = append(values, args[i+1])
			}
			i += 2
			continue
		}
		if strings.HasPrefix(args[i], prefixValue) {
			values = append(values, args[i][len(prefixValue):len(args[i])])
		}
		i++
	}
	return values
}

// Only split the leading fields. Pipes in the last field belong to the proof.
func boardParts(raw string, limit int) []string {
	var fields []string
	at := 0
	for len(fields)+1 < limit {
		n, ok := rt.Find(raw[at:len(raw)], "|")
		if !ok {
			break
		}
		fields = append(fields, rt.Trim(raw[at:at+n]))
		at += n + 1
	}
	fields = append(fields, rt.Trim(raw[at:len(raw)]))
	return fields
}

func boardValidateLabel(id, title string) error {
	if !boardSafeID(id) {
		return DbError{Message: "invalid spec id " + jsonx.Encode(id)}
	}
	if len(title) < 3 {
		return DbError{Message: "spec " + id + " title is too short"}
	}
	return nil
}

func boardProofTarget(id string, kind, command string, json bool) (string, error) {
	if kind == "cmd" || kind == "test" {
		v, err := boardValidateCmd(command)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if kind != "artifact" && kind != "critic" {
		var field string
		if json {
			field = "proof_kind"
		} else {
			field = "proof kind"
		}
		return "", DbError{Message: "spec " + id + " " + field + " " + jsonx.Encode(kind) + ` must be one of ["cmd", "test", "artifact", "critic"]`}
	}
	if command == "" {
		var field2 string
		if json {
			field2 = "proof_cmd/target"
		} else {
			field2 = "target path/criteria"
		}
		return "", DbError{Message: "spec " + id + " " + kind + " proof requires a non-empty " + field2}
	}
	return command, nil
}

func boardParseSpec(raw string) (BoardInput, error) {
	fields := boardParts(raw, 3)
	if len(fields) < 3 {
		return BoardInput{}, DbError{Message: "invalid --spec " + jsonx.Encode(raw) + "; expected 'ID|Title|cmd:<command>' or 'ID|Title|artifact:<path>'"}
	}
	id := fields[0]
	title := fields[1]
	if err := boardValidateLabel(id, title); err != nil {
		return BoardInput{}, err
	}
	proof := fields[2]
	colon, ok := rt.Find(proof, ":")
	if !ok {
		return BoardInput{}, DbError{Message: "spec " + id + " proof " + jsonx.Encode(proof) + " must start with cmd:, artifact:, or critic:"}
	}
	kind := rt.AsciiLower(rt.Trim(proof[:colon]))
	target, err := boardProofTarget(id, kind, rt.Trim(proof[colon+1:len(proof)]), false)
	if err != nil {
		return BoardInput{}, err
	}
	gap := "Not implemented yet; satisfy '" + title + "' and pass " + kind + ":" + target
	next := "Implement " + id + " (" + title + ") and verify with " + kind + ":" + target
	return BoardInput{ID: id, Title: title, ProofKind: kind, ProofCmd: target, GapTo100: gap, NextAction: next}, nil
}

func boardSubproof(kind, command string) (string, error) {
	if kind == "" && command == "" {
		return "", nil
	}
	if kind != "cmd" && kind != "test" {
		return "", DbError{Message: "subcheck proof requires cmd: or test:"}
	}
	v, err := boardValidateCmd(command)
	if err != nil {
		return "", err
	}
	return v, nil
}

func boardJSONChecks(id string, obj jsonx.Value) ([]BoardCheck, error) {
	raw, ok := obj.Get("subchecks")
	if !ok {
		return []BoardCheck{}, nil
	}
	if !raw.IsList() {
		return nil, DbError{Message: "spec " + id + " subchecks must be an array"}
	}
	items := raw.Items()
	var checks []BoardCheck
	var ids rt.Set[string]
	for i := range len(items) {
		var label string
		if found := items[i].AsString(); found != nil {
			label = rt.Trim(*found)
		} else if value := items[i]; value.IsObject() {
			label = rt.Trim(boardDisplay(items[i], "label", ""))
		} else {
			return nil, DbError{Message: "spec " + id + " has invalid subcheck entry"}
		}
		cid := rt.Trim(boardDisplay(items[i], "id", ""))
		if cid == "" {
			cid = "c" + strconv.Itoa(i+1)
		}
		if !boardSafeID(cid) || ids.Has(cid) || len(label) < 2 {
			return nil, DbError{Message: "spec " + id + " has invalid or duplicate subcheck " + jsonx.Encode(cid)}
		}
		ids.Insert(cid)
		kind := rt.Trim(boardDisplay(items[i], "proof_kind", ""))
		cmd, err := boardSubproof(kind, rt.Trim(boardDisplay(items[i], "proof_cmd", "")))
		if err != nil {
			return nil, err
		}
		checks = append(checks, BoardCheck{ID: cid, Label: label, Passed: false, ProofKind: kind, ProofCmd: cmd})
	}
	return checks, nil
}

func boardNormalizeSpec(obj jsonx.Value) (BoardInput, error) {
	if !obj.IsObject() {
		return BoardInput{}, DbError{Message: "each spec entry must be a JSON object"}
	}
	id := rt.Trim(boardDisplay(obj, "id", ""))
	title := rt.Trim(boardDisplay(obj, "title", ""))
	if err := boardValidateLabel(id, title); err != nil {
		return BoardInput{}, err
	}
	kind := rt.AsciiLower(rt.Trim(boardDisplay(obj, "proof_kind", "cmd")))
	proof, ok := obj.Get("proof_cmd")
	if !ok {
		v, ok2 := obj.Get("proof")
		if !ok2 {
			v2, _ := obj.Get("check")
			v = v2
		}
		proof = v
	}
	target, err := boardProofTarget(id, kind, rt.Trim(rt.Or(proof.AsString(), "")), true)
	if err != nil {
		return BoardInput{}, err
	}
	checks, err := boardJSONChecks(id, obj)
	if err != nil {
		return BoardInput{}, err
	}
	gap := rt.Trim(boardDisplay(obj, "gap_to_100", ""))
	if gap == "" {
		gap = "Not implemented yet; satisfy '" + title + "' and pass " + kind + ":" + target
	}
	next := rt.Trim(boardDisplay(obj, "next_action", ""))
	if next == "" {
		next = "Implement " + id + " (" + title + ") and run verify"
	}
	return BoardInput{ID: id, Title: title, ProofKind: kind, ProofCmd: target, Subchecks: checks, GapTo100: gap, NextAction: next}, nil
}

func boardAddChecks(specs *[]BoardInput, args []string) error {
	var indices rt.Map[string, int]
	for i := range len(*specs) {
		if indices.Has((*specs)[i].ID) {
			return DbError{Message: "duplicate spec id: " + (*specs)[i].ID}
		}
		indices.Insert((*specs)[i].ID, i)
	}
	for _, raw := range boardMulti(args, "--subcheck") {
		fields := boardParts(raw, 4)
		if len(fields) < 3 || !boardSafeID(fields[1]) || len(fields[2]) < 2 {
			return DbError{Message: "invalid --subcheck " + jsonx.Encode(raw)}
		}
		idx, ok := indices.Get(fields[0])
		if !ok {
			return DbError{Message: "subcheck references unknown spec " + fields[0]}
		}
		for _, check := range (*specs)[idx].Subchecks {
			if check.ID == fields[1] {
				return DbError{Message: "duplicate subcheck " + fields[1] + " for " + fields[0]}
			}
		}
		kind := ""
		command := ""
		if len(fields) == 4 {
			colon, ok2 := rt.Find(fields[3], ":")
			if !ok2 {
				return DbError{Message: "subcheck proof requires cmd: or test:"}
			}
			kind = fields[3][:colon]
			v, err := boardSubproof(kind, fields[3][colon+1:len(fields[3])])
			if err != nil {
				return err
			}
			command = v
		}
		(*specs)[idx].Subchecks = append((*specs)[idx].Subchecks, BoardCheck{ID: fields[1], Label: fields[2], Passed: false, ProofKind: kind, ProofCmd: command})
	}
	return nil
}

func boardReadSpecs(specs *[]BoardInput, text, source string) error {
	obj, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return DbError{Message: guardJSONError(text, bad)}
	}
	list, ok := obj.Get("specs")
	if !ok {
		list = obj
	}
	if !list.IsList() {
		return DbError{Message: source + " must be an array or object with 'specs'"}
	}
	items := list.Items()
	for i := range len(items) {
		v, err := boardNormalizeSpec(items[i])
		if err != nil {
			return err
		}
		*specs = append(*specs, v)
	}
	return nil
}

func boardInputs(h *Host, args []string) ([]BoardInput, error) {
	var specs []BoardInput
	path := rt.Or(boardOption(args, "--specs-json"), "")
	if !(path == "") {
		text, err := h.Fs.ReadText(path)
		if err != nil {
			switch failure := err.(type) {
			case rt.Malformed:
				return nil, DbError{Message: "read " + path + ": stream did not contain valid UTF-8"}
			case sys.IoError:
				return nil, DbError{Message: "read " + path + ": " + gateMapError(failure.Kind)}
			default:
				panic("unreachable")
			}
		}
		if err := boardReadSpecs(&specs, text, "specs-json"); err != nil {
			return nil, err
		}
	}
	if slices.Contains(args, "--stdin") {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			failure := err.(sys.IoError)
			return nil, DbError{Message: gateMapError(failure.Kind)}
		}
		text, err := rt.Text(bytesValue)
		if err != nil {
			return nil, DbError{Message: "stream did not contain valid UTF-8"}
		}
		if err := boardReadSpecs(&specs, text, "stdin JSON"); err != nil {
			return nil, err
		}
	}
	for _, raw := range boardMulti(args, "--spec") {
		v, err := boardParseSpec(raw)
		if err != nil {
			return nil, err
		}
		specs = append(specs, v)
	}
	if len(specs) == 0 {
		return nil, DbError{Message: "init requires at least one spec via --spec, --specs-json, or --stdin"}
	}
	if err := boardAddChecks(&specs, args); err != nil {
		return nil, err
	}
	return specs, nil
}
