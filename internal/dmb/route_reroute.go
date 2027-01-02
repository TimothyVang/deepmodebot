package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// A response may contain prose after a JSON value. Locate its closing brace
// without counting delimiters printed inside quoted strings.
func rerouteEnd(text string, start int) *int {
	depth := 0
	quoted := false
	escaped := false
	end := len(text)
	for i := start; i < end; i++ {
		ch := text[i]
		if escaped {
			escaped = false
			continue
		}
		if quoted && ch == 92 {
			escaped = true
			continue
		}
		if ch == 34 {
			quoted = !quoted
			continue
		}
		if quoted {
			continue
		}
		if ch == 123 || ch == 91 {
			depth++
			if depth >= 128 {
				return nil
			}
		}
		if ch == 125 || ch == 93 {
			depth--
			if depth == 0 {
				return new(i + 1)
			}
		}
	}
	return nil
}

func routeExtract(raw string) (jsonx.Value, error) {
	text := rt.Trim(raw)
	if text == "" {
		return jsonx.Value{}, DbError{Message: "empty LLM response"}
	}
	outer, err := jsonx.Parse(text)
	if err != nil {
		outer = jsonx.Value{}
	}
	if outer.Lookup("primary_mode") != nil {
		return outer, nil
	}
	for _, key := range []string{"result", "response", "text", "output", "content", "message"} {
		value, ok := outer.Get(key)
		if !ok {
			continue
		}
		if value.Lookup("primary_mode") != nil {
			return value, nil
		}
		if value.IsString() {
			inner := value.Text()
			if strings.Contains(inner, "{") {
				text = rt.Trim(inner)
				break
			}
		}
	}
	fence := compileRule("```(?:json)?\\s*(\\{[\\s\\S]*?\\})\\s*```")
	if found := findRule(fence, text, 0); found != nil {
		parsed, err := jsonx.Parse(found.Groups[1])
		if err != nil {
			parsed = jsonx.Value{}
		}
		if parsed.IsObject() {
			return parsed, nil
		}
	}
	var best jsonx.Value = jsonx.Value{}
	span := 0
	for i := range len(text) {
		if text[i] != 123 {
			continue
		}
		found2 := rerouteEnd(text, i)
		if found2 == nil {
			continue
		}
		obj, err := jsonx.Parse(text[i:*found2])
		if err != nil {
			continue
		}
		if obj.Lookup("primary_mode") != nil {
			return obj, nil
		}
		if *found2-i > span {
			best = obj
			span = *found2 - i
		}
	}
	if span > 0 {
		return best, nil
	}
	return jsonx.Value{}, DbError{Message: "could not locate JSON object in LLM output: " + simDebug(firstChars(text, 200))}
}

type RerouteOptions struct {
	Root     string
	Mode     string
	Size     string
	Attempts int
	Shapes   int
	JSON     bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RerouteOptions) SetDefaults() {
	v.Shapes = 1
}

type RerouteReport struct {
	AddPrinciples   []string    `json:"add_principles,required"`
	AddTechniques   []string    `json:"add_techniques,required"`
	CurrentMode     string      `json:"current_mode,required"`
	CurrentSize     string      `json:"current_size,required"`
	RecommendedMode string      `json:"recommended_mode,required"`
	RecommendedSize string      `json:"recommended_size,required"`
	RepoFacts       jsonx.Value `json:"repo_facts,required"`
	RerouteNeeded   bool        `json:"reroute_needed,required"`
	Triggers        []string    `json:"triggers,required"`
}

