package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type LoopCliOpts struct {
	Target           *string
	HarnessOpt       *string
	MaxIterationsOpt *int
	CyclesOpt        *int
	WindowMS         *int64
	MaxCostOpt       *string
	SprintOpt        *int64
	DryRun           bool
	Supervise        bool
	Background       bool
	Ticket           *int
	AsJSON           bool
	Strict           bool
	RatchetFlag      bool
	NetNegativeFlag  bool
	InitRatchet      bool
	ResetRatchet     bool
	Fresh            bool
	WriteGoalOpt     *string
}

func loopParsePositiveCostUsd(raw, label string) (float64, error) {
	n, _ := rt.ParseFloat(rt.Trim(raw))
	if n <= 0.0 || !rt.IsFinite(n) {
		return 0, DbError{Message: label + " must be a positive finite number"}
	}
	return n, nil
}

func loopCLIValue(o *LoopCliOpts, flag, raw string) error {
	switch flag {
	case "--harness":
		o.HarnessOpt = new(raw)
	case "--write-goal":
		o.WriteGoalOpt = new(raw)
	case "--hours":
		window, err := loopParseWindow(raw)
		o.WindowMS = window
		return err
	case "--max-cost":
		if _, err := loopParsePositiveCostUsd(raw, flag); err != nil {
			return err
		}
		o.MaxCostOpt = new(raw)
	case "--sprint":
		n, _ := rt.ParseInt(raw, int64(math.MaxInt64))
		if n < 1 {
			return DbError{Message: "--sprint must be a positive integer"}
		}
		o.SprintOpt = new(n)
	default:
		n2, _ := rt.ParseCount(raw)
		if n2 < 1 {
			return DbError{Message: flag + " must be a positive integer (>= 1), got " + simDebug(raw)}
		}
		if flag == "--cycles" {
			o.CyclesOpt = new(n2)
		} else {
			o.MaxIterationsOpt = new(n2)
		}
	}
	return nil
}

func loopParseWindow(raw string) (*int64, error) {
	hours, _ := rt.ParseFloat(rt.Trim(raw))
	ms := math.Round(hours * 3600000)
	if !rt.IsFinite(ms) || ms < 1 || ms > 9e15 {
		return nil, DbError{Message: "--hours must specify a finite duration of at least one millisecond within range"}
	}
	return new(int64(ms)), nil
}

func loopParseCLIOpts(action string, args []string) (LoopCliOpts, error) {
	o := LoopCliOpts{Supervise: action == "supervise" || action == "watch"}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "--dry-run":
			o.DryRun = true
		case "--background":
			o.Background = true
		case "--watch-ticket":
			v, _ := rt.At(args, i)
			v2, err := rt.ParseCount(v)
			if err != nil {
				return LoopCliOpts{}, DbError{Message: "invalid watchdog ticket"}
			}
			o.Ticket = new(v2)
			i++
		case "--fresh":
			o.Fresh = true
		case "--json":
			o.AsJSON = true
		case "--strict":
			o.Strict = true
		case "--ratchet":
			o.RatchetFlag = true
		case "--init-ratchet":
			o.InitRatchet = true
		case "--reset-ratchet":
			o.ResetRatchet = true
		case "--net-negative":
			o.RatchetFlag = true
			o.NetNegativeFlag = true
		case "--harness", "--max-iterations", "--cycles", "--max-cost", "--hours", "--sprint", "--write-goal":
			raw, ok := rt.At(args, i)
			if !ok {
				return LoopCliOpts{}, DbError{Message: "missing value for " + flag}
			}
			i++
			if err := loopCLIValue(&o, flag, raw); err != nil {
				return LoopCliOpts{}, err
			}
		default:
			if strings.HasPrefix(flag, "-") || o.Target != nil {
				return LoopCliOpts{}, DbError{Message: "loop " + action + ": unknown arg " + simDebug(flag)}
			}
			o.Target = new(flag)
		}
	}
	if err := loopValidateCLIOpts(action, o); err != nil {
		return LoopCliOpts{}, err
	}
	return o, nil
}

