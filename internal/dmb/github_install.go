package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ghbInstallUsage string = "Usage: dmb github-app install [--check] [--yes] [--no-autostart] [--brand NAME] [--homepage URL] [--author A] [--reviewer R] [--author-model M] [--reviewer-model M] [--json]\n"

func ghbInstallArgs(args []string) (rt.Map[string, string], error) {
	var flags rt.Map[string, string]
	i := 0
	for i < len(args) {
		key := args[i]
		i++
		if key == "--help" || key == "-h" {
			flags.Insert("--help", "")
			break
		}
		if ciIn([]string{"--check", "--json", "--yes", "--no-autostart"}, key) {
			flags.Insert(key, "")
			continue
		}
		if i == len(args) || !ciIn([]string{"--brand", "--homepage", "--author", "--reviewer", "--author-model", "--reviewer-model"}, key) {
			return rt.Map[string, string]{}, UsageError{Message: "unknown argument " + simDebug(key)}
		}
		flags.Insert(key, args[i])
		i++
	}
	return flags, nil
}

func ghbInstallBrand(h *Host, flags rt.Map[string, string]) (jsonx.Value, error) {
	name, ok := flags.Get("--brand")
	if !ok {
		return ghbBrand(h), nil
	}
	var overrides jsonx.Value = jsonx.Value{}
	v, v2 := flags.Get("--homepage")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		overrides = cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "homepage", B: cockpitStr(result.Value)}})
	}
	v3, err := ghbDerive(name, overrides)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func ghbAgentConfig(agent, model string) jsonx.Value {
	role := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "agent", B: cockpitStr(agent)}})
	if model == "" {
		return role
	}
	return tourPut(role, "model", cockpitStr(model))
}

func ghbBotConfig(brand jsonx.Value, flags rt.Map[string, string], agents []string) jsonx.Value {
	chosen, ok := flags.Get("--author")
	if !ok {
		v, ok2 := rt.At(agents, 0)
		if !ok2 {
			v = "omp"
		}
		chosen = v
	}
	v, _ := flags.Get("--author-model")
	author := ghbAgentConfig(chosen, v)
	v2, ok3 := flags.Get("--reviewer")
	if !ok3 {
		v2 = chosen
	}
	v3, _ := flags.Get("--reviewer-model")
	reviewer := ghbAgentConfig(v2, v3)
	v5 := rt.Tuple2[string, jsonx.Value]{A: "author", B: author}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "reviewer", B: reviewer}
	v7 := rt.Tuple2[string, jsonx.Value]{A: "verifiers", B: tourRows([]jsonx.Value{author, reviewer, author})}
	v8 := rt.Tuple2[string, jsonx.Value]{A: "autonomousMerge", B: jsonx.Bool(true)}
	v9 := rt.Tuple2[string, jsonx.Value]{A: "maxRounds", B: cockpitNum(3)}
	v10 := rt.Tuple2[string, jsonx.Value]{A: "interval", B: cockpitNum(120)}
	v4, _ := brand.Get("mention")
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v6, v7, v8, v9, v10, rt.Tuple2[string, jsonx.Value]{A: "mention", B: v4}})
}

func ghbSaveBot(h *Host, path string, config jsonx.Value) (bool, error) {
	if fileExists(h, path) {
		return false, nil
	}
	dir, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		dir = "."
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return false, UsageError{Message: "failed writing " + path + ": " + gateMapError(failure.Kind)}
	}
	if err := h.Fs.WriteAtomic(path, []byte(prettyJSON(orderedJSON(config))+"\n")); err != nil {
		failure := err.(sys.IoError)
		return false, UsageError{Message: "failed writing " + path + ": " + gateMapError(failure.Kind)}
	}
	return true, nil
}

func ghbInstall(h *Host, rest []string) (byte, error) {
	flags, err := ghbInstallArgs(rest)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("github-app install: " + failure.Message)
		return 2, nil
	}
	if flags.Has("--help") {
		if err := h.Stdio.Write([]byte(ghbInstallUsage)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	brand, err := ghbInstallBrand(h, flags)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("github-app install: " + failure.Message)
		return 1, nil
	}
	dir := ghbConfigDir(h, brand)
	app := nativeJoin(dir, "github-app.json")
	bot := nativeJoin(dir, "bot.json")
	report := ghbReport(h, brand, app, bot)
	if flags.Has("--check") {
		var output string
		if flags.Has("--json") {
			output = prettyJSON(jsonx.Encode(report)) + "\n"
		} else {
			output = ghbCheckText(report, app)
		}
		if err := h.Stdio.Write([]byte(output)); err != nil {
			return 0, err
		}
		if report.Ready {
			return 0, nil
		}
		return 1, nil
	}
	config := ghbBotConfig(brand, flags, report.Agents)
	created, err := ghbSaveBot(h, bot, config)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("github-app install: " + failure.Message)
		return 1, nil
	}
	if flags.Has("--json") {
		v, err := jsonx.Parse(jsonx.Encode(report))
		if err != nil {
			v = jsonx.Value{}
		}
		output2 := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "report", B: v}, rt.Tuple2[string, jsonx.Value]{A: "bot_config", B: cockpitStr(bot)}, rt.Tuple2[string, jsonx.Value]{A: "created", B: jsonx.Bool(created)}})
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(output2)) + "\n")); err != nil {
			return 0, err
		}
	} else if created {
		v, _ := config.Get("author")
		a := boardDisplay(v, "agent", "")
		v2, _ := config.Get("reviewer")
		r := boardDisplay(v2, "agent", "")
		if err := h.Stdio.Write([]byte("  [ok] wrote " + bot + " (author " + a + ", reviewer " + r + ")\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("  [ok] keeping " + bot + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
