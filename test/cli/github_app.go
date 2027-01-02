package main

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const appBrandValue string = `{"name":"notes","description":"Fixture app","homepage":"https://example.invalid/","mention":"@note","branchPrefix":"draft","repoConfigFile":".settings.json","configDirName":"local-notes","autostartId":"local-bot","repo":"local/notes"}`

const appSettings string = `{"app_id":71,"client_id":"fixture","slug":"notes-app","html_url":"https://example.invalid/notes","owner":"local","app_owner":"local","private_key_path":"absent.pem"}`

const appState string = `{"since":"2026-02-10T00:00:00Z","items":{"local/notes#pr:7":{},"local/notes#issue:3":{}}}`

type AppCase struct {
	Local   GitFixture
	Exe     string
	Config  string
	Gh      string
	Digest  string
	Outputs []jsonx.Value
	Errors  []string
}

func appSnapshot(h *Host, dir string) ([]string, error) {
	var files []string
	v, err := h.Fs.List(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range v {
		bytesValue, err := h.Fs.Read(join(dir, entry.Name))
		if err != nil {
			return nil, err
		}
		data := hex.EncodeToString(bytesValue)
		files = append(files, entry.Name+"\x00"+data)
	}
	rt.Sort(files)
	return files, nil
}

func appOutput(raw string) (jsonx.Value, error) {
	if strings.HasPrefix(rt.Trim(raw), "{") {
		v, err := parse(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v, nil
	}
	v, v2 := rt.Find(raw, " bot: polled ")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		stamp := raw[:result.Value]
		if _, err := rt.ParseTime(stamp); err != nil {
			return jsonx.Value{}, Failure{Message: "invalid poll timestamp " + stamp}
		}
		v3, err := parse(jsonx.Encode("<timestamp>" + raw[result.Value:]))
		if err != nil {
			return jsonx.Value{}, err
		}
		return v3, nil
	}
	v4, err := parse(jsonx.Encode(raw))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v4, nil
}

func appRun(h *Host, c *AppCase, args []string, status byte) (jsonx.Value, error) {
	bytesValue, err := h.Fs.Read(c.Gh)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(hex.EncodeToString(rt.SHA256(bytesValue)) == c.Digest, "gh fixture changed"); err != nil {
		return jsonx.Value{}, err
	}
	before, err := appSnapshot(h, c.Config)
	if err != nil {
		return jsonx.Value{}, err
	}
	argv := extended([]string{"github-app"}, args)
	r, err := inputRun(h, c.Local, c.Exe, argv, "", 10000000000)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := appSnapshot(h, c.Config)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := require(rt.Equal(before, v), "read-only command changed configuration: "+jsonx.Encode(argv)); err != nil {
		return jsonx.Value{}, err
	}
	if err := require(r.Status == status, jsonx.Encode(argv)+": expected "+strconv.Itoa(int(status))+", got "+strconv.Itoa(int(r.Status))+" "+r.Err+" "+r.Out); err != nil {
		return jsonx.Value{}, err
	}
	output, err := appOutput(r.Out)
	if err != nil {
		return jsonx.Value{}, err
	}
	c.Outputs = append(c.Outputs, output)
	c.Errors = append(c.Errors, r.Err)
	return output, nil
}

func appBrandFile(h *Host, c *AppCase) error {
	path := join(c.Config, "brand.json")
	if err := h.Fs.WriteText(path, appBrandValue); err != nil {
		return err
	}
	c.Local.Env = append(c.Local.Env, "DEEPMODEBOT_BRAND_FILE="+path)
	return nil
}

func appBrand(h *Host, c *AppCase) error {
	if _, err := appRun(h, c, []string{}, 0); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"--help"}, 0); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"unknown"}, 2); err != nil {
		return err
	}
	shipped, err := appRun(h, c, []string{"brand", "--json"}, 0)
	if err != nil {
		return err
	}
	v, err := field(shipped, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v.AsString(), new("deepmodebot")), "wrong default brand"); err != nil {
		return err
	}
	custom, err := appRun(h, c, []string{"brand", "--name", "notes-42", "--mention", "@review"}, 0)
	if err != nil {
		return err
	}
	v2, err := field(custom, "mention")
	if err != nil {
		return err
	}
	ok := rt.Equal(v2.AsString(), new("@review"))
	if ok {
		v3, err := field(custom, "repoConfigFile")
		if err != nil {
			return err
		}
		ok = rt.Equal(v3.AsString(), new(".notes-42.json"))
	}
	if err := require(ok, "custom brand mismatch"); err != nil {
		return err
	}
	for _, name := range []string{"INVALID_NAME", strings.Repeat("a", 24)} {
		if _, err := appRun(h, c, []string{"brand", "--name", name}, 1); err != nil {
			return err
		}
	}
	if err := appBrandFile(h, c); err != nil {
		return err
	}
	v4, err := appRun(h, c, []string{"brand"}, 0)
	if err != nil {
		return err
	}
	v5, err := parse(appBrandValue)
	if err != nil {
		return err
	}
	if err := require(equivalent(v4, v5), "brand file ignored"); err != nil {
		return err
	}
	for _, data := range []string{rt.Replace(appBrandValue, "local-notes", "bad value"), "{"} {
		if err := h.Fs.WriteText(join(c.Config, "brand.json"), data); err != nil {
			return err
		}
		v6, err := appRun(h, c, []string{"brand"}, 0)
		if err != nil {
			return err
		}
		if err := require(equivalent(v6, shipped), "invalid brand did not fall back"); err != nil {
			return err
		}
	}
	return nil
}

