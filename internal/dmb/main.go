package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func main(h *Host) (byte, error) {
	args := h.Env.Args()
	if len(args) == 1 && args[0] == "--runtime" {
		if err := h.Stdio.Write([]byte(runtimeMarker + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if sys.Target() != sys.Windows && !(len(args) == 0) && args[0] == "__leased" {
		{
			return leasedSupervise(h, args), nil
		}
	}
	if len(args) == 1 && args[0] == "__studio-box-proxy" {
		return proxyChild(h), nil
	}
	if len(args) == 1 && args[0] == "__studio-run" {
		{
			return httpJobCLI(h), nil
		}
	}
	stem := invokedStem(h)
	if stem == "deepmode" {
		subject := frontdoor(args)
		switch subject {
		case FrontdoorHelp:
			if err := h.Stdio.Write([]byte(deepmodeHelp())); err != nil {
				return 0, err
			}
			return 0, nil
		case FrontdoorUnknown:
			token := args[0]
			h.Stdio.Eprintln("Unknown command: " + token + "\nHint: to run a single-word prompt use `deepmode run \"" + token + "\"` or `deepmode -- \"" + token + "\"`.\n")
			if err := h.Stdio.Write([]byte(deepmodeHelp())); err != nil {
				return 0, err
			}
			return 2, nil
		case FrontdoorRun:
			{
				v, err := runCLI(h, args, false)
				if err != nil {
					return 0, err
				}
				return v, nil
			}
		case FrontdoorCommand:
		}
	}
	command := entryCommand(stem, args)
	if stem == "dmb-net" {
		{
			h := h.Clone()
			h.Tasks = rt.PoolTasks()
			v, err := netCLI(h, args)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
	}
	if stem == "dmb-gate" {
		{
			h := h.Clone()
			h.Tasks = rt.PoolTasks()
			h.Random = sys.LiveRandom()
			v, err := gateCLI(h, args, true)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
	}
	{
		h := h.Clone()
		h.Random = sys.LiveRandom()
		h.Tasks = rt.PoolTasks()
		if stem == "dmb-studio" {
			v, err := studioEntry(h, command, args)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
		v2, err := dispatchCLI(h, command, args, false)
		if err != nil {
			return 0, err
		}
		return v2, nil
	}
}
