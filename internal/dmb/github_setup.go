package dmb

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type GhbSetupOptions struct {
	Name    *string
	Org     *string
	Port    uint16
	Timeout int
	Force   bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GhbSetupOptions) SetDefaults() {
	v.Timeout = 900
}

func ghbSetupOptions(args []string) GhbSetupOptions {
	opts := GhbSetupOptions{Timeout: 900}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--force" {
			opts.Force = true
			continue
		}
		if i == len(args) {
			break
		}
		switch flag {
		case "--name":
			opts.Name = new(args[i])
		case "--org":
			opts.Org = new(args[i])
		case "--port":
			v, _ := rt.ParseUint(args[i], uint16(math.MaxUint16))
			opts.Port = v
		case "--timeout":
			v2, err := rt.ParseCount(args[i])
			if err != nil {
				v2 = 900
			}
			opts.Timeout = v2
		default:
			continue
		}
		i++
	}
	return opts
}

func ghbSetupLogin(text string) bool {
	if text == "" || len(text) > 39 || strings.HasPrefix(text, "-") || strings.HasSuffix(text, "-") {
		return false
	}
	for _, b := range []byte(text) {
		if !rt.IsASCIIAlnum(b) && b != 45 {
			return false
		}
	}
	return true
}

func ghbSetupSegment(text string) bool {
	if text == "" || len(text) > 128 {
		return false
	}
	for _, b := range []byte(text) {
		if !rt.IsASCIIAlnum(b) && b != 45 && b != 95 {
			return false
		}
	}
	return true
}

func ghbSetupEscape(text string) string {
	return rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(text, "&", "&amp;"), "<", "&lt;"), ">", "&gt;"), "\"", "&quot;"), "'", "&#x27;")
}

// The organization is a validated login and state is 16 random bytes encoded as hex.
func ghbSetupForm(brand jsonx.Value, app, org string, port uint16, state string) string {
	permissions := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "contents", B: cockpitStr("write")}, rt.Tuple2[string, jsonx.Value]{A: "pull_requests", B: cockpitStr("write")}, rt.Tuple2[string, jsonx.Value]{A: "issues", B: cockpitStr("write")}, rt.Tuple2[string, jsonx.Value]{A: "actions", B: cockpitStr("read")}, rt.Tuple2[string, jsonx.Value]{A: "checks", B: cockpitStr("read")}, rt.Tuple2[string, jsonx.Value]{A: "metadata", B: cockpitStr("read")}, rt.Tuple2[string, jsonx.Value]{A: "statuses", B: cockpitStr("read")}})
	hook := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr("https://example.com/polls-instead")}, rt.Tuple2[string, jsonx.Value]{A: "active", B: jsonx.Bool(false)}})
	events, err := jsonx.Parse("[]")
	if err != nil {
		events = jsonx.Value{}
	}
	manifest := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr(app)}, rt.Tuple2[string, jsonx.Value]{A: "url", B: cockpitStr(boardDisplay(brand, "homepage", ""))}, rt.Tuple2[string, jsonx.Value]{A: "description", B: cockpitStr(boardDisplay(brand, "description", ""))}, rt.Tuple2[string, jsonx.Value]{A: "redirect_url", B: cockpitStr("http://127.0.0.1:" + strconv.Itoa(int(port)) + "/callback")}, rt.Tuple2[string, jsonx.Value]{A: "public", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "default_permissions", B: permissions}, rt.Tuple2[string, jsonx.Value]{A: "default_events", B: events}, rt.Tuple2[string, jsonx.Value]{A: "hook_attributes", B: hook}})
	var scope string
	if org == "" {
		scope = ""
	} else {
		scope = "/organizations/" + org
	}
	target := ghbSetupEscape("https://github.com" + scope + "/settings/apps/new?state=" + state)
	html := "<!doctype html><title>" + ghbSetupEscape(boardDisplay(brand, "name", "")) + " app</title>\n"
	html += ("<form id=f action=\"" + target + "\" method=post>\n")
	html += ("<input type=hidden name=manifest value=\"" + ghbSetupEscape(orderedJSON(manifest)) + "\">\n")
	html += ("<button>Create the " + ghbSetupEscape(app) + " GitHub App</button></form>\n")
	html += "<script>document.getElementById('f').submit()</script>"
	return html
}

