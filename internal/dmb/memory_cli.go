package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func optionValue(opts rt.Map[string, string], key string) string {
	v, _ := opts.Get(key)
	return v
}

type UsageError struct {
	Message string
}

func (e UsageError) Error() string { return rt.Failure("UsageError", e) }

type RejectedNote struct {
	Categories []string
}

func (e RejectedNote) Error() string { return rt.Failure("RejectedNote", e) }

func memoryOption(action, arg string, args, flags []string, i *int, opts *rt.Map[string, string]) error {
	split, ok := rt.Find(arg, "=")
	if !ok {
		split = len(arg)
	}
	flag := arg[:split]
	if !slices.Contains(flags, flag) || split == len(arg) && *i == len(args) {
		if action == "init" {
			return UsageError{Message: "memory init: invalid arguments"}
		}
		if !slices.Contains(flags, flag) {
			return UsageError{Message: "unrecognized arguments: " + arg}
		}
		return UsageError{Message: "argument " + arg + " requires a value"}
	}
	var value string
	if split < len(arg) {
		value = arg[split+1 : len(arg)]
	} else {
		*i++
		value = args[*i-1]
	}
	opts.Insert(flag, value)
	return nil
}

func parseMemoryArgs(args []string) (rt.Map[string, string], error) {
	if len(args) < 2 {
		return rt.Map[string, string]{}, UsageError{Message: "usage: memory <init|put|recall|compact|stats|scan> ..."}
	}
	action := args[1]
	var flags []string
	switch action {
	case "put":
		flags = []string{"--root", "--key", "--kind", "--content", "--priority", "--tags", "--source", "--ttl-hours"}
	case "recall":
		flags = []string{"--root", "--query", "--kind", "--budget-tokens", "--limit", "--format"}
	case "compact":
		flags = []string{"--root", "--max-records"}
	case "init", "stats", "scan":
		flags = []string{"--root"}
	default:
		return rt.Map[string, string]{}, UsageError{Message: "unknown memory subcommand: " + action}
	}
	var opts rt.Map[string, string]
	i := 2
	for i < len(args) {
		arg := args[i]
		i++
		if action == "recall" && arg == "--no-touch" || action != "recall" && action != "put" && arg == "--json" {
			opts.Insert(arg, "")
			continue
		}
		if err := memoryOption(action, arg, args, flags, &i, &opts); err != nil {
			return rt.Map[string, string]{}, err
		}
	}
	if action == "put" {
		for _, required := range []string{"--key", "--kind", "--content"} {
			if !opts.Has(required) {
				return rt.Map[string, string]{}, UsageError{Message: "put requires " + required}
			}
		}
	}
	return opts, nil
}

