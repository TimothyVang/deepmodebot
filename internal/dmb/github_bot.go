package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func ghbValidateBotOptions(cmd string, rest []string) error {
	var allowed []string
	switch cmd {
	case "preflight", "status":
		allowed = []string{"--json"}
	case "cleanup":
		allowed = []string{"--repo", "--apply", "--json"}
	case "once", "watch":
		allowed = []string{"--repo", "--item", "--dry-run", "--interval", "--backlog"}
	case "update":
		allowed = []string{"--target", "--repo", "--source", "--prefix", "--dry-run", "--json"}
	case "install-autostart", "uninstall-autostart":
		allowed = []string{}
	default:
		return UsageError{Message: "unknown bot command"}
	}
	var seen rt.Set[string]
	i := 0
	for i < len(rest) {
		flag := rest[i]
		if !slices.Contains(allowed, flag) {
			return UsageError{Message: "unknown bot argument"}
		}
		if !seen.Insert(flag) {
			return UsageError{Message: "duplicate " + flag}
		}
		i++
		if ciIn([]string{"--json", "--backlog", "--apply", "--dry-run"}, flag) {
			continue
		}
		if i == len(rest) || rest[i] == "" || strings.HasPrefix(rest[i], "-") {
			return UsageError{Message: flag + " requires a value"}
		}
		if flag == "--interval" {
			v, _ := rt.ParseCount(rest[i])
			if v < 5 {
				return UsageError{Message: "--interval must be an integer of at least 5 seconds"}
			}
		}
		i++
	}
	return nil
}

func ghbBotInvalid(h *Host, message string) (byte, error) {
	data := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(message)}})
	if err := h.Stdio.Write([]byte(orderedJSON(data) + "\n")); err != nil {
		return 0, err
	}
	return 2, nil
}

type GhbBotState struct {
	Since *string                     `json:"since"`
	Items rt.Map[string, jsonx.Value] `json:"items,required"`
}

func ghbBotState(h *Host, path string) (int, jsonx.Value) {
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return 0, jsonx.Value{}
	}
	state, err := jsonx.Decode[GhbBotState](raw)
	if err != nil {
		return 0, jsonx.Value{}
	}
	var since jsonx.Value
	if state.Since != nil {
		since = cockpitStr(*state.Since)
	} else {
		since = jsonx.Value{}
	}
	return state.Items.Len(), since
}

func ghbBotStatus(h *Host, brand jsonx.Value, dir string, json bool) string {
	tracked, since := ghbBotState(h, nativeJoin(dir, "bot-state.json"))
	name := boardDisplay(brand, "name", "")
	app, err := ghbLoadConfig(h, brand)
	if err != nil {
		app = jsonx.Value{}
	}
	configured := app.IsObject()
	var login string
	if configured {
		login = ghbLogin(app)
	} else {
		login = "not configured"
	}
	if !json {
		return name + " status: app=" + login + ", tracked_items=" + strconv.Itoa(tracked) + ", config_dir=" + dir
	}
	var exists bool
	if result := rt.Try(h.Fs.Stat(nativeJoin(dir, "bot.json"))); result.Err == nil {
		exists = result.Value.Kind == sys.KindFile
	} else {
		exists = false
	}
	v2 := rt.Tuple2[string, jsonx.Value]{A: "brand", B: cockpitStr(name)}
	v3 := rt.Tuple2[string, jsonx.Value]{A: "config_dir", B: cockpitStr(dir)}
	v4 := rt.Tuple2[string, jsonx.Value]{A: "cache_dir", B: cockpitStr(ghbCacheDir(h, brand))}
	v5 := rt.Tuple2[string, jsonx.Value]{A: "bot_config_exists", B: jsonx.Bool(exists)}
	v6 := rt.Tuple2[string, jsonx.Value]{A: "app_configured", B: jsonx.Bool(configured)}
	var v jsonx.Value
	if configured {
		v = cockpitStr(login)
	} else {
		v = jsonx.Value{}
	}
	data := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v2, v3, v4, v5, v6, rt.Tuple2[string, jsonx.Value]{A: "bot_login", B: v}, rt.Tuple2[string, jsonx.Value]{A: "tracked_items", B: cockpitNum(tracked)}, rt.Tuple2[string, jsonx.Value]{A: "since", B: since}})
	return prettyJSON(orderedJSON(data))
}

// The CLI routes validated commands here after the shared argument check.
func ghbBot(h *Host, brand jsonx.Value, cmd string, rest []string) (byte, error) {
	dir := ghbConfigDir(h, brand)
	if cmd == "status" {
		if err := h.Stdio.Write([]byte(ghbBotStatus(h, brand, dir, slices.Contains(rest, "--json")) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if cmd == "preflight" {
		result, err := ghbPreflightReviewers(h, nativeJoin(dir, "bot.json"))
		if err != nil {
			failure := err.(UsageError)
			if _, err := ghbBotInvalid(h, failure.Message); err != nil {
				return 0, err
			}
			return 1, nil
		}
		if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(result)) + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if cmd == "once" || cmd == "watch" {
		v, err := ghbPoll(h, brand, cmd, rest, dir)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	v2, err := ghbBotInvalid(h, "unknown bot command")
	if err != nil {
		return 0, err
	}
	return v2, nil
}
