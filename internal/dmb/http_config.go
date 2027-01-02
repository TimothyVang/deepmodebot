package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type StudioPatch struct {
	AllowedHarnesses []string `json:"allowed_harnesses"`
	HarnessPriority  []string `json:"harness_priority"`
	DefaultHarness   string   `json:"default_harness"`
	DefaultSandbox   string   `json:"default_sandbox"`
	UseSubscription  *bool    `json:"use_subscription"`
}

func configHarnesses(field string, items []string) ([]string, error) {
	var result []string
	for _, item := range items {
		name := rt.AsciiLower(rt.Trim(item))
		if !slices.Contains(harnessIds, name) {
			return nil, UsageError{Message: "unsupported harness \"" + item + "\" in " + field}
		}
		result = append(result, name)
	}
	return result, nil
}

func configApply(cfg *StudioConfig, patch StudioPatch) error {
	allowed, err := configHarnesses("allowed_harnesses", patch.AllowedHarnesses)
	if err != nil {
		return err
	}
	priority, err := configHarnesses("harness_priority", patch.HarnessPriority)
	if err != nil {
		return err
	}
	harness := rt.AsciiLower(rt.Trim(patch.DefaultHarness))
	sandbox := rt.AsciiLower(rt.Trim(patch.DefaultSandbox))
	if !(harness == "") && harness != "auto" && !slices.Contains(harnessIds, harness) {
		return UsageError{Message: "unsupported default_harness \"" + patch.DefaultHarness + "\""}
	}
	tiers := []string{"none", "worktree", "local", "docker", "ssh"}
	if !(sandbox == "") && !slices.Contains(tiers, sandbox) {
		return UsageError{Message: "unsupported default_sandbox \"" + patch.DefaultSandbox + "\""}
	}
	if !(len(allowed) == 0) {
		cfg.AllowedHarnesses = allowed
	}
	if !(len(priority) == 0) {
		cfg.HarnessPriority = priority
	}
	if !(harness == "") {
		cfg.DefaultHarness = harness
	}
	if !(sandbox == "") {
		cfg.DefaultSandbox = sandbox
	}
	if patch.UseSubscription != nil {
		cfg.UseSubscription = *patch.UseSubscription
	}
	return nil
}

func configWrite(h *Host, home string, name, text string) (err error) {
	if err := h.Fs.MakeDirAll(home); err != nil {
		return err
	}
	tmp := nativeJoin(home, ".runtime.json.tmp."+name)
	fd, err := h.Fs.OpenMode(tmp, sys.OpenCreateNew, 384)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = h.Fs.Remove(tmp)
		}
	}()
	{
		err := func() (err error) {
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte(text)); err != nil {
				return err
			}
			if err := h.Fs.Sync(fd, sys.SyncStable); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	if err := h.Fs.Rename(tmp, nativeJoin(home, "runtime.json")); err != nil {
		return err
	}
	return nil
}

func configView(h *Host, current StudioConfig, disk jsonx.Value, token string, redact bool) string {
	cfg := rt.Clone(current)
	git, _ := h.Fs.Exists(nativeJoin(cfg.RepoRoot, ".git"))
	var base string
	if git {
		base = nativeJoin(cfg.RepoRoot, ".deepmodebot")
	} else {
		base = deepmodebotHome(h)
	}
	if cfg.WorktreesDir == "" {
		cfg.WorktreesDir = nativeJoin(base, "worktrees")
	}
	if cfg.CaBundle == "" {
		cfg.CaBundle = childCa(h)
	}
	var fields []string
	core, err := jsonx.Parse(jsonx.Encode(cfg))
	if err != nil {
		core = jsonx.Value{}
	}
	fields = configFieldNames(fields, core)
	v, _ := disk.Get("artifacts_dir")
	found := v.AsString()
	if found == nil {
		found = new(nativeJoin(base, "artifacts"))
	}
	artifacts := *found
	fields = append(fields, "\"artifacts_dir\":"+jsonx.Encode(artifacts))
	root := rt.Or(h.Env.Var("DMB_DEEPMODE_ROOT"), "")
	if root == "" {
		root = streamString(disk, []string{"deepmode_root"})
	}
	if !(root == "") {
		fields = append(fields, "\"deepmode_root\":"+jsonx.Encode(root))
	}
	v2, _ := disk.Get("enable_omp_read_sync")
	sync := rt.Or(v2.AsBool(), true)
	ssh := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DEEPMODE_STUDIO_ALLOW_SSH"), "")))
	allow := mcpBool(disk, "allow_ssh_sandbox") || ssh == "1" || ssh == "true" || ssh == "yes"
	fields = append(fields, "\"enable_omp_read_sync\":"+strconv.FormatBool(sync))
	fields = append(fields, "\"allow_ssh_sandbox\":"+strconv.FormatBool(allow))
	if !(token == "") {
		var value string
		if redact {
			value = "[REDACTED]"
		} else {
			value = token
		}
		fields = append(fields, "\"auth_token\":"+jsonx.Encode(value))
	}
	env, _ := disk.Get("extra_env")
	if env.IsObject() {
		keys2 := env.Keys()
		values2 := env.Items()
		var pairs []string
		for i := range len(keys2) {
			var value2 string
			if redact {
				value2 = "\"[REDACTED]\""
			} else {
				value2 = values2[i].Encode()
			}
			pairs = append(pairs, jsonx.Encode(keys2[i])+":"+value2)
		}
		if !(len(pairs) == 0) {
			fields = append(fields, "\"extra_env\":{"+strings.Join(pairs, ",")+"}")
		}
	}
	return "{" + strings.Join(fields, ",") + "}"
}

func configFieldNames(fields []string, core jsonx.Value) []string {
	if core.IsObject() {
		keys := core.Keys()
		values := core.Items()
		for i := range len(keys) {
			if (keys[i] == "ca_bundle" || keys[i] == "repo_root") && rt.Equal(values[i].AsString(), new("")) {
				continue
			}
			fields = append(fields, jsonx.Encode(keys[i])+":"+values[i].Encode())
		}
	}
	return fields
}

func httpConfig(h *Host, cfg *StudioConfig, req HttpRequest, token string, db int) (HttpResponse, error) {
	home := deepmodebotHome(h)
	path := nativeJoin(home, "runtime.json")
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			raw = "{}"
		} else {
			return HttpResponse{}, DbError{Message: "cannot read runtime config"}
		}
	}
	disk, err := jsonx.Parse(raw)
	if err != nil {
		return HttpResponse{}, DbError{Message: "invalid runtime config"}
	}
	if req.Method == "POST" || req.Method == "PUT" {
		if len(req.Body) > 1048576 {
			return httpError(400, "length limit exceeded"), nil
		}
		patch, err := jsonx.Decode[StudioPatch](req.Body)
		if err != nil {
			bad := err.(jsonx.Bad)
			return httpError(400, guardJSONError(req.Body, bad)), nil
		}
		next := rt.Clone(*cfg)
		if err := configApply(&next, patch); err != nil {
			failure := err.(UsageError)
			return httpError(400, failure.Message), nil
		}
		text := prettyJSON(configView(h, next, disk, token, false))
		text += "\n"
		v, err := liveID(db)
		if err != nil {
			return HttpResponse{}, err
		}
		if err := configWrite(h, home, v, text); err != nil {
			return HttpResponse{}, DbError{Message: "failed to persist runtime config: write runtime.json"}
		}
		*cfg = next
	}
	return httpJSON(200, configView(h, *cfg, disk, token, true)), nil
}
