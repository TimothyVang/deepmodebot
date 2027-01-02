package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var simDirectives []string = []string{"1. Treat entries as prior experience, with flexibility to choose a different edit.", "2. Check the domain, benchmark, and model behind each entry.", "3. Start with an existing diagnosis when it explains the current failure.", "4. Reuse the rationale and reassess the edit after a benchmark or model change.", "5. Revise, replace, or override a harness modification when new evidence warrants it.", "6. Revisit a tested direction only when new evidence justifies it.", "7. Create a new problem entry when existing diagnoses do not explain the failure.", "8. Give task-specific evidence more weight in similar settings and less when both benchmark and model change."}

func simRenderCount(value jsonx.Value, key string) int {
	found := value.Lookup(key)
	if found == nil {
		return 0
	}
	if found.IsList() {
		return found.Len()
	}
	return 0
}

func simPrompt(data jsonx.Value, role string) string {
	lines := []string{"<self-improvement-memory role=\"" + role + "\" paper=\"" + simPaper + "\">", "Use this record of earlier harness edits before proposing or selecting another (CRSI):"}
	for _, line := range simDirectives {
		lines = append(lines, line)
	}
	carried, _ := data.Get("carried_from")
	if !carried.IsNull() {
		lines = append(lines, "Carried from: "+simJSON(carried))
	}
	aliases, _ := data.Get("aliases")
	if aliases.IsObject() && aliases.Len() > 0 {
		lines = append(lines, "Merged problem aliases: "+simJSON(aliases))
	}
	count := simRenderCount(data, "problems")
	if count > 0 {
		lines = append(lines, "Problems ("+strconv.Itoa(count)+"), every attempt kept, misses included:")
		v, _ := data.Get("problems")
		lines = append(lines, prettyJSON(simJSON(v)))
	} else {
		lines = append(lines, "Problems: none recorded yet; the first accepted harness edit opens P1.")
	}
	lines = append(lines, "</self-improvement-memory>")
	return strings.Join(lines, "\n")
}

func simRenderText(value jsonx.Value, key string) string {
	v, _ := value.Get(key)
	return rt.Or(v.AsString(), "")
}

func simRenderNum(value jsonx.Value, key string) int64 {
	v, _ := value.Get(key)
	return rt.Or(v.AsInt64(), 0)
}

func simMarkdown(data jsonx.Value) string {
	count := simRenderCount(data, "problems")
	lines := []string{"# Self-Improvement Memory: " + strconv.Itoa(count) + " problem(s)", ""}
	problems, _ := data.Get("problems")
	for i := range count {
		found := problems.LookupAt(i)
		if found == nil {
			continue
		}
		v, _ := found.Get("id")
		id := rt.Or(v.AsString(), "?")
		lines = append(lines, "## "+id+": "+simRenderText(*found, "name")+" (opened round "+strconv.FormatInt(simRenderNum(*found, "opened_round"), 10)+")")
		attemptsValue, _ := found.Get("attempts")
		if attemptsValue.IsList() {
			items := attemptsValue.Items()
			for j := range len(items) {
				var a jsonx.Value = items[j]
				who := simRenderText(a, "domain") + " / " + simRenderText(a, "benchmark") + " / " + simRenderText(a, "policy")
				score := strconv.FormatInt(simRenderNum(a, "passed"), 10) + "/" + strconv.FormatInt(simRenderNum(a, "total"), 10)
				lines = append(lines, "- round "+strconv.FormatInt(simRenderNum(a, "round"), 10)+" "+simRenderText(a, "sample")+" ["+who+"] "+score+": "+simRenderText(a, "what"))
				v2, _ := a.Get("files")
				files := simJSON(v2)
				v3, _ := a.Get("predicted")
				predicted := simJSON(v3)
				v4, _ := a.Get("fixed")
				fixed := simJSON(v4)
				v5, _ := a.Get("missed")
				missed := simJSON(v5)
				lines = append(lines, "  files "+files+"; predicted "+predicted+"; fixed "+fixed+"; missed "+missed)
			}
		}
		lines = append(lines, "")
	}
	return rt.TrimEnd(strings.Join(lines, "\n")) + "\n"
}

func simRenderJSON(raw string) (jsonx.Value, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid SIM report"}
	}
	return v, nil
}

