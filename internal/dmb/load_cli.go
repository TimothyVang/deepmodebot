package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const loadUsage string = `Usage: dmb load <command>

  show [--json]             Who uses how many cores, and who waits
  run [OPTIONS] -- COMMAND  Run a heavy command when its cores are free

Options of run:
  --cores N   Cores the command may use (default: a quarter of the machine). Cargo gets this limit too.
  --who NAME  Name in the list (default: the program)
  --land      The last check before a merge: starts before all waiting work
  --alone     A measurement: waits until nothing else runs, and nothing else starts meanwhile`

type LoadRequest struct {
	Kind    string
	Cores   int
	Who     string
	Command []string
}

type LoadShown struct {
	Cores  int         `json:"cores,required"`
	Budget int         `json:"budget,required"`
	Used   int         `json:"used,required"`
	Jobs   []LoadEntry `json:"jobs,required"`
}

func loadCoresFlag(text string) (int, error) {
	cores, _ := rt.ParseCount(text)
	if cores == 0 {
		return 0, UsageError{Message: "--cores must be a whole number above 0"}
	}
	return cores, nil
}

func loadRequest(args []string, machine int) (LoadRequest, error) {
	split := len(args)
	for i := range len(args) {
		if args[i] == "--" {
			split = i
			break
		}
	}
	if split == len(args) {
		return LoadRequest{}, UsageError{Message: "put -- before the command to run"}
	}
	command := slices.Clone(args[(split + 1):len(args)])
	if len(command) == 0 {
		return LoadRequest{}, UsageError{Message: "name a command to run after --"}
	}
	request := LoadRequest{Kind: loadNormal, Cores: max(1, machine/4), Who: command[0], Command: command}
	i := 0
	for i < split {
		flag := args[i]
		if flag == "--land" && request.Kind == loadNormal {
			request.Kind = loadLanding
		} else if flag == "--alone" && request.Kind == loadNormal {
			request.Kind = loadAlone
		} else if flag == "--who" || flag == "--cores" {
			i++
			if i >= split {
				return LoadRequest{}, UsageError{Message: flag + " needs a value"}
			}
			if flag == "--who" {
				request.Who = args[i]
			} else {
				v, err := loadCoresFlag(args[i])
				if err != nil {
					return LoadRequest{}, err
				}
				request.Cores = v
			}
		} else {
			return LoadRequest{}, UsageError{Message: "unexpected argument " + flag}
		}
		i++
	}
	return request, nil
}

// Children end with this process, however it ends.
func loadBindChildren() {
	if sys.Target() != sys.Windows {
		return
	}
	job := CiVolumesCreateJob(0, 0)
	if job == 0 {
		return
	}
	limits := rt.Filled[int](18, 0)
	limits[2] = 0x2000
	if CiVolumesJobLimits(job, 9, limits, 144) == 0 || CiVolumesAssignJob(job, CiVolumesCurrentProcess()) == 0 {
		CiVolumesClose(job)
	}
}

func loadCommand(h *Host, command []string) sys.Command {
	found := harnessPath(h, command[0])
	var program string
	if found == "" {
		program = command[0]
	} else {
		program = found
	}
	lower := rt.AsciiLower(program)
	if sys.Target() == sys.Windows && (strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat")) {
		words := []string{benchQuote(program)}
		for _, arg := range slices.Clone(command[1:len(command)]) {
			words = append(words, benchQuote(arg))
		}
		cmd := sys.NewCommand("cmd.exe")
		cmd.RawWinArgs = new("/d /s /c \"" + strings.Join(words, " ") + "\"")
		return cmd
	}
	cmd2 := sys.NewCommand(program)
	cmd2.Args = slices.Clone(command[1:len(command)])
	return cmd2
}

