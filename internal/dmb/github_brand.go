package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func ghbValidRepo(repo string) bool {
	return repoValidName(repo) && !strings.Contains(repo, "..") && !strings.HasPrefix(repo, "./") && !strings.HasSuffix(repo, "/.")
}

func ghbInvalidRepo(repo string) string {
	return "invalid repository slug " + simDebug(repo) + ": expected owner/repo without '..'"
}

func ghbDerive(name string, overrides jsonx.Value) (jsonx.Value, error) {
	if !(findRule(compileRule("^[a-z0-9][a-z0-9-]{0,22}$"), name, 0) != nil) {
		return jsonx.Value{}, UsageError{Message: "brand name " + simDebug(name) + ": use 1-23 lowercase letters, digits or hyphens"}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("name", cockpitStr(name))
	fields.Insert("description", cockpitStr(name+" bots: review, fix, verify and merge in the PR and issue threads."))
	fields.Insert("homepage", cockpitStr("https://github.com/TimothyVang/deepmodebot"))
	fields.Insert("mention", cockpitStr("@"+name))
	fields.Insert("branchPrefix", cockpitStr(name))
	fields.Insert("repoConfigFile", cockpitStr("."+name+".json"))
	fields.Insert("configDirName", cockpitStr(name))
	fields.Insert("autostartId", cockpitStr(name+"-bot"))
	for _, key := range []string{"description", "homepage", "mention", "branchPrefix", "repoConfigFile", "configDirName", "autostartId", "repo"} {
		v, _ := overrides.Get(key)
		found := v.AsString()
		if found == nil {
			continue
		}
		value := *found
		if value == "" {
			continue
		}
		if key == "repo" && !ghbValidRepo(value) {
			return jsonx.Value{}, UsageError{Message: ghbInvalidRepo(value)}
		}
		fields.Insert(key, cockpitStr(value))
	}
	obj := rulesObj(fields)
	pattern := "^[a-z0-9][a-z0-9-]{0,32}$"
	for _, key2 := range []string{"configDirName", "autostartId"} {
		value := boardDisplay(obj, key2, "")
		if findRule(compileRule(pattern), value, 0) == nil {
			return jsonx.Value{}, UsageError{Message: "invalid " + key2 + " " + simDebug(value) + ": must match " + pattern}
		}
	}
	return obj, nil
}

func ghbBrand(h *Host) jsonx.Value {
	file := rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_BRAND_FILE"), ""))
	if !(file == "") {
		if result := rt.Try(wfLoad(h, file)); result.Err == nil {
			v, _ := result.Value.Get("name")
			name := rt.Or(v.AsString(), "deepmodebot")
			if result2 := rt.Try(ghbDerive(name, result.Value)); result2.Err == nil {
				return result2.Value
			}
		}
	}
	raw, err := packageAsset(h, "native/data/brand.json")
	if err != nil {
		raw = `{"repo":"TimothyVang/deepmodebot"}`
	}
	shipped, err := jsonx.Parse(raw)
	if err != nil {
		shipped = jsonx.Value{}
	}
	v, err := ghbDerive(boardDisplay(shipped, "name", "deepmodebot"), shipped)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}

func ghbWriteBrand(h *Host, dir string, name, homepage string) (jsonx.Value, error) {
	obj := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(name)}})
	if !(homepage == "") {
		obj = tourPut(obj, "homepage", cockpitStr(homepage))
	}
	brand, err := ghbDerive(name, obj)
	if err != nil {
		return jsonx.Value{}, err
	}
	path := nativeJoin(dir, "brand.local.json")
	if err := boardReplace(h, path, prettyJSON(orderedJSON(obj))+"\n", 384); err != nil {
		failure := err.(sys.IoError)
		return jsonx.Value{}, UsageError{Message: "failed writing " + path + ": " + gateMapError(failure.Kind)}
	}
	return brand, nil
}

func ghbConfigDir(h *Host, brand jsonx.Value) string {
	dir := rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_CONFIG_DIR"), ""))
	if !(dir == "") {
		return dir
	}
	return nativeJoin(homeDir(h), ".config/"+boardDisplay(brand, "configDirName", ""))
}

func ghbCacheDir(h *Host, brand jsonx.Value) string {
	return nativeJoin(homeDir(h), ".cache/"+boardDisplay(brand, "configDirName", "")+"/bot")
}

func ghbItems(h *Host, path string) jsonx.Value {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	state, err := jsonx.Decode[GhbBotState](raw)
	if err != nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	return rulesObj(state.Items)
}

func ghbLogin(config jsonx.Value) string {
	return boardDisplay(config, "slug", "") + "[bot]"
}

type GhbAppConfig struct {
	AppID          int    `json:"app_id,required"`
	ClientID       string `json:"client_id,required"`
	Slug           string `json:"slug,required"`
	HTMLURL        string `json:"html_url,required"`
	Owner          string `json:"owner,required"`
	AppOwner       string `json:"app_owner,required"`
	PrivateKeyPath string `json:"private_key_path,required"`
}

func ghbLoadConfig(h *Host, brand jsonx.Value) (jsonx.Value, error) {
	path := nativeJoin(ghbConfigDir(h, brand), "github-app.json")
	if !fileExists(h, path) {
		return jsonx.Value{}, UsageError{Message: "no app configured at " + path + "; run `dmb github-app setup` first"}
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return jsonx.Value{}, UsageError{Message: "failed reading " + path + ": " + gateMapError(failure.Kind)}
		default:
			return jsonx.Value{}, UsageError{Message: "failed reading " + path + ": invalid UTF-8"}
		}
	}
	cfg, err := jsonx.Decode[GhbAppConfig](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: "invalid " + path + ": " + guardJSONError(raw, bad)}
	}
	v, err := jsonx.Parse(jsonx.Encode(cfg))
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid " + path}
	}
	return v, nil
}

func ghbBrandCLI(h *Host, args []string) (byte, error) {
	var name *string
	mention := ""
	i := 0
	for i+1 < len(args) {
		if args[i] == "--name" {
			name = new(args[i+1])
			i += 2
		} else if args[i] == "--mention" {
			mention = args[i+1]
			i += 2
		} else {
			i++
		}
	}
	var brand jsonx.Value
	if name != nil {
		v, err := ghbDerive(*name, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "mention", B: cockpitStr(mention)}}))
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("github-app brand: " + failure.Message)
			return 1, nil
		}
		brand = v
	} else {
		brand = ghbBrand(h)
	}
	var parts []string
	for _, key := range []string{"name", "description", "homepage", "mention", "branchPrefix", "repoConfigFile", "configDirName", "autostartId", "repo"} {
		value, ok := brand.Get(key)
		if !ok {
			continue
		}
		parts = append(parts, "\""+key+"\":"+value.Encode())
	}
	raw := "{" + strings.Join(parts, ",") + "}"
	if err := h.Stdio.Write([]byte(prettyJSON(raw) + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
