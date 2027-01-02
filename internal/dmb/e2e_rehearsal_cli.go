package dmb

import (
	"math"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type RehOptions struct {
	Cmd      string
	Fields   rt.Map[string, string]
	Beats    []string
	Refs     []string
	AutoOK   bool
	Watched  bool
	Duration float64
	Desktop  int64
	Mobile   int64
	Defects  int64
	Cap      int64
	Strict   bool
	JSON     bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RehOptions) SetDefaults() {
	v.Desktop = 1440
	v.Mobile = 390
	v.Cap = 25
}

func rehSetArg(o *RehOptions, key, value string) error {
	switch key {
	case "--duration-sec":
		v, err := rt.ParseFloat(value)
		if err != nil {
			return DbError{Message: "invalid " + key}
		}
		o.Duration = v
	case "--max-rounds":
		v, err := rt.ParseInt(value, int64(math.MaxInt64))
		if err != nil {
			return DbError{Message: "invalid " + key}
		}
		o.Cap = v
	case "--desktop-width":
		v2, err := rt.ParseInt(value, int64(math.MaxInt64))
		if err != nil {
			return DbError{Message: "invalid " + key}
		}
		o.Desktop = v2
	case "--mobile-width":
		v3, err := rt.ParseInt(value, int64(math.MaxInt64))
		if err != nil {
			return DbError{Message: "invalid " + key}
		}
		o.Mobile = v3
	case "--open-p0-p1":
		v4, err := rt.ParseInt(value, int64(math.MaxInt64))
		if err != nil {
			return DbError{Message: "invalid " + key}
		}
		o.Defects = v4
	case "--beats", "--beats-covered":
		o.Beats = ledgerCsv([]string{value})
	case "--references", "--compared-references":
		o.Refs = ledgerCsv([]string{value})
	default:
	}
	o.Fields.Insert(key, value)
	return nil
}

func rehRequired(o RehOptions, cmd string) error {
	missing := o.Fields.Lookup("--slug") == nil
	if cmd == "init" && (missing || o.Fields.Lookup("--app") == nil || o.Fields.Lookup("--intent") == nil) {
		return DbError{Message: "rehearsal init requires --slug, --app, --intent, --beats"}
	}
	if cmd == "approve" && (missing || o.Fields.Lookup("--note") == nil) {
		return DbError{Message: "rehearsal approve requires --slug and --note"}
	}
	if cmd == "record-run" && (missing || o.Fields.Lookup("--video") == nil || o.Fields.Lookup("--duration-sec") == nil) {
		return DbError{Message: "rehearsal record-run requires --slug, --video, --duration-sec, --beats-covered"}
	}
	if missing {
		return DbError{Message: "rehearsal verdict requires --slug"}
	}
	return nil
}

func e2eRehArgs(args []string) (RehOptions, error) {
	if len(args) == 0 {
		return RehOptions{}, DbError{Message: "usage: e2e rehearsal <init|approve|record-run|record-round|verdict> ..."}
	}
	var cmd string
	if args[0] == "record-round" {
		cmd = "record-run"
	} else {
		cmd = args[0]
	}
	var flags []string
	switch cmd {
	case "init":
		flags = []string{"--app", "--kind", "--intent", "--beats", "--max-rounds", "--references", "--required-producer"}
	case "approve":
		flags = []string{"--note"}
	case "verdict":
		flags = []string{"--strict"}
	case "record-run":
		flags = []string{"--video", "--duration-sec", "--beats-covered", "--desktop-width", "--mobile-width", "--auto-gate-ok", "--watched-full-video", "--video-notes", "--critic-verdict", "--open-p0-p1", "--critic-notes", "--provenance-receipt", "--compared-references"}
	default:
		return RehOptions{}, DbError{Message: "e2e rehearsal: unknown subcommand " + simDebug(cmd)}
	}
	o := RehOptions{Cmd: cmd, Fields: rt.Map[string, string]{}, Desktop: 1440, Mobile: 390, Cap: 25}
	i := 1
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			o.JSON = true
			continue
		}
		if key != "--root" && key != "--slug" && !slices.Contains(flags, key) {
			return RehOptions{}, DbError{Message: "rehearsal " + cmd + ": unknown arg " + simDebug(key)}
		}
		if key == "--strict" {
			o.Strict = true
			continue
		}
		if key == "--auto-gate-ok" {
			o.AutoOK = true
			continue
		}
		if key == "--watched-full-video" {
			o.Watched = true
			continue
		}
		if i == len(args) {
			return RehOptions{}, DbError{Message: "missing value for " + key}
		}
		value := args[i]
		i++
		if err := rehSetArg(&o, key, value); err != nil {
			return RehOptions{}, err
		}
	}
	if err := rehRequired(o, cmd); err != nil {
		return RehOptions{}, err
	}
	return o, nil
}

func e2eRehValidate(o RehOptions) error {
	if o.Cmd == "init" {
		kind, ok := o.Fields.Get("--kind")
		if !ok {
			kind = "web"
		}
		kinds := []string{"web", "cli", "desktop", "mobile", "api", "demo", "tool"}
		if !slices.Contains(kinds, kind) {
			return DbError{Message: "invalid kind " + simDebug(kind) + "; expected one of " + simDebugList(kinds)}
		}
		if len(o.Beats) == 0 {
			return DbError{Message: "beats must contain at least one workflow step"}
		}
		v, _ := o.Fields.Get("--intent")
		if rt.Trim(v) == "" {
			return DbError{Message: "intent must be non-empty"}
		}
	} else if o.Cmd == "approve" {
		v, _ := o.Fields.Get("--note")
		if len(rt.Trim(v)) < 4 {
			return DbError{Message: "approval note must describe the user confirmation"}
		}
	} else if o.Cmd == "record-run" {
		critic, ok := o.Fields.Get("--critic-verdict")
		if !ok {
			critic = "revise"
		}
		if critic != "approve" && critic != "revise" {
			return DbError{Message: "critic_verdict must be 'approve' or 'revise'"}
		}
		if o.Duration <= 0.0 || !rt.IsFinite(o.Duration) {
			return DbError{Message: "duration_sec must be > 0"}
		}
	}
	return nil
}

func e2eRehDisplay(o RehOptions, data jsonx.Value) string {
	if o.JSON {
		return prettyJSON(orderedJSON(data))
	}
	slug := boardDisplay(data, "slug", "")
	version := boardRenderScore(data, "version")
	verdict := boardDisplay(data, "verdict", "")
	v, _ := data.Get("failed_gates")
	failed := v.Encode()
	v2, _ := data.Get("max_rounds")
	capValue := rt.Or(v2.AsInt64(), 25)
	switch o.Cmd {
	case "init":
		return "initialized rehearsal " + slug + " (awaiting user approval)"
	case "approve":
		return "approved rehearsal " + slug
	case "record-run":
		return "v" + strconv.FormatInt(version, 10) + ": " + verdict + " (failed: " + failed + ")"
	default:
		return verdict + " (v" + strconv.FormatInt(version, 10) + "/" + strconv.FormatInt(capValue, 10) + "; failed: " + failed + ")"
	}
}

func e2eRehearsalCLI(h *Host, args []string) (byte, error) {
	opts, err := e2eRehArgs(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	data, err := e2eRehExecute(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("rehearsal " + opts.Cmd + ": " + failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(e2eRehDisplay(opts, data) + "\n")); err != nil {
		return 0, err
	}
	if (opts.Cmd == "record-run" || opts.Strict) && boardDisplay(data, "verdict", "") != "REHEARSAL_PASSED" {
		return 1, nil
	}
	return 0, nil
}
