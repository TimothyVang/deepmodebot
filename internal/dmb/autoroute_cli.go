package dmb

import (
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func verifyRouteArgs(h *Host, args []string) (string, byte, error) {
	var root *string
	var file *string
	prompt := ""
	round := 1
	strict := false
	json := false
	stdin := false
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--strict":
			strict = true
		case "--json":
			json = true
		case "--decision-stdin":
			stdin = true
		case "--critic-round":
			v, _ := rt.At(args, i)
			v2, _ := rt.ParseCount(v)
			round = v2
			if round != 1 && round != 2 {
				return "", 0, DbError{Message: "--critic-round must be 1 or 2"}
			}
			i++
		case "--root", "--prompt", "--decision-file":
			val, ok := rt.At(args, i)
			if !ok {
				return "", 0, DbError{Message: "missing value for " + flag}
			}
			i++
			if flag == "--root" {
				root = new(val)
			} else if flag == "--prompt" {
				prompt = val
			} else {
				file = new(val)
			}
		default:
			return "", 0, DbError{Message: "autoroute verify: unknown arg " + simDebug(flag)}
		}
	}
	if strict && rt.Trim(prompt) == "" {
		return "", 0, DbError{Message: "verify --strict requires a non-empty --prompt"}
	}
	raw := ""
	if stdin {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return "", 0, DbError{Message: "failed to read stdin"}
		}
		v, err := rt.Text(bytesValue)
		if err != nil {
			return "", 0, DbError{Message: "failed to read stdin: stream did not contain valid UTF-8"}
		}
		raw = v
	} else if file != nil {
		v, err := devRead(h, *file)
		if err != nil {
			failure := err.(DbError)
			why := rt.Replace(failure.Message, *file+": ", "")
			return "", 0, DbError{Message: "autoroute verify: failed to read decision file: " + why}
		}
		raw = v
	} else {
		return "", 0, DbError{Message: "autoroute verify requires --decision-stdin or --decision-file"}
	}
	decision, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return "", 0, DbError{Message: "invalid decision JSON: " + guardJSONError(raw, bad)}
	}
	result, err := routeVerify(h, decision, prompt, root, round, true)
	if err != nil {
		failure := err.(DbError)
		return "", 0, DbError{Message: "autoroute verify: " + failure.Message}
	}
	return verifyRouteOutput(strict, json, result)
}

func verifyRouteOutput(strict, json bool, result jsonx.Value) (string, byte, error) {
	status := boardDisplay(result, "status", "")
	n := len(visualStrings(result, "violations"))
	c := len(visualStrings(result, "critic_reasons"))
	var output string
	if json {
		output = prettyJSON(orderedJSON(result))
	} else {
		output = "autoroute: " + status + " violations=" + strconv.Itoa(n) + " critic_reasons=" + strconv.Itoa(c)
	}
	var v byte
	if strict && status != "APPROVED" {
		v = 2
	} else {
		v = 0
	}
	return output, v, nil
}

func autorouteCLI(h *Host, args []string) (byte, error) {
	help := "autoroute <route|menu|verify|reroute>"
	cmd, ok := rt.At(args, 0)
	if !ok {
		h.Stdio.Eprintln("usage: " + help + " ...")
		return 2, nil
	}
	rest := slices.Clone(args[1:len(args)])
	switch cmd {
	case "-h", "--help", "help":
		if err := h.Stdio.Write([]byte(help + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "menu":
		v, err := menuCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "route":
		v2, err := routeRunnerCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "reroute":
		v3, err := rerouteCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "verify":
		text, code, err := verifyRouteArgs(h, rest)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
		if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
			return 0, err
		}
		return code, nil
	default:
		h.Stdio.Eprintln("autoroute: unknown subcommand " + simDebug(cmd))
		return 2, nil
	}
}
