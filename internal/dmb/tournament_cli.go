package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type TourArgs struct {
	Cmd      string
	Flags    rt.Map[string, string]
	Receipts []string
	Count    int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *TourArgs) SetDefaults() {
	v.Count = 12
}

func tourOption(opts *TourArgs, cmd, flag string, args []string, i *int) error {
	switch flag {
	case "--json", "--has-factory", "--empty-dir", "--stdin", "--prompt-stdin", "--force":
		opts.Flags.Insert(flag, "1")
	default:
		value, ok := rt.At(args, *i)
		if !ok {
			return DbError{Message: "missing value for " + flag}
		}
		*i++
		if flag == "--entrants" {
			v, err := rt.ParseCount(value)
			if err != nil {
				return DbError{Message: "invalid --entrants"}
			}
			opts.Count = v
		}
		if flag == "--receipt" && cmd == "pitch" {
			opts.Receipts = append(opts.Receipts, value)
		} else {
			opts.Flags.Insert(flag, value)
		}
	}
	return nil
}

func tourRequire(opts TourArgs, cmd string, required []string) error {
	for _, key := range required {
		if !opts.Flags.Has(key) {
			names := strings.Join(required, ", ")
			if cmd == "init" {
				names = "--root and --slug"
			}
			if cmd == "pitch" {
				names += ", --receipt"
			}
			return DbError{Message: "tournament " + cmd + " requires " + names}
		}
	}
	return nil
}

func tourParse(raw string, args []string) (TourArgs, error) {
	var cmd string
	switch raw {
	case "submit":
		cmd = "pitch"
	case "advance":
		cmd = "judge"
	case "rank":
		cmd = "status"
	case "report":
		cmd = "render"
	default:
		cmd = raw
	}
	var required []string
	switch cmd {
	case "route":
		required = []string{}
	case "init":
		required = []string{"--root", "--slug"}
	case "pitch":
		required = []string{"--dir", "--entrant", "--title", "--thesis", "--gap-kind"}
	case "rebut":
		required = []string{"--dir", "--match", "--entrant", "--target", "--attack", "--receipt"}
	case "dropout":
		required = []string{"--dir", "--entrant", "--reason"}
	case "judge":
		required = []string{"--dir", "--match", "--winner", "--judge-model", "--verified-receipt", "--rationale"}
	case "status", "render":
		required = []string{"--dir"}
	default:
		return TourArgs{}, DbError{Message: "tournament: unknown subcommand " + simDebug(raw)}
	}
	var optional []string
	switch cmd {
	case "route":
		optional = []string{"--root", "--prompt", "--stdin", "--has-factory", "--empty-dir", "--json"}
	case "init":
		optional = []string{"--prompt", "--prompt-stdin", "--entrants", "--force", "--json"}
	case "pitch":
		optional = []string{"--receipt", "--counter-risk"}
	case "judge":
		optional = []string{"--graft-from", "--graft"}
	case "status":
		optional = []string{"--json"}
	case "render":
		optional = []string{"--out", "--json"}
	default:
		optional = []string{}
	}
	opts := TourArgs{Cmd: cmd, Flags: rt.Map[string, string]{}, Count: 12}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if !slices.Contains(required, flag) && !slices.Contains(optional, flag) {
			if cmd == "route" && !strings.HasPrefix(flag, "--") {
				v, _ := opts.Flags.Get("--prompt")
				if v == "" {
					opts.Flags.Insert("--prompt", flag)
					continue
				}
			}
			return TourArgs{}, DbError{Message: "tournament " + cmd + ": unknown arg " + simDebug(flag)}
		}
		if err := tourOption(&opts, cmd, flag, args, &i); err != nil {
			return TourArgs{}, err
		}
	}
	if err := tourRequire(opts, cmd, required); err != nil {
		return TourArgs{}, err
	}
	return opts, nil
}

func tourRoute(h *Host, f rt.Map[string, string], prompt string) (string, error) {
	clean := prompt
	for strings.HasPrefix(clean, "\ufeff") {
		clean = clean[3:]
	}
	if rt.Trim(clean) == "" {
		return "", DbError{Message: "prompt must be non-empty"}
	}
	factory := f.Has("--has-factory")
	empty := f.Has("--empty-dir")
	v, v2 := f.Get("--root")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		factory = factory || fileExists(h, nativeJoin(result.Value, "factory.json"))
		if result2 := rt.Try(h.Fs.List(result.Value)); result2.Err == nil {
			var found bool
			found2 := false
			for _, entry := range result2.Value {
				if entry.Name != ".scratch" && entry.Name != ".DS_Store" {
					found = true
					found2 = true
					break
				}
			}
			if !found2 {
				found = false
			}
			empty = empty || !found
		}
	}
	result2 := classifyPrompt(rt.Trim(clean), factory, empty)
	if f.Has("--json") {
		v3, err := jsonx.Parse(jsonx.Encode(result2))
		if err != nil {
			v3 = jsonx.Value{}
		}
		return prettyJSON(orderedJSON(v3)), nil
	}
	var gate string
	if result2.CheckpointBeforeCode {
		gate = "checkpoint"
	} else {
		gate = "direct"
	}
	return "mode=" + result2.Mode + " intent=" + result2.Intent + " vagueness=" + result2.Vagueness + " gate=" + gate + "\nreason: " + result2.Reason, nil
}