func auditNote(path, key string, categories []string, now float64) error {
	db, err := openDB(path, false)
	if err != nil {
		return err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	if err := initSchema(db); err != nil {
		return err
	}
	if err := executeBound(db, "INSERT INTO memory_audit(key,categories,created_at) VALUES (?1,?2,?3)", []Param{ParamText{key}, ParamText{strings.Join(categories, ",")}, ParamReal{now}}); err != nil {
		return err
	}
	return nil
}

func putNote(h *Host, root string, opts rt.Map[string, string], now float64) (string, error) {
	v2 := optionValue(opts, "--key")
	v3 := optionValue(opts, "--kind")
	v4 := optionValue(opts, "--content")
	v5 := optionValue(opts, "--tags")
	v6 := optionValue(opts, "--source")
	v, err := rt.ParseInt(optionValue(opts, "--priority"), int64(math.MaxInt64))
	if err != nil {
		v = 2
	}
	v7, _ := rt.ParseFloat(optionValue(opts, "--ttl-hours"))
	note := MemoryWrite{Key: v2, Kind: v3, Content: v4, Tags: v5, Source: v6, Priority: v, TtlHours: v7}
	if err := cleanMemory(&note); err != nil {
		return "", err
	}
	rules := screenRules()
	categories := noteViolations(rules, []string{note.Key, note.Kind, note.Content, note.Tags, note.Source})
	path, err := memoryPath(h, root)
	if err != nil {
		return "", err
	}
	if !(len(categories) == 0) {
		key := note.Key
		if !(len(noteViolations(rules, []string{key})) == 0) {
			digest := hex.EncodeToString(rt.SHA256([]byte(key)))
			key = "redacted:" + digest[:12]
		}
		_ = auditNote(path, key, categories, now)
		return "", RejectedNote{Categories: categories}
	}
	v8, err := writeMemory(path, note, now)
	if err != nil {
		return "", err
	}
	return v8, nil
}

type FlaggedRow struct {
	Categories []string `json:"categories,required"`
	ID         int64    `json:"id,required"`
}

type ScanReport struct {
	DB      string       `json:"db,required"`
	Flagged []FlaggedRow `json:"flagged,required"`
	Scanned int          `json:"scanned"`
}

func scanNotes(h *Host, path string) (ScanReport, error) {
	report := ScanReport{DB: path, Flagged: []FlaggedRow{}}
	v, err := h.Fs.Exists(path)
	if err != nil {
		return ScanReport{}, err
	}
	if !v {
		return report, nil
	}
	rules := screenRules()
	db, err := openDB(path, true)
	if err != nil {
		return ScanReport{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA query_only=ON"); err != nil {
		return ScanReport{}, err
	}
	stmt, err := prepare(db, "SELECT id,key,kind,content,tags,source FROM memories ORDER BY id")
	if err != nil {
		return ScanReport{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return ScanReport{}, err
		}
		if !v2 {
			break
		}
		categories := noteViolations(rules, []string{columnText(stmt, 1), columnText(stmt, 2), columnText(stmt, 3), columnText(stmt, 4), columnText(stmt, 5)})
		if !(len(categories) == 0) {
			report.Flagged = append(report.Flagged, FlaggedRow{ID: SqliteNumber(stmt, 0), Categories: categories})
		}
		report.Scanned++
	}
	return report, nil
}

func recallNotes(h *Host, root string, opts rt.Map[string, string], now float64) (MemoryPayload, error) {
	path, err := memoryPath(h, root)
	if err != nil {
		return MemoryPayload{}, err
	}
	v, err := projectRoot(h, root)
	if err != nil {
		return MemoryPayload{}, err
	}
	parts := rt.Split(rt.Replace(v, "\\", "/"), "/")
	name, ok := rt.Pop(&parts)
	if !ok {
		name = "repo"
	}
	var v2 string
	if name == "" {
		v2 = "repo"
	} else {
		v2 = name
	}
	v4 := []MemoryEntry{}
	v3, err := rt.ParseInt(optionValue(opts, "--budget-tokens"), int64(math.MaxInt64))
	if err != nil {
		v3 = 800
	}
	payload := MemoryPayload{Repo: v2, DB: path, Items: v4, BudgetTokens: v3}
	v5, err := h.Fs.Exists(path)
	if err != nil {
		return MemoryPayload{}, err
	}
	if !v5 {
		return payload, nil
	}
	approvals, err := trustedApprovals(h, root)
	if err != nil {
		return MemoryPayload{}, err
	}
	readonly := opts.Has("--no-touch")
	db, err := openDB(path, readonly)
	if err != nil {
		return MemoryPayload{}, err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA cache_size=-8000"); err != nil {
		return MemoryPayload{}, err
	}
	if readonly {
		if err := execute(db, "PRAGMA query_only=ON"); err != nil {
			return MemoryPayload{}, err
		}
	} else if err := initSchema(db); err != nil {
		return MemoryPayload{}, err
	}
	rules := screenRules()
	var rows []MemoryRow
	v6, err := memoryCandidates(db, optionValue(opts, "--query"), optionValue(opts, "--kind"), now)
	if err != nil {
		return MemoryPayload{}, err
	}
	for _, candidate := range v6 {
		entry := candidate.Entry
		if !conventionAllowed(approvals, entry) {
			payload.PendingRules++
			continue
		}
		row := rt.Clone(candidate)
		row.IsFlagged = !(len(noteViolations(rules, []string{entry.Key, entry.Kind, entry.Content, strings.Join(entry.Tags, ","), entry.Source})) == 0)
		rows = append(rows, row)
	}
	limit, err := rt.ParseCount(optionValue(opts, "--limit"))
	if err != nil {
		limit = 40
	}
	ids := selectMemories(rows, now, limit, &payload)
	if !readonly {
		if err := touchMemories(db, ids, now); err != nil {
			return MemoryPayload{}, err
		}
	}
	return payload, nil
}

func runMemory(h *Host, action string, opts rt.Map[string, string]) (byte, error) {
	root, ok := opts.Get("--root")
	if !ok {
		root = "."
	}
	json := opts.Has("--json")
	now := float64(h.Clock.Wall().Ns) / 1000000000.0
	var status byte
	var result string
	switch action {
	case "put":
		v, err := putNote(h, root, opts, now)
		if err != nil {
			return 0, err
		}
		result = v
	case "recall":
		data, err := recallNotes(h, root, opts, now)
		if err != nil {
			return 0, err
		}
		fmtValue, ok2 := opts.Get("--format")
		if !ok2 {
			fmtValue = "xml"
		}
		switch fmtValue {
		case "xml":
			result = formatXML(data)
		case "yaml":
			result = formatYaml(data)
		default:
			v2, err := jsonx.Pretty(jsonx.Encode(data))
			if err != nil {
				v2 = jsonx.Encode(data)
			}
			result = v2
		}
	case "scan":
		v2, err := memoryPath(h, root)
		if err != nil {
			return 0, err
		}
		data2, err := scanNotes(h, v2)
		if err != nil {
			return 0, err
		}
		if !(len(data2.Flagged) == 0) {
			status = 1
		}
		if json {
			v3, err := jsonx.Pretty(jsonx.Encode(data2))
			if err != nil {
				v3 = jsonx.Encode(data2)
			}
			result = v3
		} else {
			var lines []string
			for _, finding := range data2.Flagged {
				labels := strings.Join(finding.Categories, ",")
				lines = append(lines, "flagged id="+strconv.FormatInt(finding.ID, 10)+" categories="+labels)
			}
			lines = append(lines, strconv.Itoa(len(data2.Flagged))+" flagged of "+strconv.Itoa(data2.Scanned))
			result = strings.Join(lines, "\n")
		}
	default:
		v3, err := rt.ParseInt(optionValue(opts, "--max-records"), int64(math.MaxInt64))
		if err != nil {
			v3 = 500
		}
		v4, err := memoryReport(h, action, root, v3, json)
		if err != nil {
			return 0, err
		}
		result = v4
	}
	if err := h.Stdio.Write([]byte(result + "\n")); err != nil {
		return 0, err
	}
	return status, nil
}

func memoryCLI(h *Host, args []string) byte {
	opts, err := parseMemoryArgs(args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2
	}
	v, err := runMemory(h, args[1], opts)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			h.Stdio.Eprintln("memory: " + failure.Message)
			v = 1
		case sys.IoError:
			h.Stdio.Eprintln("memory: cannot access " + failure.Path)
			v = 1
		case RejectedNote:
			labels := strings.Join(failure.Categories, ", ")
			h.Stdio.Eprintln("memory note rejected: transmissible-hack content (" + labels + ")")
			v = 3
		}
	}
	return v
}
