package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const brandDemoAlt string = "Illustrated walk-through of a PR conversation: kickoff, conflict merge, review, answer, re-review, a three-verifier panel, and the merge gate."

const brandDemoCaption string = "How a PR moves through the bots. Every turn is a comment in the PR thread, and only a panel pass merges it."

func brandPluginFields(fields *rt.Map[string, jsonx.Value], d BrandSpec) {
	fields.Insert("name", jsonx.String(d.Slug))
	fields.Insert("description", jsonx.String(d.Description))
	fields.Insert("homepage", jsonx.String(d.Homepage))
	fields.Insert("repository", jsonx.String("https://github.com/"+d.Repo))
}

func brandMarketplace(obj jsonx.Value, d BrandSpec) jsonx.Value {
	fields := decisionFields(obj)
	fields.Insert("name", jsonx.String(d.Slug))
	var owner rt.Map[string, jsonx.Value]
	owner.Insert("name", jsonx.String(d.Author.Name))
	fields.Insert("owner", rulesObj(owner))
	metadata, _ := obj.Get("metadata")
	if metadata.IsObject() {
		meta := decisionFields(metadata)
		meta.Insert("description", jsonx.String(d.Name+": "+d.Tagline))
		fields.Insert("metadata", rulesObj(meta))
	}
	v, _ := obj.Get("plugins")
	if v.IsList() {
		var updated []jsonx.Value
		for _, item := range rulesRows(obj, "plugins") {
			if !item.IsObject() {
				updated = append(updated, item)
				continue
			}
			plugin := decisionFields(item)
			brandPluginFields(&plugin, d)
			plugin.Insert("source", jsonx.String("./plugins/"+d.Slug))
			updated = append(updated, rulesObj(plugin))
		}
		v2, err := jsonx.Parse(jsonx.Encode(updated))
		if err != nil {
			v2 = jsonx.Value{}
		}
		fields.Insert("plugins", v2)
	}
	return rulesObj(fields)
}

func brandManifestValue(obj jsonx.Value, d BrandSpec, kind string) jsonx.Value {
	if !obj.IsObject() {
		return obj
	}
	if kind == "marketplace" {
		return brandMarketplace(obj, d)
	}
	fields := decisionFields(obj)
	if kind == "runtime" {
		fields.Insert("name", jsonx.String(d.Slug))
		fields.Insert("description", jsonx.String(d.Description))
		fields.Insert("homepage", jsonx.String(d.Homepage))
		fields.Insert("mention", jsonx.String(d.BotTrigger))
		fields.Insert("branchPrefix", jsonx.String(d.Slug))
		fields.Insert("repoConfigFile", jsonx.String("."+d.Slug+".json"))
		fields.Insert("configDirName", jsonx.String(d.Slug))
		fields.Insert("autostartId", jsonx.String(d.Slug+"-bot"))
		fields.Insert("repo", jsonx.String(d.Repo))
	} else {
		brandPluginFields(&fields, d)
		if kind == "antigravity" {
			fields.Insert("displayName", jsonx.String(d.DisplayName))
		}
		v, err := jsonx.Parse(jsonx.Encode(d.Author))
		if err != nil {
			v = jsonx.Value{}
		}
		fields.Insert("author", v)
	}
	return rulesObj(fields)
}

func brandExampleReadme(text string) string {
	image := compileRule(`^!\[[^\]\n]*\]\(docs/images/pr-19-thread\.gif\)$`)
	lines := rt.Split(text, "\n")
	var out []string
	i := 0
	for i < len(lines) {
		line := lines[i]
		i++
		if strings.HasPrefix(line, "**Has it merged a real PR on its own?**") && i+1 < len(lines) && lines[i] == "" {
			i++
			continue
		}
		if strings.HasPrefix(line, "A real run, not a mock-up:") {
			out = append(out, brandDemoCaption)
		} else if strings.HasPrefix(line, "![") && findRule(image, line, 0) != nil {
			out = append(out, "!["+brandDemoAlt+"](docs/images/how-it-works.gif)")
		} else if strings.HasPrefix(line, "![A real run of ") && strings.Contains(line, "]") {
			tail := line[len("![A real run of "):]
			out = append(out, "![Example output of "+tail)
		} else {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func brandCastField(text string, regex, replacement string, suffix bool) string {
	pattern := compileRule(regex)
	pos := 0
	var out strings.Builder
	for pos < len(text) {
		found := findRule(pattern, text, pos)
		if found == nil {
			break
		}
		hit := *found
		out.WriteString(text[pos:hit.Start])
		out.WriteString(hit.Groups[1])
		out.WriteString(replacement)
		if suffix {
			out.WriteString(hit.Groups[2])
		}
		pos = hit.End
	}
	out.WriteString(text[pos:])
	return out.String()
}

func brandExampleCast(text, slug string) string {
	title := brandCastField(text, `("title": "(?:install\.py|dmb github-app install) --check )\([^)"]*\)`, "(example output)", false)
	login := brandCastField(title, `(gh logged in as )[^\\"]+`, "<login>", false)
	app := brandCastField(login, `(\[ok\] app )[^\\" ]+( already configured)`, slug+"-<login>", true)
	return brandCastField(app, `(installed on )[^\\"]+`, "<login>", false)
}

func brandManifests(h *Host, out string, d BrandSpec) error {
	plugin := "plugins/" + d.Slug
	files := []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: plugin + "/.claude-plugin/plugin.json", B: "claude"}, rt.Tuple2[string, string]{A: plugin + "/.antigravity-plugin/plugin.json", B: "antigravity"}, rt.Tuple2[string, string]{A: ".omp-plugin/marketplace.json", B: "marketplace"}, rt.Tuple2[string, string]{A: ".claude-plugin/marketplace.json", B: "marketplace"}, rt.Tuple2[string, string]{A: plugin + "/skills/" + d.MainSkillName + "/assets/github-app/brand.json", B: "runtime"}, rt.Tuple2[string, string]{A: "README.md", B: "readme"}, rt.Tuple2[string, string]{A: "docs/images/install.cast", B: "cast"}}
	for _, item := range files {
		path := nativeJoin(out, item.A)
		if !fileExists(h, path) {
			continue
		}
		safe, err := boardContained(h, out, item.A)
		if err != nil {
			return err
		}
		raw, err := h.Fs.ReadText(safe)
		if err != nil {
			continue
		}
		var rewritten string
		switch item.B {
		case "readme":
			rewritten = brandExampleReadme(raw)
		case "cast":
			rewritten = brandExampleCast(raw, d.Slug)
		default:
			value, err := jsonx.Parse(raw)
			if err != nil {
				continue
			}
			updated := brandManifestValue(value, d, item.B)
			rewritten = prettyJSON(orderedJSON(updated)) + "\n"
		}
		if err := setupWrite(h, safe, rewritten); err != nil {
			return err
		}
	}
	return nil
}