func simDiskStore(h *Host, root string) (*SimStore, error) {
	v, err := simLoad(h, root, SimSourceDisk{})
	if err != nil {
		failure := err.(SimError)
		return nil, UsageError{Message: failure.Message}
	}
	return v, nil
}

// Rust joins SIM_REL as one component and preserves its internal slash on Windows.
func simDisplayPath(root string) string {
	dir := nativeJoin(root, ".deepmodebot")
	return dir + "/sim.json"
}

func simInit(h *Host, root string, force bool) (jsonx.Value, error) {
	resolved, err := realPath(h, root)
	if err != nil {
		resolved = root
	}
	path := nativeJoin(resolved, simRel)
	ok := force
	if !ok {
		v, _ := h.Fs.Exists(path)
		ok = !v
	}
	created := ok
	sha := ""
	problems := 0
	if created {
		v2, err := simWrite(h, path, simEmpty(jsonx.Value{}))
		if err != nil {
			return jsonx.Value{}, err
		}
		sha = v2
	} else {
		store, err := simLoadOrEmpty(h, resolved)
		if err != nil {
			return jsonx.Value{}, err
		}
		sha = store.Sha
		problems = simRenderCount(store.Value, "problems")
	}
	v2, err := simRenderJSON(`{"ok":true,"created":` + strconv.FormatBool(created) + ",\"path\":" + jsonx.Encode(simDisplayPath(resolved)) + ",\"sha256\":" + jsonx.Encode(sha) + ",\"problems\":" + strconv.Itoa(problems) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func simTransferSource(h *Host, source string) (SimStore, error) {
	dir := ""
	v, _ := rt.FileNameIn(rt.HostFlavor(), source)
	if v == "sim.json" {
		v2, _ := rt.ParentPathIn(rt.HostFlavor(), source)
		candidate := nativeJoin(v2, "sim/shards")
		if wsIsDir(h, candidate) {
			dir = candidate
		}
	}
	raw, err := simDiskRaw(h, source, dir)
	if err != nil {
		failure := err.(SimError)
		return SimStore{}, UsageError{Message: failure.Message}
	}
	if raw.Sim == nil {
		return SimStore{}, UsageError{Message: "cannot read SIM store: " + source}
	}
	folded, err := simFoldRaw(raw)
	if err != nil {
		failure := err.(SimError)
		return SimStore{}, UsageError{Message: failure.Message}
	}
	if folded == nil {
		return SimStore{}, UsageError{Message: "cannot read SIM store: " + source}
	}
	return *folded, nil
}

func simTransferValue(src SimStore, opts SimArgs) (jsonx.Value, error) {
	var arm string
	if opts.SourceArm == "" {
		arm = "source"
	} else {
		arm = opts.SourceArm
	}
	var carried rt.Map[string, string]
	carried.Insert("arm", arm)
	carried.Insert("into", opts.Into)
	carried.Insert("domain", opts.Domain)
	carried.Insert("benchmark", opts.Benchmark)
	carried.Insert("policy", opts.Policy)
	carried.Insert("mode", opts.Mode)
	carried.Insert("source_sha256", src.Sha)
	origin, err := simRenderJSON(jsonx.Encode(carried))
	if err != nil {
		return jsonx.Value{}, err
	}
	if opts.Mode == "none" {
		return simEmpty(origin), nil
	}
	if opts.Mode == "full" {
		if !src.Value.IsObject() {
			return src.Value, nil
		}
		fields := decisionFields(src.Value)
		v, err := simRenderJSON("1")
		if err != nil {
			return jsonx.Value{}, err
		}
		fields.Insert("schema_version", v)
		fields.Insert("paper", jsonx.String(simPaper))
		fields.Insert("carried_from", origin)
		v2, err := simRenderJSON(jsonx.Encode(fields))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	fields2 := decisionFields(simEmpty(origin))
	v3, _ := src.Value.Get("next_id")
	next := rt.Or(v3.AsInt64(), 1)
	v4, err := simRenderJSON(strconv.FormatInt(next, 10))
	if err != nil {
		return jsonx.Value{}, err
	}
	fields2.Insert("next_id", v4)
	if found := src.Value.Lookup("aliases"); found != nil {
		fields2.Insert("aliases", *found)
	}
	var problems []jsonx.Value
	v5, _ := src.Value.Get("problems")
	if v5.IsList() {
		items := v5.Items()
		for i := range len(items) {
			var p jsonx.Value = items[i]
			if !p.IsObject() {
				continue
			}
			var problem rt.Map[string, jsonx.Value]
			v6, _ := p.Get("id")
			problem.Insert("id", v6)
			v7, _ := p.Get("name")
			problem.Insert("name", v7)
			v8, ok5 := p.Get("opened_round")
			if !ok5 {
				v9, err := simRenderJSON("0")
				if err != nil {
					return jsonx.Value{}, err
				}
				v8 = v9
			}
			problem.Insert("opened_round", v8)
			v10, err := simRenderJSON("[]")
			if err != nil {
				return jsonx.Value{}, err
			}
			problem.Insert("attempts", v10)
			v11, err := simRenderJSON(jsonx.Encode(problem))
			if err != nil {
				return jsonx.Value{}, err
			}
			problems = append(problems, v11)
		}
	}
	v6, err := simRenderJSON(jsonx.Encode(problems))
	if err != nil {
		return jsonx.Value{}, err
	}
	fields2.Insert("problems", v6)
	v7, err := simRenderJSON(jsonx.Encode(fields2))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v7, nil
}

func simTransfer(h *Host, opts SimArgs) (jsonx.Value, error) {
	if opts.Source == nil {
		return jsonx.Value{}, UsageError{Message: "sim transfer requires --from <source sim.json>"}
	}
	source := *opts.Source
	found := opts.Dest
	if found == nil {
		v, err := realPath(h, opts.Root)
		if err != nil {
			v = opts.Root
		}
		found = new(nativeJoin(v, simRel))
	}
	dest := *found
	mode := opts.Mode
	if mode != "none" && mode != "problem-only" && mode != "full" {
		return jsonx.Value{}, UsageError{Message: "mode must be full, problem-only, or none (got " + jsonx.Encode(mode) + ")"}
	}
	v2, err := simTransferSource(h, source)
	if err != nil {
		return jsonx.Value{}, err
	}
	out, err := simTransferValue(v2, opts)
	if err != nil {
		return jsonx.Value{}, err
	}
	sha, err := simWrite(h, dest, out)
	if err != nil {
		return jsonx.Value{}, err
	}
	count := simRenderCount(out, "problems")
	found2 := opts.Dest
	if found2 == nil {
		v3, err := realPath(h, opts.Root)
		if err != nil {
			v3 = opts.Root
		}
		found2 = new(simDisplayPath(v3))
	}
	display := *found2
	v4, err := simRenderJSON(`{"ok":true,"mode":` + jsonx.Encode(mode) + ",\"dest\":" + jsonx.Encode(display) + ",\"sha256\":" + jsonx.Encode(sha) + ",\"problems\":" + strconv.Itoa(count) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}

func simStatus(h *Host, root string) (jsonx.Value, error) {
	resolved, err := realPath(h, root)
	if err != nil {
		resolved = root
	}
	path := jsonx.Encode(simDisplayPath(resolved))
	v, err := simDiskStore(h, resolved)
	if err != nil {
		return jsonx.Value{}, err
	}
	if v == nil {
		enforced := simPresent(h, resolved) || simPolicy(h, resolved).Required
		v2, err := simRenderJSON(`{"exists":false,"path":` + path + `,"sha256":null,"enforced":` + strconv.FormatBool(enforced) + `,"next_id":1,"problems":0,"attempts":0,"carried_from":null,"read_receipt_fresh":false}`)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v2, nil
	}
	attemptsValue := 0
	count := simRenderCount(v.Value, "problems")
	v3, _ := v.Value.Get("problems")
	if v3.IsList() {
		items := v3.Items()
		for i := range len(items) {
			attemptsValue += simRenderCount(items[i], "attempts")
		}
	}
	fresh := simReadReceiptFresh(h, resolved, v.Sha)
	v4, _ := v.Value.Get("next_id")
	next := simJSON(v4)
	v5, _ := v.Value.Get("carried_from")
	carried := simJSON(v5)
	v6, err := simRenderJSON(`{"exists":true,"path":` + path + ",\"sha256\":" + jsonx.Encode(v.Sha) + `,"enforced":true,"next_id":` + next + ",\"problems\":" + strconv.Itoa(count) + ",\"attempts\":" + strconv.Itoa(attemptsValue) + ",\"carried_from\":" + carried + ",\"read_receipt_fresh\":" + strconv.FormatBool(fresh) + "}")
	if err != nil {
		return jsonx.Value{}, err
	}
	return v6, nil
}
