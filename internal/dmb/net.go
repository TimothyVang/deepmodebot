package dmb

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func netResearch(h *Host, cmd string, rest []string, ranked bool) (byte, error) {
	output, err := func() (string, error) {
		if cmd == "research" {
			v, err := researchExecute(h, rest, ranked)
			if err != nil {
				return "", err
			}
			return v, nil
		}
		v, err := fetchPapersCLI(h, rest)
		if err != nil {
			return "", err
		}
		return v, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-net " + cmd + ": " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(output)); err != nil {
		return 0, err
	}
	return 0, nil
}

func netCLI(h *Host, args []string) (byte, error) {
	cmd, ok := rt.At(args, 0)
	if !ok {
		cmd = "help"
	}
	var rest []string
	if len(args) == 0 {
		rest = []string{}
	} else {
		rest = slices.Clone(args[1:len(args)])
	}
	switch cmd {
	case "help", "-h", "--help":
		if err := h.Stdio.Write([]byte("Usage: dmb-net <research|sources|route|guard|cache-stats|trending|pr-overlap|fetch-papers|webhook> [args...]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "-V", "--version":
		if err := h.Stdio.Write([]byte("dmb-net " + dmbVersion + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	case "research", "fetch-papers":
		v, err := netResearch(h, cmd, rest, false)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "route", "sources":
		v2, err := researchCLI(h, cmd, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "trending":
		return trendingNetCLI(h, rest), nil
	case "pr-overlap":
		v3, err := overlapNetCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "webhook":
		v4, err := ghWebhook(h, rest)
		if err != nil {
			return 0, err
		}
		return v4, nil
	case "guard":
		v5, err := netGuardCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v5, nil
	case "cache-stats":
		v6, err := netCacheCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v6, nil
	default:
		h.Stdio.Eprintln("dmb-net: unknown subcommand " + jsonx.Encode(cmd))
		return 2, nil
	}
}
