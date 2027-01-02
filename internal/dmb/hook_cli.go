package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func hookString(obj jsonx.Value, key string) *string {
	value, ok := obj.Get(key)
	if !ok {
		return nil
	}
	if value.IsString() {
		s := value.Text()
		return new(s)
	}
	return nil
}

func hookCwd(obj jsonx.Value, defaultDir, key string) string {
	raw := rt.Trim(rt.Or(hookString(obj, key), ""))
	if raw == "" {
		return defaultDir
	}
	return raw
}

func hookGitExtract(obj jsonx.Value, base string) (*string, string) {
	v, _ := obj.Get("ctx")
	cwd := hookCwd(obj, hookCwd(v, base, "cwd"), "cwd")
	tool, _ := obj.Get("tool_input")
	cwd = hookCwd(tool, cwd, "cwd")
	if found := hookString(tool, "command"); found != nil {
		return new(*found), cwd
	}
	nested, _ := obj.Get("event")
	var event jsonx.Value
	if nested.IsObject() {
		event = nested
	} else {
		event = obj
	}
	input, _ := event.Get("input")
	found2 := hookString(event, "toolName")
	if found2 == nil {
		found2 = new(rt.Or(hookString(event, "tool_name"), ""))
	}
	name := *found2
	if !(name == "") && input.IsObject() {
		cwd = hookCwd(input, cwd, "cwd")
		var cmd *string
		switch name {
		case "bash", "sh", "omp_sh", "omp_bash":
			cmd = hookString(input, "command")
		case "eval", "omp_eval":
			cmd = hookString(input, "code")
		default:
			cmd = nil
		}
		return cmd, cwd
	}
	v2, _ := obj.Get("toolCall")
	args, _ := v2.Get("args")
	cwd = hookCwd(args, hookCwd(args, cwd, "cwd"), "Cwd")
	for _, key := range []string{"CommandLine", "command", "cmd"} {
		if found3 := hookString(args, key); found3 != nil {
			return new(*found3), cwd
		}
	}
	return hookString(obj, "command"), cwd
}

func hookGitCLI(h *Host, args []string) (byte, error) {
	var command *string
	cwd := wsAbsolute(h, ".")
	json := false
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if ciIn([]string{"--command", "--check", "-c", "--cwd"}, flag) && i < len(args) {
			if flag == "--cwd" {
				cwd = args[i]
			} else {
				command = new(args[i])
			}
			i++
		} else if flag == "--json" {
			json = true
		} else if strings.HasPrefix(flag, "--cwd=") {
			cwd = flag[6:len(flag)]
		} else if strings.HasPrefix(flag, "--command=") {
			command = new(flag[10:len(flag)])
		} else if strings.HasPrefix(flag, "--check=") {
			command = new(flag[8:len(flag)])
		}
	}
	var payload jsonx.Value = jsonx.Value{}
	if command == nil {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return 0, err
		}
		raw, _ := rt.Text(bytesValue)
		if result := rt.Try(jsonx.Parse(rt.Trim(raw))); result.Err == nil {
			cmd, dir := hookGitExtract(result.Value, cwd)
			command = cmd
			cwd = dir
			payload = result.Value
		} else if !(rt.Trim(raw) == "") {
			command = new(raw)
		}
	}
	var blocked *string
	if command != nil {
		blocked = hookGitEvent(h, *command, cwd, payload)
	} else {
		blocked = nil
	}
	if blocked != nil {
		if !json {
			h.Stdio.Eprintln(*blocked)
			return 2, nil
		}
		if err := h.Stdio.Write([]byte(`{"block":true,"reason":` + jsonx.Encode(*blocked) + "}\n")); err != nil {
			return 0, err
		}
	} else if json {
		if err := h.Stdio.Write([]byte("{}\n")); err != nil {
			return 0, err
		}
	}
	return 0, nil
}

func hookCLI(h *Host, args []string) (byte, error) {
	var at int
	v, _ := rt.At(args, 0)
	if v == "hook" {
		at = 1
	} else {
		at = 0
	}
	sub, _ := rt.At(args, at)
	switch sub {
	case "", "--help", "-h", "help":
		if err := h.Stdio.Write([]byte(`dmb hook — native Blood lifecycle hooks
Usage:
dmb hook agy [enforce]
dmb hook claude [enforce | if-active <data-dir> | activate <data-dir> | session-notice | post <data-dir> | stop <data-dir>]
dmb hook codex [auto | session-start | activate | if-active | enforce | post | stop] [data-dir | --data-dir <dir>]
dmb hook omp <session-start | before-agent-start | before-subagent-spawn | tool-call | tool-result | session-stop>
dmb hook git [--command <cmd> | --check <cmd>] [--cwd <dir>] [--json]
`)); err != nil {
			return 0, err
		}
		if sub == "" {
			return 1, nil
		}
		return 0, nil
	case "git", "git-guard":
		v2, err := hookGitCLI(h, slices.Clone(args[(at+1):len(args)]))
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "refresh-proofs":
		if len(args) != at+4 {
			return 1, nil
		}
		root, err := quotaRoot(h, args[at+1])
		if err != nil {
			return 1, nil
		}
		return hookRefreshWorker(h, root, args[at+2], args[at+3]), nil
	case "agy", "antigravity", "claude", "claude-code", "codex", "omp":
		rest := slices.Clone(args[(at + 1):len(args)])
		v3, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return 0, err
		}
		raw, _ := rt.Text(v3)
		switch sub {
		case "agy", "antigravity":
			v4, err := hookAgyCLI(h, rest, raw)
			if err != nil {
				return 0, err
			}
			return v4, nil
		case "claude", "claude-code":
			v5, err := hookClaudeCLI(h, rest, raw)
			if err != nil {
				return 0, err
			}
			return v5, nil
		case "codex":
			v6, err := hookCodexCLI(h, rest, raw)
			if err != nil {
				return 0, err
			}
			return v6, nil
		default:
			v7, err := hookOmpCLI(h, rest, raw)
			if err != nil {
				return 0, err
			}
			return v7, nil
		}
	default:
		h.Stdio.Eprintln("dmb hook: unknown harness " + simDebug(sub) + " (expected agy, claude, codex, omp, git)")
		return 1, nil
	}
}