func ghbSetupConfig(value jsonx.Value, dir, login string) (GhbAppConfig, error) {
	slug := boardDisplay(value, "slug", "")
	url := boardDisplay(value, "html_url", "")
	v, _ := value.Get("id")
	id := rt.Or(v.AsInt(), 0)
	client := boardDisplay(value, "client_id", "")
	if !ghbSetupSegment(slug) || e2eReserved(slug) || !rt.IsASCIIAlnum(slug[0]) {
		return GhbAppConfig{}, UsageError{Message: "invalid GitHub App slug"}
	}
	if id == 0 || client == "" || rt.Trim(boardDisplay(value, "pem", "")) == "" || !strings.HasPrefix(url, "https://github.com/") {
		return GhbAppConfig{}, UsageError{Message: "invalid GitHub App conversion response"}
	}
	v2, _ := value.Get("owner")
	return GhbAppConfig{
		AppID:          id,
		ClientID:       client,
		Slug:           slug,
		HTMLURL:        url,
		Owner:          login,
		AppOwner:       boardDisplay(v2, "login", ""),
		PrivateKeyPath: nativeJoin(dir, slug+".private-key.pem"),
	}, nil
}

func ghbSetupSave(h *Host, value jsonx.Value, dir, login string, force bool) (string, error) {
	cfg, err := ghbSetupConfig(value, dir, login)
	if err != nil {
		return "", err
	}
	path := nativeJoin(dir, "github-app.json")
	if cqSymlink(h, dir) || cqSymlink(h, path) || cqSymlink(h, cfg.PrivateKeyPath) {
		return "", UsageError{Message: "refusing symlinked GitHub App configuration"}
	}
	if !force && (fileExists(h, path) || fileExists(h, cfg.PrivateKeyPath)) {
		return "", UsageError{Message: "GitHub App configuration already exists"}
	}
	if err := ghbPrivateWrite(h, cfg.PrivateKeyPath, boardDisplay(value, "pem", "")); err != nil {
		return "", err
	}
	if err := ghbPrivateWrite(h, path, prettyJSON(jsonx.Encode(cfg))); err != nil {
		return "", err
	}
	return orderedJSON(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "slug", B: cockpitStr(cfg.Slug)}, rt.Tuple2[string, jsonx.Value]{A: "bot", B: cockpitStr(cfg.Slug + "[bot]")}, rt.Tuple2[string, jsonx.Value]{A: "install", B: cockpitStr(cfg.HTMLURL + "/installations/new")}, rt.Tuple2[string, jsonx.Value]{A: "config", B: cockpitStr(path)}})), nil
}

func ghbSetup(h *Host, brand jsonx.Value, rest []string) (byte, error) {
	opts := ghbSetupOptions(rest)
	if opts.Org != nil && !ghbSetupLogin(*opts.Org) {
		h.Stdio.Eprintln("ghapp setup: invalid --org login " + simDebug(*opts.Org))
		return 2, nil
	}
	dir := ghbConfigDir(h, brand)
	path := nativeJoin(dir, "github-app.json")
	if fileExists(h, path) && !opts.Force {
		h.Stdio.Eprintln(path + " exists; pass --force to create another app")
		return 1, nil
	}
	_, stdout, err := installDoctorCommand(h, "gh", []string{"api", "user", "-q", ".login"})
	if err != nil {
		_, stdout = 1, ""
	}
	login := rt.Trim(stdout)
	found := opts.Name
	if found == nil {
		found = new(boardDisplay(brand, "name", "") + "-" + rt.AsciiLower(login))
	}
	app := firstChars(*found, 34)
	random, err := h.Random.Bytes(16)
	if err != nil {
		h.Stdio.Eprintln("ghapp setup: cannot generate callback state")
		return 1, nil
	}
	state := hex.EncodeToString(random)
	request := GhbSetupSession{State: state, Dir: dir, Login: login, Force: opts.Force}
	v, err := ghbSetupServe(h, &request, brand, app, opts)
	if err != nil {
		return 0, err
	}
	return v, nil
}
