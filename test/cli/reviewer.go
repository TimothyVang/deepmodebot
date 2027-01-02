package main

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Linux blood run may supply an ephemeral /proc/self/fd path as argv[0].
func stageReviewer(h *Host, program, path string) (string, error) {
	if sys.Target() == sys.Linux {
		err := func() (err error) {
			image, err := h.Fs.Read("/proc/self/exe")
			if err != nil {
				return err
			}
			fd, err := h.Fs.Open(path, sys.OpenCreateNew)
			if err != nil {
				return err
			}
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, image); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return "", err
		}
	} else if _, err := h.Fs.CopyFile(program, path); err != nil {
		return "", err
	}
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(rt.SHA256(bytesValue)), nil
}

func reviewerContains(h *Host, path, needle string) bool {
	bytesValue, err := h.Fs.Read(path)
	if err != nil {
		return false
	}
	end := 0
	for end < len(bytesValue) && end < 8191 && bytesValue[end] != 0 {
		end++
	}
	return strings.Contains(rt.Lossy(bytesValue[:end]), needle)
}

func fixtureReviewer(h *Host, args []string) byte {
	found := h.Env.Var("OMP_AGENT_DIR")
	if found == nil {
		return 61
	}
	agent := *found
	if !strings.Contains(agent, "synthetic-pr-agent") {
		return 61
	}
	if len(args) == 1 && args[0] == "--help" {
		if err := h.Stdio.Write([]byte("--no-tools --no-rules --no-context-files --no-skills --no-extensions --no-lsp --no-session --no-title --mode --model --config --system-prompt --max-cost --list-models\n")); err != nil {
			return 65
		}
		return 0
	}
	if len(args) == 9 && args[0] == "--list-models" && args[1] == "--config" {
		if !reviewerContains(h, args[2], "enabledProviders: []") || !reviewerContains(h, args[2], "modelFallback: false") {
			return 62
		}
		if err := h.Stdio.Write([]byte(`mock primary
mock/tools
mock/drift
mock/broken
mock/partial
mock/invalid
mock/empty
`)); err != nil {
			return 65
		}
		return 0
	}
	if len(args) != 20 || args[0] != "-p" || args[1] != "--no-session" || args[2] != "--no-title" || args[3] != "--mode" || args[4] != "json" || args[5] != "--model" || !strings.HasPrefix(args[6], "mock/") || args[7] != "--max-cost" || args[9] != "--config" || args[11] != "--system-prompt" || args[13] != "--no-tools" || args[18] != "--no-lsp" || args[19] == "" || args[19][0] != 64 {
		return 63
	}
	prompt := args[19][1:]
	if !reviewerContains(h, prompt, "<untrusted-diff>") || !reviewerContains(h, prompt, "@\u2060notes") || !reviewerContains(h, prompt, "</untrusted-diff>") {
		return 64
	}
	mode := args[6][5:]
	if mode == "tools" {
		if err := h.Stdio.Write([]byte("{\"type\":\"tool_execution_start\"}\n")); err != nil {
			return 65
		}
	}
	if mode == "broken" {
		if err := h.Stdio.Write([]byte("malformed event\n")); err != nil {
			return 65
		}
	}
	if mode == "empty" {
		return 0
	}
	var body string
	if mode == "invalid" {
		body = "{\"findings\":[{}]}"
	} else {
		body = `{"findings":[{"id":"A1","severity":"P1","file":"sum.js","line":1,"claim":"Subtraction replaces addition","evidence":"2 + 1 should return 3"}]}`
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
	event := `{"type":"message_end","message":{"role":"assistant","provider":"mock","model":` + jsonx.Encode(model) + `,"credentialId":"fixture-id","stopReason":` + jsonx.Encode(stop) + `,"content":[{"type":"text","text":` + jsonx.Encode(body) + "}]}}"
	if err := h.Stdio.Write([]byte(event + "\n")); err != nil {
		return 65
	}
	return 0
}