func loopValidateCLIOpts(action string, o LoopCliOpts) error {
	if o.WindowMS != nil && !slices.Contains([]string{"run", "improve", "supervise", "watch"}, action) {
		return DbError{Message: "--hours requires loop run, improve, or supervise"}
	}
	if o.Background && (action != "supervise" || o.DryRun || o.Ticket != nil) {
		return DbError{Message: "--background requires loop supervise without --dry-run"}
	}
	if action == "watch" && o.Ticket == nil {
		return DbError{Message: "missing watchdog ticket"}
	}
	if o.Ticket != nil && !o.Supervise {
		return DbError{Message: "unexpected watchdog ticket"}
	}
	if (o.InitRatchet || o.ResetRatchet) && action != "audit" {
		return DbError{Message: "loop " + action + ": --init-ratchet/--reset-ratchet are only supported on `audit`"}
	}
	if o.RatchetFlag && action != "improve" {
		return DbError{Message: "loop " + action + ": --ratchet/--net-negative are only supported on `improve`"}
	}
	return nil
}

func loopCLI(h *Host, args []string) (byte, error) {
	action, ok := rt.At(args, 0)
	if !ok {
		action = "help"
	}
	if action == "-h" || action == "--help" || action == "help" {
		if err := h.Stdio.Write([]byte(`dmb loop — autonomous goal-driven verification & improvement loop
Subcommands:
  audit [path] [--json] [--strict] [--init-ratchet] [--reset-ratchet] [--write-goal <goal.md>]
  manifest <init|add|update|check|<manifest.json>> [flags]
  status <goal.md> [--sprint N] [--json]
  check <goal.md> [--sprint N] [--json]
  run <goal.md> [--harness auto|claude|codex|agy|omp] [--max-iterations N] [--sprint N] [--fresh] [--dry-run]
      continues the goal's interrupted run, if any; --fresh starts over
  resume [path]   continue every interrupted run in this project
  improve [path_or_goal] [--cycles N] [--harness auto|claude|codex|agy|omp] [--ratchet] [--net-negative] [--max-cost USD] [--dry-run]
  holdout add --root R --name N --cmd CMD [--cwd REL] [--timeout S] [--suite-dir DIR]
  holdout run --root R [--json]
  plan [--contract FILE] [--candidate FILE] [--reviews FILE] [--output FILE] [--json]
Delivery goal fields: delivery_repo, delivery_head, delivery_base, delivery_workflow (all four or none).
`)); err != nil {
			return 0, err
		}
		if err := h.Stdio.Write([]byte(`  supervise <goal.md> [--background] [--harness NAME] [--max-iterations N] [--max-cost USD] [--dry-run] [--fresh]
      requires full requirements, manifest and distinct joined check; background restarts interrupted supervision
  cancel <goal.md>   request a supervised stop at the next worker boundary
  replay <goal.md>   inspect goal-local strategy evidence and decisions
  --hours N   optional wall-clock window on run, improve, and supervise; persists on resume
`)); err != nil {
			return 0, err
		}
		return 0, nil
	}
	rest := slices.Clone(args[1:len(args)])
	switch action {
	case "audit":
		v, err := loopAuditCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v, nil
	case "manifest":
		v2, err := loopManifestCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v2, nil
	case "plan":
		v3, err := loopPlanCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v3, nil
	case "holdout":
		v4, err := loopHoldoutCLI(h, rest)
		if err != nil {
			return 0, err
		}
		return v4, nil
	case "run", "improve", "status", "check", "supervise", "watch", "cancel", "replay":
		v5, err := loopGoalCLI(h, action, rest)
		if err != nil {
			return 0, err
		}
		return v5, nil
	case "resume":
		v6, ok2 := rt.At(rest, 0)
		if !ok2 {
			v6 = "."
		}
		v7, err := loopResumeInterrupted(h, v6)
		if err != nil {
			return 0, err
		}
		return v7, nil
	default:
		h.Stdio.Eprintln("loop: unknown action " + simDebug(action))
		if _, err := loopCLI(h, []string{"help"}); err != nil {
			return 0, err
		}
		return 2, nil
	}
}