func appStatus(h *Host, c *AppCase) error {
	if _, err := appRun(h, c, []string{"status"}, 0); err != nil {
		return err
	}
	initial, err := appRun(h, c, []string{"status", "--json"}, 0)
	if err != nil {
		return err
	}
	v, err := field(initial, "app_configured")
	if err != nil {
		return err
	}
	ok := rt.Equal(v.AsBool(), new(false))
	if ok {
		v2, err := field(initial, "config_dir")
		if err != nil {
			return err
		}
		ok = rt.Equal(v2.AsString(), new(c.Config))
	}
	if err := require(ok, "unexpected initial app config"); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"whoami"}, 1); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"token", "--repo", "local/notes"}, 1); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"token"}, 2); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"token", "--repo", "local"}, 2); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"setup", "--org", "invalid org", "--no-browser"}, 2); err != nil {
		return err
	}
	if err := appBrandFile(h, c); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "github-app.json"), appSettings); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"setup", "--name", "notes", "--no-browser"}, 1); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "bot.json"), "{}"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "bot-state.json"), appState); err != nil {
		return err
	}
	current, err := appRun(h, c, []string{"status", "--json"}, 0)
	if err != nil {
		return err
	}
	if err := count(current, "tracked_items", 2); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "since", B: "2026-02-10T00:00:00Z"}, rt.Tuple2[string, string]{A: "bot_login", B: "notes-app[bot]"}, rt.Tuple2[string, string]{A: "brand", B: "notes"}} {
		v3, err := field(current, item.A)
		if err != nil {
			return err
		}
		if err := require(rt.Equal(v3.AsString(), new(item.B)), "wrong app status "+item.A); err != nil {
			return err
		}
	}
	if _, err := appRun(h, c, []string{"status"}, 0); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "bot-state.json"), "not json"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "github-app.json"), "{}"); err != nil {
		return err
	}
	invalid, err := appRun(h, c, []string{"status", "--json"}, 0)
	if err != nil {
		return err
	}
	v3, err := field(invalid, "app_configured")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsBool(), new(false)), "invalid app marked configured"); err != nil {
		return err
	}
	if err := count(invalid, "tracked_items", 0); err != nil {
		return err
	}
	return nil
}

func appPreflight(h *Host, c *AppCase) error {
	if _, err := appRun(h, c, []string{"preflight", "--json"}, 1); err != nil {
		return err
	}
	path := join(c.Config, "bot.json")
	if err := h.Fs.WriteText(path, "{}"); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"preflight"}, 1); err != nil {
		return err
	}
	config := `{"author":{"agent":"omp"},"verifiers":[],"autonomousMerge":false,"maxRounds":2,"interval":120,"mention":"@notes","parallelRepos":1,"autoUpdate":false,"updateMinutes":30,"localCopyPaths":[],"reviewer":`
	for _, reviewer := range []string{`{"agent":"other"}`, `{"agent":"omp"}`, `{"agent":"omp","model":"invalid"}`, `{"agent":"omp","model":"mock/primary"}`} {
		if err := h.Fs.WriteText(path, config+reviewer+"}"); err != nil {
			return err
		}
		response, err := appRun(h, c, []string{"preflight", "--json"}, 1)
		if err != nil {
			return err
		}
		v, err := field(response, "ok")
		if err != nil {
			return err
		}
		ok := rt.Equal(v.AsBool(), new(false))
		if ok {
			v2, err := field(response, "error")
			if err != nil {
				return err
			}
			ok = !(rt.Or(v2.AsString(), "") == "")
		}
		if err := require(ok, "preflight failure missing"); err != nil {
			return err
		}
	}
	if _, err := appRun(h, c, []string{"status", "--json", "--json"}, 2); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"preflight", "--model", "mock/primary"}, 2); err != nil {
		return err
	}
	return nil
}

