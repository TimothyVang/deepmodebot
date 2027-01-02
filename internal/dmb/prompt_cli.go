package dmb

import (
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func promptClarifyText(result jsonx.Value) string {
	if !mcpBool(result, "needs_clarification") {
		return "clarify [CLEAR_RUN_AUTONOMOUSLY]: 0 questions needed"
	}
	sigs := strings.Join(visualStrings(result, "signals"), ", ")
	var text strings.Builder
	text.WriteString("clarify [ASK_ONCE_UPFRONT]: " + sigs)
	v, _ := result.Get("questions")
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			q := boardDisplay(items[i], "question", "")
			options := strings.Join(visualStrings(items[i], "options"), "; ")
			text.WriteString("\n  Q" + strconv.Itoa(i+1) + ": " + q + " -> " + options)
		}
	}
	return text.String()
}

func promptRun(h *Host, args []string) (string, error) {
	help := "prompt <clarify|upgrade|mask-seeds|suggest>"
	cmd, ok := rt.At(args, 0)
	if !ok {
		return "", DbError{Message: "usage: " + help + " ..."}
	}
	if ciIn([]string{"-h", "--help", "help"}, cmd) {
		return help, nil
	}
	if cmd == "suggest" {
		v, err := suggestRun(h, args)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if !ciIn([]string{"clarify", "upgrade", "mask-seeds"}, cmd) {
		return "", DbError{Message: "prompt: unknown subcommand " + simDebug(cmd)}
	}
	mask := cmd == "mask-seeds"
	var quotes []string
	var root *string
	json, text, err := promptInput(h, args, cmd, mask, &quotes, &root)
	if err != nil {
		return "", err
	}
	if cmd == "clarify" {
		result := analyzeAmbiguity(text)
		if json {
			return prettyJSON(orderedJSON(result)), nil
		}
		return promptClarifyText(result), nil
	}
	if rt.Trim(text) == "" {
		return "", DbError{Message: "prompt " + cmd + ": prompt cannot be empty"}
	}
	if mask {
		masked := maskSeeds(text, quotes)
		if !json {
			return masked, nil
		}
		seeds := jsonx.Encode(analyzeSeeds(text).Seeds)
		raw := "{\"seed_blind_prompt\":" + jsonx.Encode(masked) + ",\"seeds\":" + seeds + "}"
		v3, err := jsonx.Parse(raw)
		if err != nil {
			v3 = jsonx.Value{}
		}
		return prettyJSON(orderedJSON(v3)), nil
	}
	result2, err := upgradePrompt(h, text, root)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "prompt upgrade: " + failure.Message}
	}
	if !json {
		return result2.UpgradedPrompt, nil
	}
	v4, err := jsonx.Parse(jsonx.Encode(result2))
	if err != nil {
		v4 = jsonx.Value{}
	}
	return prettyJSON(orderedJSON(v4)), nil
}

func promptInput(h *Host, args []string, cmd string, mask bool, quotes *[]string, root **string) (bool, string, error) {
	stdin := false
	json := false
	text := ""
	i := 1
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--stdin" {
			stdin = true
			continue
		}
		if flag == "--json" {
			json = true
			continue
		}
		if flag != "--prompt" {
			var v2 string
			if mask {
				v2 = "--quote"
			} else {
				v2 = "--root"
			}
			if flag != v2 {
				return false, "", DbError{Message: "prompt " + cmd + ": unknown arg " + simDebug(flag)}
			}
		}
		value, ok2 := rt.At(args, i)
		if !ok2 {
			return false, "", DbError{Message: "missing value for " + flag}
		}
		i++
		if flag == "--prompt" {
			text = value
		} else if mask {
			*quotes = append(*quotes, value)
		} else {
			*root = new(value)
		}
	}
	if stdin {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			failure := err.(sys.IoError)
			return false, "", DbError{Message: "failed to read stdin: " + gateMapError(failure.Kind)}
		}
		v2, err := rt.Text(bytesValue)
		if err != nil {
			return false, "", DbError{Message: "failed to read stdin: stream did not contain valid UTF-8"}
		}
		text = v2
	}
	return json, text, nil
}

func promptCLI(h *Host, args []string) (byte, error) {
	text, err := promptRun(h, args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
