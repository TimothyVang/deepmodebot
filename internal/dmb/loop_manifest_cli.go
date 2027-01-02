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

type LoopManifestArgs struct {
	Action  string
	Path    *string
	JSON    bool
	Force   bool
	Dry     bool
	Product string
	ID      string
	Title   *string
	Check   *string
	Sprint  *int64
	Gate    *string
	Minutes float64
	Slices  []jsonx.Value
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LoopManifestArgs) SetDefaults() {
	v.Minutes = 15.0
}

func loopManifestSlice(raw string) (jsonx.Value, error) {
	message := "--slice requires id:title:check format"
	first, ok := rt.Find(raw, ":")
	if !ok {
		return jsonx.Value{}, DbError{Message: message}
	}
	rest := raw[first+1 : len(raw)]
	second, ok2 := rt.Find(rest, ":")
	if !ok2 {
		return jsonx.Value{}, DbError{Message: message}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("id", cockpitStr(rt.Trim(raw[:first])))
	fields.Insert("title", cockpitStr(rt.Trim(rest[:second])))
	fields.Insert("check", cockpitStr(rt.Trim(rest[second+1:len(rest)])))
	fields.Insert("sprint", cockpitNum(1))
	return rulesObj(fields), nil
}

func loopManifestValue(o *LoopManifestArgs, action string, key, value string) error {
	switch key {
	case "--product":
		o.Product = value
	case "--slice":
		v, err := loopManifestSlice(value)
		if err != nil {
			return err
		}
		o.Slices = append(o.Slices, v)
	case "--id":
		o.ID = value
	case "--title":
		o.Title = new(value)
	case "--check":
		o.Check = new(value)
	case "--sme-gate":
		o.Gate = new(value)
	case "--sprint":
		parsed := rt.Try(rt.ParseInt(value, int64(math.MaxInt64))).Option()
		n := rt.Or(parsed, 0)
		if action == "check" && n < 1 {
			return DbError{Message: "--sprint must be a positive integer"}
		}
		if action == "update" {
			o.Sprint = parsed
		} else {
			o.Sprint = new(n)
		}
	case "--check-minutes":
		v2, _ := rt.ParseFloat(value)
		o.Minutes = v2
		if o.Minutes <= 0.0 || !rt.IsFinite(o.Minutes) {
			return DbError{Message: "--check-minutes must be positive"}
		}
	default:
	}
	return nil
}

func loopManifestArgs(args []string) (LoopManifestArgs, error) {
	if len(args) == 0 {
		return LoopManifestArgs{}, DbError{Message: "loop manifest: expected <init|add|update|check|manifest.json>"}
	}
	explicit := ciIn([]string{"init", "add", "update", "check"}, args[0])
	var action string
	if explicit {
		action = args[0]
	} else {
		action = "check"
	}
	o := LoopManifestArgs{Action: action, Minutes: 15.0}
	var flags []string
	switch action {
	case "init":
		flags = []string{"--product", "--slice", "--force"}
	case "check":
		flags = []string{"--sprint", "--check-minutes", "--dry-run"}
	default:
		flags = []string{"--id", "--title", "--check", "--sprint", "--sme-gate"}
	}
	var i int
	if explicit {
		i = 1
	} else {
		i = 0
	}
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			o.JSON = true
			continue
		}
		if !strings.HasPrefix(key, "-") && o.Path == nil {
			o.Path = new(key)
			continue
		}
		if !slices.Contains(flags, key) {
			return LoopManifestArgs{}, DbError{Message: "manifest " + action + ": unknown arg " + simDebug(key)}
		}
		if key == "--dry-run" {
			o.Dry = true
			continue
		}
		if key == "--force" {
			o.Force = true
			continue
		}
		if i == len(args) {
			return LoopManifestArgs{}, DbError{Message: ""}
		}
		value := args[i]
		i++
		if err := loopManifestValue(&o, action, key, value); err != nil {
			return LoopManifestArgs{}, err
		}
	}
	if o.Path == nil {
		if action == "check" {
			return LoopManifestArgs{}, DbError{Message: "manifest check: manifest path required"}
		}
		return LoopManifestArgs{}, DbError{Message: "manifest " + action + ": path required"}
	}
	return o, nil
}

func loopManifestEditSlice(old jsonx.Value, o LoopManifestArgs) jsonx.Value {
	fields := decisionFields(old)
	if o.Action == "add" {
		fields.Insert("id", cockpitStr(o.ID))
		fields.Insert("title", cockpitStr(""))
		fields.Insert("check", cockpitStr(""))
		fields.Insert("sprint", cockpitNum(1))
		fields.Insert("sme_gate", cockpitStr("none"))
	}
	if o.Title != nil {
		fields.Insert("title", cockpitStr(*o.Title))
	}
	if o.Check != nil {
		fields.Insert("check", cockpitStr(*o.Check))
	}
	if o.Sprint != nil {
		v, err := jsonx.Parse(strconv.FormatInt(*o.Sprint, 10))
		if err != nil {
			v = jsonx.Value{}
		}
		fields.Insert("sprint", v)
	}
	if o.Gate != nil {
		fields.Insert("sme_gate", cockpitStr(*o.Gate))
	}
	return rulesObj(fields)
}

