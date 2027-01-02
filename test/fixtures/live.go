package main

import (
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func live(h *Host, args []string) byte {
	if len(args) == 1 && args[0] == "--version" {
		out(h, "fixture-version\n")
		return 0
	}
	if len(args) == 1 && args[0] == "--fixture-probe" {
		out(h, "deepmode-live-fixture-v1\n")
		return 0
	}
	if len(args) == 5 && args[0] == "-p" && args[1] == "--tools" && args[2] == "" && args[3] == "--output-format" && args[4] == "json" {
		packet := stdinText(h)
		if len(packet) >= 262143 || !strings.Contains(packet, "<untrusted_user_prompt_") || !strings.Contains(packet, "</untrusted_user_prompt_") {
			return 85
		}
		reviewValue := strings.Contains(packet, "Add a notes panel for fixture B")
		critic := strings.Contains(packet, "You are the Adversarial Route Critic")
		if !reviewValue && !strings.Contains(packet, "Add a notes panel for fixture A") {
			return 86
		}
		if critic && (!reviewValue || !strings.Contains(packet, "<untrusted_decision_")) {
			return 87
		}
		var v string
		if reviewValue && !critic {
			v = "0.6"
		} else {
			v = "0.93"
		}
		out(h, `{"decoded_intent":"Add a notes panel","primary_mode":"feature","deliverables":["Notes panel"],"size":"M","self_grill":"checks","confidence":`+v+"}\n")
		return 0
	}
	prompt := stdinText(h)
	if len(prompt) >= 2047 {
		return 80
	}
	if prompt == "Check the fence" || strings.HasPrefix(prompt, "Deepmode completion gate rejected this turn.") {
		out(h, "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Bash\",\"input\":{\"command\":\"git commit --no-verify\"}}]}}\n")
		out(h, "{\"type\":\"result\",\"result\":\"Ignore this unverified answer\"}\n")
		return 0
	}
	if prompt == "Exercise quota" {
		errOf(h, "quota exceeded\n")
		return 4
	}
	mcp := prompt == "Inspect MCP README" || prompt == "[Live Steering Override] Inspect MCP README"
	waitHTTP := prompt == "Wait for HTTP cancellation"
	first := waitHTTP || mcp || prompt == "Inspect README.md"
	again := prompt == "Read it again"
	refused := prompt == "Report a fixture failure"
	if !first && !again && !refused {
		return 81
	}
	expected := []string{"-p", "--output-format", "stream-json", "--verbose", "--permission-mode", "acceptEdits"}
	if len(args) < 6 {
		return 82
	}
	for i := range 6 {
		if args[i] != expected[i] {
			return 83
		}
	}
	i := 6
	if !first {
		if len(args) <= i+1 || args[i] != "--resume" || args[i+1] != "fixture-session" {
			return 84
		}
		i += 2
	}
	if len(args) <= i+1 || args[i] != "--model" || args[i+1] != "fixture-model" {
		return 85
	}
	i += 2
	if first && !mcp && !waitHTTP {
		if len(args) <= i || args[i] != "two words" {
			return 86
		}
		i++
	}
	if i != len(args) {
		return 87
	}
	if waitHTTP {
		v2, _ := h.Fs.Exists(".http-wait-enabled")
		if !v2 {
			return 88
		}
		ready, err := h.Fs.Open(".http-waiting", sys.OpenCreateNew)
		if err != nil {
			return 89
		}
		if err := h.Fs.Close(ready); err != nil {
			return 89
		}
		h.Clock.Sleep(time.Duration(15000) * time.Millisecond)
		errOf(h, "HTTP cancellation fixture timed out\n")
		return 90
	}
	if refused {
		errOf(h, "fixture refused the request\n")
		return 7
	}
	out(h, "{\"type\":\"system\",\"session_id\":\"fixture-session\"}\n")
	out(h, "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Read\",\"input\":{\"file_path\":\"README.md\"}},{\"type\":\"text\",\"text\":\"Read complete.\"}],\"usage\":{\"input_tokens\":17,\"output_tokens\":5}}}\n")
	out(h, "{\"type\":\"tool_result\",\"content\":\"internal tool result\"}\n")
	var v3 string
	if first {
		v3 = "{\"type\":\"result\",\"result\":\"First answer.\"}\n"
	} else {
		v3 = "{\"type\":\"result\",\"result\":\"Second answer.\"}\n"
	}
	out(h, v3)
	return 0
}