func loadRun(h *Host, command, extra []string) (byte, error) {
	loadBindChildren()
	cmd := loadCommand(h, command)
	if !(len(extra) == 0) {
		cmd.Env = new(loadEnv(h, extra))
	}
	options := sys.SpawnOptions{Stdin: sys.StdinInherit, Stdout: sys.Inherit, Stderr: sys.Inherit, OwnGroup: false, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return 0, err
	}
	v, err := child.Wait()
	if err != nil {
		return 0, err
	}
	if v.Exited() {
		return v.Number, nil
	}
	return 1, nil
}

func loadShow(h *Host, dir string, machine int, asJSON bool) error {
	turn, err := loadTurn(h, dir)
	if err != nil {
		return err
	}
	list := rt.Try(loadEntries(h, dir))
	_ = h.Fs.Close(turn)
	if list.Err != nil {
		return list.Err
	}
	entries := list.Value
	slices.SortStableFunc(entries, loadOrder)
	if asJSON {
		used := 0
		for _, entry := range entries {
			if entry.Running {
				used += entry.Cores
			}
		}
		rulesPrint(h, jsonx.Encode(LoadShown{Cores: machine, Budget: loadBudget(machine), Used: used, Jobs: entries}))
		return nil
	}
	percent := int(math.Round(loadBusy(h, loadLookMs) * 100.0))
	rulesPrint(h, strconv.Itoa(loadBudget(machine))+" of "+strconv.Itoa(machine)+" cores may be shared out. The processor is "+strconv.Itoa(percent)+"% busy.")
	now := loadNowMs(h)
	for _, entry := range entries {
		var v int
		if now > entry.Since {
			v = now - entry.Since
		} else {
			v = 0
		}
		minutes := v / 60000
		var state string
		if entry.Running {
			state = "runs with"
		} else {
			state = "waits for"
		}
		rulesPrint(h, "  "+outcomeJudgePad(entry.Who, 24, false)+" "+state+" "+strconv.Itoa(entry.Cores)+" cores, "+strconv.Itoa(minutes)+" min")
	}
	if len(entries) == 0 {
		rulesPrint(h, "  Nobody runs or waits.")
	}
	return nil
}

func loadRunCLI(h *Host, args []string, machine int) (byte, error) {
	request, err := loadRequest(args, machine)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("load: " + failure.Message + "\n" + loadUsage)
		return 2, nil
	}
	if h.Env.Var(loadInside) != nil {
		v, err := loadRun(h, request.Command, []string{})
		if err != nil {
			return 0, err
		}
		return v, nil
	}
	held, err := loadTake(h, loadDirectory(h), machine, request.Kind, request.Cores, request.Who)
	if err != nil {
		return 0, err
	}
	defer func() {
		loadRelease(h, held)
	}()
	v2, err := loadRun(h, request.Command, loadLimits(h, held, false))
	if err != nil {
		return 0, err
	}
	return v2, nil
}

func loadCLI(h *Host, args []string) byte {
	machine := h.Tasks.Width()
	first, ok := rt.At(args, 0)
	if !ok {
		first = "show"
	}
	help := []string{"--help", "-h", "help"}
	if len(args) == 1 && ciIn(help, first) || len(args) == 2 && ciIn([]string{"--help", "-h"}, args[1]) {
		rulesPrint(h, loadUsage)
		return 0
	}
	asJSON := len(args) == 2 && args[1] == "--json"
	var result rt.Result[byte, error]
	if first == "show" && (len(args) < 2 || asJSON) {
		result = rt.Try(func() (byte, error) {
			if err := loadShow(h, loadDirectory(h), machine, asJSON); err != nil {
				return 0, err
			}
			return 0, nil
		}())
	} else if first == "run" {
		result = rt.Try(loadRunCLI(h, slices.Clone(args[1:len(args)]), machine))
	} else {
		h.Stdio.Eprintln("load: unknown command " + strings.Join(args, " ") + "\n" + loadUsage)
		return 2
	}
	if result.Err == nil {
		return result.Value
	}
	errValue := result.Err.(sys.IoError)
	h.Stdio.Eprintln("load: " + gateMapError(errValue.Kind))
	return 1
}
