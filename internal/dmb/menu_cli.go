package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func menuCLI(h *Host, args []string) (byte, error) {
	var directory *string
	compactValue := false
	prompt := ""
	stdin := false
	json := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		switch arg {
		case "--compact":
			compactValue = true
		case "--stdin":
			stdin = true
		case "--json":
			json = true
		case "--root", "--prompt":
			value, ok := rt.At(args, i)
			if !ok {
				h.Stdio.Eprintln("missing value for " + arg)
				return 2, nil
			}
			i++
			if arg == "--root" {
				directory = new(value)
			} else {
				prompt = value
			}
		default:
			h.Stdio.Eprintln("autoroute menu: unknown arg " + simDebug(arg))
			return 2, nil
		}
	}
	if stdin {
		v, err := readPromptSource(h, "-")
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
		prompt = v
	}
	if rt.Trim(prompt) == "" {
		h.Stdio.Eprintln("autoroute menu: prompt cannot be empty")
		return 2, nil
	}
	if !compactValue {
		full, err := routePacket(h, prompt, directory)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("autoroute menu: " + failure.Message)
			return 2, nil
		}
		var rendered string
		if json {
			rendered = prettyJSON(orderedJSON(full))
		} else {
			rendered = streamString(full, []string{"llm_router_prompt"})
		}
		if err := h.Stdio.Write([]byte(rendered + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	root := rt.Or(directory, "")
	if !(root == "") {
		if _, err := quotaRoot(h, root); err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("autoroute menu: " + failure.Message)
			return 2, nil
		}
	}
	found := compactMenu(h, prompt, root)
	if found == nil {
		h.Stdio.Eprintln("autoroute menu: cannot build packet")
		return 2, nil
	}
	raw := jsonx.Encode(*found)
	if json {
		pretty := prettyJSON(raw)
		if len(pretty) <= 2400 {
			if err := h.Stdio.Write([]byte(pretty + "\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
	}
	if err := h.Stdio.Write([]byte(raw + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