func tourExecute(h *Host, opts TourArgs) (string, error) {
	f := opts.Flags
	dir, _ := f.Get("--dir")
	entrant, _ := f.Get("--entrant")
	id, _ := f.Get("--match")
	json := f.Has("--json")
	switch opts.Cmd {
	case "init":
		v, _ := f.Get("--root")
		v2, _ := f.Get("--slug")
		v3, _ := f.Get("--prompt")
		v4, err := tourInit(h, v, v2, v3, opts.Count, f.Has("--force"))
		if err != nil {
			return "", err
		}
		if json {
			return prettyJSON(orderedJSON(v4)), nil
		}
		return "initialized " + jsonField(v4, "entrant_count") + "-entrant tournament at " + boardDisplay(v4, "dir", ""), nil
	case "pitch":
		v, _ := f.Get("--title")
		v2, _ := f.Get("--thesis")
		v3, _ := f.Get("--gap-kind")
		v5 := slices.Clone(opts.Receipts)
		v4, _ := f.Get("--counter-risk")
		n, err := tourPitch(h, dir, TourPitch{Entrant: entrant, Title: v, Thesis: v2, GapKind: v3, Receipts: v5, CounterRisk: v4})
		if err != nil {
			return "", err
		}
		var noun string
		if n == 1 {
			noun = "receipt"
		} else {
			noun = "receipts"
		}
		return "recorded pitch for " + entrant + " (" + strconv.Itoa(n) + " submitted " + noun + ")", nil
	case "rebut":
		target, _ := f.Get("--target")
		v6, _ := f.Get("--attack")
		v7, _ := f.Get("--receipt")
		if err := tourRebut(h, dir, TourRebut{MatchID: id, Entrant: entrant, Target: target, Attack: v6, Receipt: v7}); err != nil {
			return "", err
		}
		return "recorded rebuttal in " + id + ": " + entrant + " against " + target, nil
	case "dropout":
		v8, _ := f.Get("--reason")
		if err := tourDropout(h, dir, entrant, v8); err != nil {
			return "", err
		}
		return "marked " + entrant + " as dropout", nil
	case "judge":
		winner, _ := f.Get("--winner")
		v9, _ := f.Get("--judge-model")
		v10, _ := f.Get("--verified-receipt")
		v11, _ := f.Get("--rationale")
		v12, _ := f.Get("--graft-from")
		v13, _ := f.Get("--graft")
		next, err := tourJudge(h, dir, TourJudge{MatchID: id, Winner: winner, JudgeModel: v9, VerifiedReceipt: v10, Rationale: v11, GraftFrom: v12, GraftInsight: v13})
		if err != nil {
			return "", err
		}
		return "match " + id + ": winner=" + winner + " (advanced to " + rt.Or(next, "champion") + ")", nil
	case "status":
		v14, err := tourStatus(h, dir)
		if err != nil {
			return "", err
		}
		if json {
			return prettyJSON(orderedJSON(v14)), nil
		}
		return "slug=" + boardDisplay(v14, "slug", "") + " champion=" + jsonField(v14, "champion") + " pending_pitches=" + strconv.Itoa(len(rulesRows(v14, "pending_pitches"))) + " ready_matches=" + jsonField(v14, "ready_matches"), nil
	default:
		v15, v16 := f.Get("--out")
		out := rt.TryOK(v15, v16, rt.NotFound{}).Option()
		path, md, err := tourRender(h, dir, out)
		if err != nil {
			return "", err
		}
		if json {
			return prettyJSON(orderedJSON(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "out", B: cockpitStr(path)}, rt.Tuple2[string, jsonx.Value]{A: "markdown", B: cockpitStr(md)}}))), nil
		}
		return md, nil
	}
}

func tourCommand(h *Host, args []string) (string, error) {
	help := "tournament <route|init|pitch|submit|rebut|dropout|judge|advance|status|rank|render|report>"
	raw, ok := rt.At(args, 0)
	if !ok {
		return "", DbError{Message: "usage: " + help + " ..."}
	}
	if raw == "-h" || raw == "--help" || raw == "help" {
		return help + "\n", nil
	}
	opts, err := tourParse(raw, slices.Clone(args[1:len(args)]))
	if err != nil {
		return "", err
	}
	cmd := opts.Cmd
	ok3 := opts.Flags.Has("--stdin") || opts.Flags.Has("--prompt-stdin")
	if !ok3 {
		v, _ := opts.Flags.Get("--prompt")
		ok3 = v == "-"
	}
	if ok3 {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return "", DbError{Message: "failed to read stdin"}
		}
		v2, err := rt.Text(bytesValue)
		if err != nil {
			return "", DbError{Message: "failed to read stdin: stream did not contain valid UTF-8"}
		}
		opts.Flags.Insert("--prompt", v2)
	}
	if cmd == "route" {
		v3, _ := opts.Flags.Get("--prompt")
		v4, err := tourRoute(h, opts.Flags, v3)
		if err != nil {
			return "", err
		}
		return v4 + "\n", nil
	}
	text, err := tourExecute(h, opts)
	if err != nil {
		failure := err.(DbError)
		return "", DbError{Message: "tournament " + cmd + ": " + failure.Message}
	}
	if cmd == "render" && !opts.Flags.Has("--json") {
		return text, nil
	}
	return text + "\n", nil
}

func tournamentCLI(h *Host, args []string) (byte, error) {
	output, err := tourCommand(h, args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(output)); err != nil {
		return 0, err
	}
	return 0, nil
}