func appAuth(doc jsonx.Value) (jsonx.Value, error) {
	v, err := field(doc, "tools")
	if err != nil {
		return jsonx.Value{}, err
	}
	tools, err := arrayOf(v)
	if err != nil {
		return jsonx.Value{}, err
	}
	for i := range len(tools) {
		v2, err := field(tools[i], "name")
		if err != nil {
			return jsonx.Value{}, err
		}
		if rt.Equal(v2.AsString(), new("gh-auth")) {
			return tools[i], nil
		}
	}
	return jsonx.Value{}, Failure{Message: "missing gh-auth check"}
}

func appInstall(h *Host, c *AppCase) error {
	if _, err := appRun(h, c, []string{"install", "--help"}, 0); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"install", "--check"}, 1); err != nil {
		return err
	}
	initial, err := appRun(h, c, []string{"install", "--check", "--json"}, 1)
	if err != nil {
		return err
	}
	v, err := field(initial, "ready")
	if err != nil {
		return err
	}
	ok := rt.Equal(v.AsBool(), new(false))
	if ok {
		v2, err := field(initial, "app_configured")
		if err != nil {
			return err
		}
		ok = rt.Equal(v2.AsBool(), new(false))
	}
	if err := require(ok, "unexpected app readiness"); err != nil {
		return err
	}
	v3, err := appAuth(initial)
	if err != nil {
		return err
	}
	v4, err := field(v3, "detail")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v4.AsString(), new("gh logged in as synthetic-owner")), "wrong gh owner"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "github-app.json"), appSettings); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(c.Config, "bot.json"), "{}"); err != nil {
		return err
	}
	c.Local.Env = append(c.Local.Env, "DMB_APP_NO_USER=1")
	updated, err := appRun(h, c, []string{"install", "--check", "--brand", "notes", "--homepage", "https://example.invalid/", "--json"}, 1)
	if err != nil {
		return err
	}
	v5, err := appAuth(updated)
	if err != nil {
		return err
	}
	v6, err := field(v5, "ok")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v6.AsBool(), new(false)), "missing gh user accepted"); err != nil {
		return err
	}
	v7, err := field(updated, "app_configured")
	if err != nil {
		return err
	}
	ok2 := rt.Equal(v7.AsBool(), new(true))
	if ok2 {
		v8, err := field(updated, "bot_config_exists")
		if err != nil {
			return err
		}
		ok2 = rt.Equal(v8.AsBool(), new(true))
	}
	if err := require(ok2, "missing bot config"); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"install", "--check", "--brand", "invalid name"}, 1); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"install", "--check", "--unknown"}, 2); err != nil {
		return err
	}
	return nil
}

func appPoll(h *Host, c *AppCase) error {
	if _, err := appRun(h, c, []string{"once", "--dry-run"}, 1); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"watch", "--interval", "5", "--dry-run"}, 1); err != nil {
		return err
	}
	invalid := [][]string{[]string{"once", "--repo"}, []string{"once", "--repo", "--dry-run"}, []string{"watch", "--unknown"}, []string{"watch", "--interval", "4"}, []string{"once", "--interval", "NaN"}, []string{"once", "--item", "pr:7"}, []string{"watch", "--item", "other:9"}, []string{"once", "--dry-run", "--dry-run"}}
	for _, args := range invalid {
		if _, err := appRun(h, c, args, 2); err != nil {
			return err
		}
	}
	if err := h.Fs.WriteText(join(c.Config, "bot-state.json"), appState); err != nil {
		return err
	}
	once := []string{"once", "--repo", "local/notes", "--dry-run"}
	backlog, err := appRun(h, c, extended(once, []string{"--interval", "5", "--backlog"}), 0)
	if err != nil {
		return err
	}
	if err := require(strings.Contains(rt.Or(backlog.AsString(), ""), "2 open PRs, dry_run=true, tracked=2"), "wrong poll backlog"); err != nil {
		return err
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "pr:7", B: "OPEN"}, rt.Tuple2[string, string]{A: "issue:3", B: "CLOSED"}} {
		row, err := appRun(h, c, extended(once, []string{"--item", item.A}), 0)
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(row.AsString(), ""), "state="+item.B), "wrong poll state for "+item.A); err != nil {
			return err
		}
	}
	if _, err := appRun(h, c, extended(once, []string{"--item", "pr:99"}), 1); err != nil {
		return err
	}
	if _, err := appRun(h, c, []string{"once", "--repo", "local/absent", "--dry-run"}, 1); err != nil {
		return err
	}
	return nil
}

