package main

import (
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func hasArg(args []string, arg string) bool {
	for _, item := range args {
		if item == arg {
			return true
		}
	}
	return false
}

func outcome(h *Host, args []string) byte {
	if h.Env.Var("DMB_OUTCOME_FIXTURE") == nil {
		return 70
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		out(h, "offline-outcome-v1\n")
		return 0
	}
	if len(args) == 1 && args[0] == "--version" {
		out(h, "omp-test 1.0\n")
		return 0
	}
	if len(args) < 9 || args[0] != "-p" || args[len(args)-3] != "--model" || !hasArg(args, "--no-extensions") || !hasArg(args, "--no-context-files") || !hasArg(args, "--config") || !hasArg(args, "--wait-async") || !hasArg(args, "--no-rules") || !hasArg(args, "--no-prewalk") || h.Env.Var("OMP_AGENT_DIR") == nil {
		return 71
	}
	model := args[len(args)-2]
	prompt := args[len(args)-1]
	if model != "mock/primary" && model != "mock/second" {
		return 72
	}
	judge := strings.Contains(prompt, "Please judge notes.")
	if !judge && prompt != "Edit demo" && prompt != "Plain demo" && prompt != "Check title" && prompt != "Report drift" && prompt != "Return error" {
		return 73
	}
	if prompt == "Edit demo" && !hasArg(args, "edit,read") {
		return 74
	}
	if prompt != "Edit demo" && !hasArg(args, "--no-skills") {
		return 75
	}
	if sys.Target() == sys.Windows {
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	if prompt == "Return error" {
		return 4
	}
	var reported string
	if prompt == "Report drift" {
		reported = "alternate"
	} else {
		reported = model[5:]
	}
	var reply string
	if judge {
		reply = "```json\\n{\\\"A\\\":{\\\"scores\\\":[2]},\\\"B\\\":{\\\"scores\\\":[1]}}\\n```"
	} else {
		reply = "Read title.\\nDMB_CONFIDENCE=0.75"
	}
	out(h, "{\"type\":\"retry_start\"}\n")
	out(h, `{"type":"message_end","message":{"role":"assistant","provider":"mock","model":"`+reported+`","usage":{"totalTokens":24,"cost":{"total":0.125}},"content":[{"type":"toolCall","name":"read","arguments":{"path":"README.md"}},{"type":"text","text":"`+reply+"\"}]}}\n")
	return 0
}

func review(h *Host, args []string) byte {
	found := h.Env.Var("OMP_AGENT_DIR")
	if found == nil {
		return 70
	}
	agent := *found
	if !strings.Contains(agent, "synthetic-review") {
		return 70
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		out(h, "offline-review-v1\n")
		return 0
	}
	if sys.Target() == sys.Windows {
		h.Clock.Sleep(time.Duration(50) * time.Millisecond)
	}
	if len(args) == 1 && args[0] == "--version" {
		out(h, "review-fixture 1.0\n")
		return 0
	}
	if len(args) != 20 || args[0] != "-p" || args[5] != "--model" || !strings.HasPrefix(args[6], "mock/") || args[9] != "--config" || args[11] != "--system-prompt" || args[13] != "--no-tools" || args[19] == "@" || !strings.HasPrefix(args[19], "@") {
		return 71
	}
	mode := args[6][5:]
	text, err := h.Fs.ReadText(args[19][1:])
	if err != nil {
		return 72
	}
	if !strings.Contains(text, "sum.js") {
		return 73
	}
	var body string
	if mode == "invalid" {
		body = "{\"findings\":[{}]}"
	} else if strings.Contains(text, "+export const sum = (a,b) => a - b;") {
		body = `{"findings":[{"id":"F1","claim":"Subtraction replaces addition","file":"sum.js","line":1,"severity":"P1","evidence":"2 + 1 should give 3"}]}`
	} else {
		body = "{\"findings\":[]}"
	}
	if mode == "tools" {
		out(h, "{\"type\":\"tool_execution_start\"}\n")
	}
	if mode == "broken" {
		out(h, "invalid event\n")
	}
	var model string
	if mode == "drift" {
		model = "other"
	} else {
		model = mode
	}
	var stop string
	if mode == "partial" {
		stop = "length"
	} else {
		stop = "stop"
	}
	content := jsonx.Encode("```json\n" + body + "\n```")
	event := `{"type":"message_end","message":{"role":"assistant","provider":"mock","model":` + jsonx.Encode(model) + `,"credentialId":"fixture","stopReason":` + jsonx.Encode(stop) + `,"usage":{"input":4,"cacheRead":3,"cacheWrite":2,"output":5,"cost":{"total":0.0000124}},"content":[{"type":"text","text":` + content + "}]}}"
	out(h, event+"\n")
	errOf(h, "fixture reviewer\n")
	if mode == "failed" {
		return 4
	}
	return 0
}

const image string = "sha256:abcdef01abcdef01abcdef01abcdef01abcdef01abcdef01abcdef01abcdef01"

const hidden string = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

const baseline string = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func docker(h *Host, args []string) byte {
	found := h.Env.Var("DMB_REPLAY_FIXTURE")
	if found == nil {
		return 71
	}
	mode := *found
	if len(args) == 0 {
		return 71
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		out(h, "offline-replay-v1\n")
		return 0
	}
	fd, err := h.Fs.Open("docker.log", sys.OpenAppend)
	if err != nil {
		return 72
	}
	record := strings.Join(args, "\t")
	written := rt.TryUnit(h.Fs.WriteAll(fd, []byte(record+"\n"))).Err == nil
	if err := h.Fs.Close(fd); err != nil {
		return 73
	}
	if !written {
		return 73
	}
	if len(args) == 6 && args[0] == "image" && args[1] == "inspect" && args[2] == "--format" && args[3] == "{{json .}}" && args[4] == "--" {
		out(h, `{"Os":"linux","Id":"`+image+"\"}\n")
		return 0
	}
	if len(args) >= 5 && args[0] == "create" && args[1] == "--name" {
		if mode == "bad-id" {
			out(h, "missing-id\n")
		} else if args[len(args)-1] == "test.mjs" {
			out(h, baseline+"\n")
		} else if args[len(args)-1] == ".acceptance/check.mjs" {
			out(h, hidden+"\n")
		} else {
			return 74
		}
		return 0
	}
	id := args[len(args)-1]
	if id == hidden || id == baseline {
		if len(args) == 3 && args[0] == "start" && args[1] == "--attach" {
			if mode == "runtime-error" {
				errOf(h, "fixture unavailable")
				return 125
			}
			out(h, "TAP version 13\n")
			if id == baseline {
				out(h, "ok 1 - baseline\n1..1\n")
			} else {
				if mode == "failed" {
					out(h, "ok 1 - text\nnot ok 2 - title\n1..2\n")
					return 1
				}
				out(h, "ok 1 - text\nok 2 - title\n1..2\n")
			}
			return 0
		}
		if len(args) == 5 && args[0] == "container" && args[1] == "inspect" && args[2] == "--format" && args[3] == "{{json .State}}" {
			var v string
			if mode == "failed" {
				v = "1"
			} else {
				v = "0"
			}
			var v2 string
			if mode == "oom" {
				v2 = "true"
			} else {
				v2 = "false"
			}
			out(h, `{"Status":"exited","ExitCode":`+v+`,"Error":"","OOMKilled":`+v2+"}\n")
			return 0
		}
	}
	if len(args) == 3 && args[0] == "rm" && args[1] == "--force" {
		if mode == "cleanup-error" {
			errOf(h, "fixture cleanup error")
			return 1
		}
		return 0
	}
	errOf(h, "unexpected offline Docker request")
	return 75
}