func loopManifestEdit(h *Host, path string, o LoopManifestArgs) (jsonx.Value, error) {
	if o.Action == "init" {
		if !o.Force {
			v, _ := h.Fs.Exists(path)
			if v {
				return jsonx.Value{}, DbError{Message: "manifest " + path + " already exists (use --force to overwrite)"}
			}
		}
		var fields rt.Map[string, jsonx.Value]
		fields.Insert("product", cockpitStr(o.Product))
		fields.Insert("sme_gate", cockpitStr("none"))
		fields.Insert("slices", tourRows(o.Slices))
		return rulesObj(fields), nil
	}
	raw, err := loopReadText(h, path, "read manifest failed")
	if err != nil {
		return jsonx.Value{}, err
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, DbError{Message: "parse manifest failed: " + guardJSONError(raw, bad)}
	}
	v, _ := data.Get("slices")
	if !v.IsList() {
		return jsonx.Value{}, DbError{Message: "manifest missing slices array"}
	}
	rows := rulesRows(data, "slices")
	if o.Action == "add" {
		rows = append(rows, loopManifestEditSlice(jsonx.Value{}, o))
	} else {
		found := false
		for i := range len(rows) {
			v2, _ := rows[i].Get("id")
			found2 := v2.AsString()
			if found2 == nil {
				continue
			}
			if rt.Trim(*found2) != rt.Trim(o.ID) {
				continue
			}
			rows[i] = loopManifestEditSlice(rows[i], o)
			found = true
			break
		}
		if !found {
			return jsonx.Value{}, DbError{Message: "slice id " + simDebug(o.ID) + " not found in manifest"}
		}
	}
	return tourPut(data, "slices", tourRows(rows)), nil
}

func loopManifestSave(h *Host, path string, o LoopManifestArgs) (jsonx.Value, error) {
	data, err := loopManifestEdit(h, path, o)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := loopValidateManifestValue(data, "manifest "+o.Action); err != nil {
		return jsonx.Value{}, err
	}
	if o.Action == "init" {
		if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil && !(result.Value == "") {
			if err := h.Fs.MakeDirAll(result.Value); err != nil {
				failure := err.(sys.IoError)
				return jsonx.Value{}, DbError{Message: "create dir failed: " + gateMapError(failure.Kind)}
			}
		}
	}
	text := prettyJSON(orderedJSON(data)) + "\n"
	if err := h.Fs.WriteAtomic(path, []byte(text)); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, DbError{Message: "write manifest failed: " + gateMapError(failure.Kind)}
	}
	return data, nil
}

func loopManifestCheck(h *Host, path string, o LoopManifestArgs) (byte, string, error) {
	root, err := loopProjectRoot(h, path)
	if err != nil {
		v, err := rt.ParentPathIn(rt.HostFlavor(), wsAbsolute(h, path))
		if err != nil {
			v = "."
		}
		root = v
	}
	rel, data, err := loopLoadManifest(h, path, root, "manifest")
	if err != nil {
		return 0, "", err
	}
	if o.Dry {
		scope := loopBuildScopeSummary(rel, data, o.Sprint, nil, nil)
		if o.JSON {
			return 0, prettyJSON(orderedJSON(scope)) + "\n", nil
		}
		return 0, "manifest valid: " + boardDisplay(data, "product", "") + " (" + strconv.FormatInt(boardRenderScore(scope, "total_slices"), 10) + " slices)\n", nil
	}
	code, text, summary := loopEvaluateManifest(h, data, root, []string{rel}, o.Minutes, o.Sprint)
	var output string
	if o.JSON {
		output = prettyJSON(orderedJSON(summary)) + "\n"
	} else {
		output = text
	}
	var status byte
	if code == nil {
		status = 5
	} else if code != nil && *code == 0 {
		status = 0
	} else {
		status = byte(max(1, min(255, *code)))
	}
	return status, output, nil
}

func loopManifestCLI(h *Host, args []string) (byte, error) {
	o, err := loopManifestArgs(args)
	if err != nil {
		failure := err.(DbError)
		if !(failure.Message == "") {
			h.Stdio.Eprintln(failure.Message)
		}
		return 2, nil
	}
	path := rt.Or(o.Path, "")
	if o.Action == "check" {
		status, output, err := loopManifestCheck(h, path, o)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln(failure.Message)
			return 1, nil
		}
		if err := h.Stdio.Write([]byte(output)); err != nil {
			return 0, err
		}
		return status, nil
	}
	data, err := loopManifestSave(h, path, o)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("manifest " + o.Action + ": " + failure.Message)
		return 1, nil
	}
	var result string
	if o.JSON {
		result = prettyJSON(orderedJSON(data))
	} else {
		switch o.Action {
		case "init":
			result = "initialized manifest " + path
		case "add":
			result = "added slice " + o.ID + " to " + path
		default:
			result = "updated slice " + o.ID + " in " + path
		}
	}
	if err := h.Stdio.Write([]byte(result + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
