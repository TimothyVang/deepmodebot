package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ImpactPlanOptions struct {
	ID        string
	Controls  bool
	Baseline  string
	Candidate string
	Model     string
	Retire    string
	Compress  string
	MaxCost   float64
	MaxTime   string
	Corpus    string
	Excluded  []string
	Image     string
	Seed      jsonx.Value
	Limit     int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ImpactPlanOptions) SetDefaults() {
	v.Image = "node:24-slim"
	v.Seed = cockpitNum(7)
	v.Limit = 180
}

func impactPlanFlag(opt *ImpactPlanOptions, action string, key, value string) error {
	if key == "--id" {
		opt.ID = value
		return nil
	}
	if action == "run" && key == "--limit" {
		limit, _ := rt.ParseCount(value)
		if limit < 1 || limit > 180 {
			return UsageError{Message: "--limit must be in 1..180"}
		}
		opt.Limit = limit
		return nil
	}
	if action != "plan" {
		return UsageError{Message: "unrecognized option " + key}
	}
	switch key {
	case "--corpus":
		opt.Corpus = value
	case "--exclude":
		opt.Excluded = append(opt.Excluded, value)
	case "--image":
		opt.Image = value
	case "--seed":
		seed, err := jsonx.Parse(value)
		if err != nil {
			seed = jsonx.Value{}
		}
		if !evalInteger(seed) {
			return UsageError{Message: "invalid --seed"}
		}
		opt.Seed = seed
	case "--model":
		opt.Model = value
	case "--baseline":
		opt.Baseline = value
	case "--candidate":
		opt.Candidate = value
	case "--retire-skill":
		opt.Retire = value
	case "--compress-skill":
		opt.Compress = value
	case "--max-time":
		opt.MaxTime = value
	case "--max-cost":
		v, err := rt.ParseFloat(value)
		if err != nil {
			return UsageError{Message: "invalid --max-cost"}
		}
		opt.MaxCost = v
	default:
		return UsageError{Message: "unrecognized option " + key}
	}
	return nil
}

func impactPlanOptions(args []string) (ImpactPlanOptions, error) {
	opt := ImpactPlanOptions{Controls: slices.Contains(args, "--controls"), Image: "node:24-slim", Seed: cockpitNum(7), Limit: 180}
	i := 1
	for i < len(args) {
		arg := args[i]
		i++
		if args[0] == "plan" && arg == "--controls" || args[0] == "run" && arg == "--allow-model-runs" {
			continue
		}
		pair := rt.SplitN(arg, "=", 2)
		var value string
		if len(pair) == 2 {
			value = pair[1]
		} else {
			if i == len(args) || strings.HasPrefix(args[i], "--") {
				return ImpactPlanOptions{}, UsageError{Message: "missing value for " + arg}
			}
			i++
			value = args[i-1]
		}
		if err := impactPlanFlag(&opt, args[0], pair[0], value); err != nil {
			return ImpactPlanOptions{}, err
		}
	}
	if !impactValidID(opt.ID) {
		return ImpactPlanOptions{}, UsageError{Message: "invalid impact run ID"}
	}
	if args[0] == "plan" {
		if !opt.Controls {
			if err := impactAgentCaps(opt); err != nil {
				return ImpactPlanOptions{}, err
			}
		} else if !(opt.Compress == "") || !(opt.Retire == "") || !(opt.Model == "") || !(opt.Baseline == "") || !(opt.Candidate == "") {
			return ImpactPlanOptions{}, UsageError{Message: "controls use the original and reference trees, never agents"}
		}
	}
	return opt, nil
}

func impactReadCorpus(h *Host, path string) (jsonx.Value, error) {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return jsonx.Value{}, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
		default:
			return jsonx.Value{}, UsageError{Message: "invalid UTF-8 in " + path}
		}
	}
	v, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: guardJSONError(text, bad)}
	}
	return v, nil
}

func impactFreezeSettings(h *Host, root string, opt ImpactPlanOptions) (jsonx.Value, error) {
	v, err := outcomeLocalImage(h, root, []string{opt.Image})
	if err != nil {
		return jsonx.Value{}, err
	}
	image := rt.Trim(v)
	var settings jsonx.Value
	if opt.Controls {
		settings = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mode", B: cockpitStr("controls")}})
	} else {
		v2, err := impactAgentSettings(h, root, opt)
		if err != nil {
			return jsonx.Value{}, err
		}
		settings = v2
	}
	return tourPut(settings, "image", cockpitStr(image)), nil
}

