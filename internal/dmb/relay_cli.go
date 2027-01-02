package dmb

import (
	"math"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func relayCLI(h *Host, args []string) (byte, error) {
	mode, _ := rt.At(args, 0)
	if rt.Equal(args, []string{"--adapter-source"}) {
		source, err := packageAsset(h, "internal/dmb/relay_adapter.go")
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln(failure.Message)
			return 1, nil
		}
		if err := h.Stdio.Write([]byte(source)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if len(args) != 1 || !ciIn([]string{"--mcp", "--serve-relay", "--self-test"}, mode) {
		usage := "Usage: dmb relay --self-test | --serve-relay | --mcp | --adapter-source"
		if mode == "--help" {
			if err := h.Stdio.Write([]byte(usage + "\n")); err != nil {
				return 0, err
			}
			return 0, nil
		}
		h.Stdio.Eprintln(usage)
		return 2, nil
	}
	if mode == "--self-test" {
		v, err := relaySelfTest(h)
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	token := rt.Or(h.Env.Var("DMB_RELAY_TOKEN"), "")
	if mode == "--serve-relay" {
		if rt.Trim(token) == "" {
			h.Stdio.Eprintln("Set DMB_RELAY_TOKEN before starting a network relay")
			return 2, nil
		}
		if err := relayValidate(1, token); err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
		{
			h := h.Clone()
			h.Signals = sys.LiveSignals()
			v2, err := relayServe(h, token)
			if err != nil {
				return 0, err
			}
			return v2, nil
		}
	}
	var port uint16
	if found := h.Env.Var("DMB_RELAY_PORT"); found != nil {
		v2, _ := rt.ParseUint(*found, uint16(math.MaxUint16))
		port = v2
		if err := relayValidate(port, token); err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln(failure.Message)
			return 2, nil
		}
	}
	v3, err := relayStdio(h, port, token)
	if err != nil {
		return 0, err
	}
	return v3, nil
}