func githubAppSuite(h *Host, pair Pair, base, program string) error {
	tools, err := fixture(h, base, "tools")
	if err != nil {
		return err
	}
	gh := join(tools, "gh"+sys.ExeSuffix)
	if err := stageWorker(h, program, gh); err != nil {
		return err
	}
	image, err := h.Fs.Read(gh)
	if err != nil {
		return err
	}
	digest := hex.EncodeToString(rt.SHA256(image))
	var programs []string
	for _, exe := range []string{pair.Reference, pair.Candidate} {
		dest := join(tools, "dmb-app-"+strconv.Itoa(len(programs))+sys.ExeSuffix)
		if _, err := h.Fs.CopyFile(exe, dest); err != nil {
			return err
		}
		if sys.Target() != sys.Windows {
			v, err := run(h, "/bin/chmod", []string{"700", dest})
			if err != nil {
				return err
			}
			if _, err := success(v); err != nil {
				return err
			}
		}
		programs = append(programs, dest)
	}
	for _, label := range []string{"brand", "status", "preflight", "install-check", "poll"} {
		var expected []jsonx.Value
		var errorsValue []string
		for i := range len(programs) {
			home, err := fixture(h, base, label)
			if err != nil {
				return err
			}
			local, err := gitFixture(h, home)
			if err != nil {
				return err
			}
			config, err := fixture(h, home, "app-config")
			if err != nil {
				return err
			}
			local.Env = isolatedEnv(h, base, home, tools)
			local.Env = append(local.Env, "DMB_APP_FIXTURE=1")
			local.Env = append(local.Env, "DEEPMODEBOT_CONFIG_DIR="+config)
			local.Env = append(local.Env, "GH_CONFIG_DIR="+join(home, "synthetic-gh"))
			local.Env = append(local.Env, "OMP_AGENT_DIR="+join(home, "synthetic-omp"))
			v, err := isolatedRun(h, gh, []string{"--fixture-probe"}, local.Repo, local.Env, 15000000000)
			if err != nil {
				return err
			}
			v2, err := success(v)
			if err != nil {
				return err
			}
			if err := require(rt.Trim(v2) == "offline-github-app-v1", "wrong gh fixture"); err != nil {
				return err
			}
			c := AppCase{Local: local, Exe: programs[i], Config: config, Gh: gh, Digest: digest, Outputs: []jsonx.Value{}, Errors: []string{}}
			switch label {
			case "brand":
				if err := appBrand(h, &c); err != nil {
					return err
				}
			case "status":
				if err := appStatus(h, &c); err != nil {
					return err
				}
			case "preflight":
				if err := appPreflight(h, &c); err != nil {
					return err
				}
			case "install-check":
				if err := appInstall(h, &c); err != nil {
					return err
				}
			default:
				if err := appPoll(h, &c); err != nil {
					return err
				}
			}
			if i == 0 {
				expected = slices.Clone(c.Outputs)
				errorsValue = slices.Clone(c.Errors)
				if err := h.Fs.Rename(home, home+"-reference"); err != nil {
					return err
				}
			} else {
				if err := require(rt.Equal(c.Errors, errorsValue) && len(expected) == len(c.Outputs), "github-app "+label+" stderr or record count differs"); err != nil {
					return err
				}
				for j := range len(expected) {
					if err := require(equivalent(expected[j], c.Outputs[j]), "github-app "+label+" ["+strconv.Itoa(j)+"] "+expected[j].Encode()+" vs "+c.Outputs[j].Encode()); err != nil {
						return err
					}
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: github-app " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