func rerouteEvaluate(opts RerouteOptions, facts jsonx.Value) RerouteReport {
	size := opts.Size
	mode := opts.Mode
	var triggers []string
	var techniques rt.Set[string]
	var principles []string
	measured := boardDisplay(facts, "diff_size", "none")
	if upgradeRank(measured) > upgradeRank(size) {
		v, _ := facts.Get("diff_files")
		files := v.Encode()
		triggers = append(triggers, "diff grew from "+size+" to "+measured+" ("+files+" files)")
		size = measured
	}
	paths := rulesRows(facts, "diff_sensitive_paths")
	if !(len(paths) == 0) {
		var preview []string
		for i := range min(3, len(paths)) {
			if found := paths[i].AsString(); found != nil {
				preview = append(preview, *found)
			}
		}
		triggers = append(triggers, "diff touched sensitive path(s): "+simDebugList(preview))
		if size == "none" || size == "S" {
			size = "M"
		}
		techniques.Insert("security-audit")
		techniques.Insert("self-grill")
	}
	if opts.Attempts >= 2 {
		triggers = append(triggers, strconv.Itoa(opts.Attempts)+" failed attempts sharing a premise -> pause and apply attack-the-premise")
		techniques.Insert("self-grill")
		principles = append(principles, "attack-the-premise")
		if mode == "bug-fix" || mode == "feature" {
			mode = "investigation"
		}
	}
	if opts.Shapes >= 2 {
		triggers = append(triggers, strconv.Itoa(opts.Shapes)+" competing design shapes -> sketch with architect or arena")
		var v string
		if opts.Shapes == 2 {
			v = "architect"
		} else {
			v = "arena"
		}
		techniques.Insert(v)
	}
	v2, _ := facts.Get("diff_added_comments")
	comments := rt.Or(v2.AsInt(), 0)
	if comments > 0 {
		triggers = append(triggers, "diff added "+strconv.Itoa(comments)+" code comment(s) -> run no-comments")
		techniques.Insert("no-comments")
	}
	v3, _ := facts.Get("diff_workaround_smells")
	smells := rt.Or(v3.AsInt(), 0)
	if smells > 0 {
		triggers = append(triggers, "diff added "+strconv.Itoa(smells)+" workaround smell(s) -> run self-grill")
		techniques.Insert("self-grill")
	}
	return RerouteReport{
		AddPrinciples:   principles,
		AddTechniques:   slopUnique(techniques),
		CurrentMode:     opts.Mode,
		CurrentSize:     opts.Size,
		RecommendedMode: mode,
		RecommendedSize: size,
		RepoFacts:       facts,
		RerouteNeeded:   !(len(triggers) == 0),
		Triggers:        triggers,
	}
}

func rerouteParse(args []string) (RerouteOptions, error) {
	opts := RerouteOptions{Root: "", Mode: "", Size: "", Shapes: 1}
	var seen rt.Set[string]
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			opts.JSON = true
			continue
		}
		if !ciIn([]string{"--root", "--current-mode", "--current-size", "--failed-attempts", "--competing-shapes"}, flag) {
			return RerouteOptions{}, DbError{Message: "autoroute reroute: unknown arg " + simDebug(flag)}
		}
		value, ok := rt.At(args, i)
		if !ok {
			return RerouteOptions{}, DbError{Message: "missing value for " + flag}
		}
		i++
		seen.Insert(flag)
		switch flag {
		case "--root":
			opts.Root = value
		case "--current-mode":
			opts.Mode = value
		case "--current-size":
			opts.Size = value
		default:
			var digits string
			if strings.HasPrefix(value, "+") {
				digits = value[1:]
			} else {
				digits = value
			}
			n, err := rt.ParseCount(digits)
			if err != nil {
				return RerouteOptions{}, DbError{Message: "invalid " + flag}
			}
			if flag == "--failed-attempts" {
				opts.Attempts = n
			} else {
				opts.Shapes = n
			}
		}
	}
	if !seen.Has("--root") || !seen.Has("--current-mode") || !seen.Has("--current-size") {
		return RerouteOptions{}, DbError{Message: "autoroute reroute requires --root, --current-mode, --current-size"}
	}
	return opts, nil
}

func rerouteCLI(h *Host, args []string) (byte, error) {
	opts, err := rerouteParse(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	facts, err := routeFacts(h, new(opts.Root))
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("autoroute reroute: " + failure.Message)
		return 2, nil
	}
	res := rerouteEvaluate(opts, facts)
	if opts.JSON {
		value, err := jsonx.Parse(jsonx.Encode(res))
		if err != nil {
			value = jsonx.Value{}
		}
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(value)) + "\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("reroute_needed=" + strconv.FormatBool(res.RerouteNeeded) + " mode=" + res.CurrentMode + "->" + res.RecommendedMode + " size=" + res.CurrentSize + "->" + res.RecommendedSize + " add=" + jsonx.Encode(res.AddTechniques) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