func impactPlanCreate(h *Host, root string, opt ImpactPlanOptions) (jsonx.Value, error) {
	standard := "evals/impact/corpus.json"
	original := nativeJoin(root, standard)
	var path string
	if !(opt.Corpus == "") {
		path = nativeJoin(root, opt.Corpus)
	} else if fileExists(h, original) {
		path = original
	} else {
		path = nativeJoin(rt.Or(assetsRoot(h), root), standard)
	}
	tasks, err := impactReadCorpus(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	var excluded []jsonx.Value
	for _, name := range opt.Excluded {
		data, err := impactReadCorpus(h, nativeJoin(root, name))
		if err != nil {
			return jsonx.Value{}, err
		}
		v, err := impactSummaryArray(data, "expected an array of excluded tasks")
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, item := range v {
			excluded = append(excluded, item)
		}
	}
	publicControls := opt.Corpus == "" || wsReal(h, path) == wsReal(h, original)
	if !publicControls && !opt.Controls {
		var publicPath string
		if fileExists(h, original) {
			publicPath = original
		} else {
			publicPath = nativeJoin(rt.Or(assetsRoot(h), root), standard)
		}
		v, err := impactReadCorpus(h, publicPath)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := impactSummaryArray(v, "expected public controls")
		if err != nil {
			return jsonx.Value{}, err
		}
		for _, item := range v2 {
			excluded = append(excluded, item)
		}
	}
	cases, err := impactCases(tasks, excluded)
	if err != nil {
		return jsonx.Value{}, err
	}
	settings, err := impactFreezeSettings(h, root, opt)
	if err != nil {
		return jsonx.Value{}, err
	}
	settings = tourPut(settings, "excluded_sha256", cockpitStr(reviewScoreDigest(tourRows(excluded))))
	settings = tourPut(settings, "public_controls", jsonx.Bool(publicControls))
	v3, err := isumManifest(cases, opt.Seed)
	if err != nil {
		return jsonx.Value{}, err
	}
	plan := tourPut(v3, "settings", settings)
	fingerprint := reviewScoreDigest(plan)
	parent, err := workflowInside(h, root, ".scratch/impact")
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := f2pMkdir(h, parent); err != nil {
		return jsonx.Value{}, err
	}
	folder := nativeJoin(parent, opt.ID)
	if err := freezeNewDir(h, folder); err != nil {
		return jsonx.Value{}, err
	}
	if err := impactPublishMarker(h, folder, "tasks.json", tasks, ""); err != nil {
		return jsonx.Value{}, err
	}
	if err := impactPublishMarker(h, folder, "plan.json", plan, ""); err != nil {
		return jsonx.Value{}, err
	}
	if err := impactPublishMarker(h, folder, "digest.json", cockpitStr(fingerprint), ""); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "manifest", B: cockpitStr(fingerprint)}, rt.Tuple2[string, jsonx.Value]{A: "assignments", B: cockpitNum(len(rulesRows(plan, "assignments")))}, rt.Tuple2[string, jsonx.Value]{A: "settings", B: settings}}), nil
}

type ImpactFrozen struct {
	Relative string
	Folder   string
	Plan     jsonx.Value
	Cases    jsonx.Value
	Digest   string
}

func impactFrozen(h *Host, root, id string) (ImpactFrozen, error) {
	if !impactValidID(id) {
		return ImpactFrozen{}, UsageError{Message: "invalid impact run ID"}
	}
	relative := ".scratch/impact/" + id
	folder, err := impactEvidenceDirectory(h, root, relative)
	if err != nil {
		return ImpactFrozen{}, err
	}
	v, err := impactReadObject(h, folder, "plan.json")
	if err != nil {
		return ImpactFrozen{}, err
	}
	if v == nil {
		return ImpactFrozen{}, UsageError{Message: "missing plan.json"}
	}
	var plan jsonx.Value = *v
	v2, err := impactReadArtifact(h, folder, "tasks.json")
	if err != nil {
		return ImpactFrozen{}, err
	}
	if v2 == nil {
		return ImpactFrozen{}, UsageError{Message: "missing tasks.json"}
	}
	data := *v2
	raw, err := rt.Text(data)
	if err != nil {
		return ImpactFrozen{}, UsageError{Message: "invalid UTF-8 in tasks.json"}
	}
	tasks, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return ImpactFrozen{}, UsageError{Message: guardJSONError(raw, bad)}
	}
	cases, err := impactCases(tasks, []jsonx.Value{})
	if err != nil {
		return ImpactFrozen{}, err
	}
	pin, err := isumPinned(h, folder, "")
	if err != nil {
		return ImpactFrozen{}, err
	}
	if _, err := isumValidate(cockpitStr(impactCanonical(plan, false, false)), cases, pin); err != nil {
		return ImpactFrozen{}, err
	}
	return ImpactFrozen{Relative: relative, Folder: folder, Plan: plan, Cases: cases, Digest: rt.Or(pin.AsString(), "")}, nil
}
