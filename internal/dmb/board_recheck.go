package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type BoardDeclaration struct {
	Command   string   `json:"command,required"`
	DependsOn []string `json:"depends_on"`
	Resources []string `json:"resources"`
	Effect    string   `json:"effect"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoardDeclaration) SetDefaults() {
	v.Effect = "exclusive"
}

type BoardOptions struct {
	Jobs           int
	Timeout        int
	IncludePending bool
	Stale          bool
	Declarations   []BoardDeclaration
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoardOptions) SetDefaults() {
	v.Jobs = 1
	v.Timeout = 1800
}

type BoardCache struct {
	Results   rt.Map[string, rt.Tuple2[int32, string]]
	Requested int
	Cached    bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BoardCache) SetDefaults() {
	v.Cached = true
}

func boardDeclarations(h *Host, path string) ([]BoardDeclaration, error) {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return nil, DbError{Message: "read execution plan: " + gateMapError(failure.Kind)}
		default:
			return nil, DbError{Message: "read execution plan: invalid UTF-8"}
		}
	}
	rows, err := jsonx.Decode[[]BoardDeclaration](text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, DbError{Message: "invalid execution plan: " + guardJSONError(text, bad)}
	}
	known := []string{"command", "effect", "resources", "depends_on"}
	v, err := jsonx.Parse(text)
	if err != nil {
		v = jsonx.Value{}
	}
	if v.IsList() {
		items := v.Items()
		for i := range len(items) {
			if value := items[i]; value.IsObject() {
				keys := value.Keys()
				for j := range len(keys) {
					key := keys[j]
					if !slices.Contains(known, key) {
						return nil, DbError{Message: "invalid execution plan: unknown field `" + key + "`"}
					}
				}
			}
		}
	}
	for _, row := range rows {
		if row.Effect != "exclusive" && row.Effect != "read-only" {
			return nil, DbError{Message: "invalid execution plan: unknown variant `" + row.Effect + "`"}
		}
	}
	return rows, nil
}

func boardOptionValue(h *Host, flag, value string, opts *BoardOptions) error {
	if flag == "--jobs" || flag == "--timeout" {
		var limit int
		if flag == "--jobs" {
			limit = 32
		} else {
			limit = 86400
		}
		n, _ := rt.ParseCount(value)
		if n == 0 || n > limit {
			return DbError{Message: flag + " must be 1..=" + strconv.Itoa(limit)}
		}
		if flag == "--jobs" {
			opts.Jobs = n
		} else {
			opts.Timeout = n
		}
	} else if flag == "--execution-plan" {
		if opts.Stale {
			return DbError{Message: "an explicit execution plan requires the full dependency set; omit --stale-only"}
		}
		v, err := boardDeclarations(h, value)
		if err != nil {
			return err
		}
		opts.Declarations = v
	}
	return nil
}

func boardOptions(h *Host, args []string) (BoardOptions, error) {
	opts := BoardOptions{
		IncludePending: slices.Contains(args, "--include-pending"),
		Stale:          slices.Contains(args, "--stale-only"),
		Jobs:           1,
		Timeout:        1800,
	}
	flags := []string{"--root", "--slug", "--session", "--jobs", "--timeout", "--execution-plan"}
	i := 1
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" || flag == "--stale-only" || flag == "--include-pending" {
			continue
		}
		if !slices.Contains(flags, flag) {
			return BoardOptions{}, DbError{Message: "unknown reverify-all option " + jsonx.Encode(flag)}
		}
		value, _ := rt.At(args, i)
		if strings.HasPrefix(value, "--") || value == "" {
			return BoardOptions{}, DbError{Message: flag + " requires a value"}
		}
		if err := boardOptionValue(h, flag, value, &opts); err != nil {
			return BoardOptions{}, err
		}
		i++
	}
	return opts, nil
}

type RecheckRow struct {
	Spec    BoardSpec
	Receipt string
	Invalid bool
}

func boardFailedBefore(db int, row BoardSpec, start float64) (bool, error) {
	sql := "SELECT 1 FROM events WHERE spec_id=?1 AND action='verify-fail' AND detail=?2 AND created_at<=?3 AND id=(SELECT MAX(id) FROM events WHERE spec_id=?1)"
	stmt, err := prepareBound(db, sql, []Param{ParamText{row.ID}, ParamText{row.GapTo100}, ParamReal{start}})
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, err
	}
	return v, nil
}

func boardScope(db int, state BoardState, opts BoardOptions, requested float64) ([]RecheckRow, error) {
	if opts.Stale || opts.IncludePending {
		if state.Paused {
			return nil, DbError{Message: "board paused; resume explicitly before recovering proofs"}
		}
		if !state.LockOK || !(len(state.TamperedIds) == 0) {
			return nil, DbError{Message: "spec lock or receipt mismatch; inspect the board before recovery"}
		}
	}
	var selected []RecheckRow
	for _, row := range state.Specs {
		if err := boardScopeRow(db, state, opts, requested, &selected, row); err != nil {
			return nil, err
		}
	}
	return selected, nil
}

func boardScopeRow(db int, state BoardState, opts BoardOptions, requested float64, selected *[]RecheckRow, row BoardSpec) error {
	err := func() (err error) {
		stmt, err := prepareBound(db, "SELECT proof_receipt,receipt_sha256 FROM specs WHERE id=?1", []Param{ParamText{row.ID}})
		if err != nil {
			return err
		}
		defer func() {
			SqliteFinalize(stmt)
		}()
		v, err := nextRow(db, stmt)
		if err != nil {
			return err
		}
		if !v {
			return DbError{Message: "spec changed during proof execution"}
		}
		receipt := columnText(stmt, 0)
		executable := row.Status == "open" && receipt == "" && (row.ProofKind == "cmd" || row.ProofKind == "test")
		pending := opts.IncludePending && executable && row.Rounds == 0
		retry := executable && row.Rounds > 0 && (strings.HasPrefix(row.GapTo100, "proof command failed (exit ") || strings.HasPrefix(row.GapTo100, "subcheck "))
		if opts.Stale {
			if !row.Stale && !pending {
				ok := retry
				if ok {
					v2, err := boardFailedBefore(db, row, requested)
					if err != nil {
						return err
					}
					ok = v2
				}
				if !ok {
					return nil
				}
			}
		} else if row.Status != "verified" && !(opts.IncludePending && (pending || retry)) {
			return nil
		}
		invalid := !pending && !retry && !boardReceiptMatches(state.Slug, row, receipt, columnText(stmt, 1))
		*selected = append(*selected, RecheckRow{Spec: row, Receipt: receipt, Invalid: invalid})
		return nil
	}()
	if err != nil {
		return err
	}
	return nil
}

func boardReplay(h *Host, root string, item RecheckRow, row BoardSpec, checks *[]BoardCheck, cache BoardCache) (BoardProof, error) {
	for i := range len(*checks) {
		(*checks)[i].Passed = false
	}
	if item.Invalid {
		return boardDemote(h, row, "receipt tampered; fresh verification required"), nil
	}
	var args []string
	if row.ProofKind == "artifact" || row.ProofKind == "critic" {
		doc, err := jsonx.Parse(item.Receipt)
		if err != nil {
			return BoardProof{}, DbError{Message: "invalid proof receipt"}
		}
		v, _ := doc.Get("artifact")
		target := rt.Or(v.AsString(), row.ProofCmd)
		v2, _ := doc.Get("artifact_sha256")
		hash := rt.Or(v2.AsString(), "")
		path, err := boardContained(h, root, target)
		if err != nil {
			return BoardProof{}, err
		}
		if !fileExists(h, path) || boardDigest(h, path) != hash {
			return boardDemote(h, row, "artifact changed; fresh critic approval required"), nil
		}
		if row.ProofKind == "critic" {
			args = append(args, "--artifact")
			args = append(args, target)
		}
		args = append(args, "--critic-verdict")
		v3, _ := doc.Get("critic_verdict")
		args = append(args, rt.Or(v3.AsString(), ""))
		args = append(args, "--critic-notes")
		v4, _ := doc.Get("critic_notes")
		args = append(args, rt.Or(v4.AsString(), ""))
	}
	v5, err := boardProveRow(h, root, row, args, checks, cache)
	if err != nil {
		return BoardProof{}, err
	}
	return v5, nil
}

func boardRecheck(h *Host, root string, args []string) (byte, string, error) {
	slug, err := boardTarget(h, root, args)
	if err != nil {
		return 0, "", err
	}
	opts, err := boardOptions(h, args)
	if err != nil {
		return 0, "", err
	}
	start := h.Clock.Now()
	requested := boardNow(h)
	var v int
	if opts.Stale {
		v = opts.Timeout
	} else {
		v = 0
	}
	fd, err := boardLock(h, root, v)
	if err != nil {
		return 0, "", err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	waited := (h.Clock.Now() - start) / 1000000
	state, err := boardEvaluate(h, root, slug, false)
	if err != nil {
		return 0, "", err
	}
	db, err := boardOpen(h, root, slug)
	if err != nil {
		return 0, "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	selected, err := boardScope(db, state, opts, requested)
	if err != nil {
		return 0, "", err
	}
	var consumers []BoardSpec
	for _, item := range selected {
		if !item.Invalid {
			consumers = append(consumers, item.Spec)
		}
	}
	cache, err := boardSchedule(h, root, consumers, opts, state.CurrentTreeSha)
	if err != nil {
		return 0, "", err
	}
	var results []string
	passed := true
	var seen *TestIntegrity
	if !(len(selected) == 0) || !opts.IncludePending && !opts.Stale {
		for _, item2 := range selected {
			row := item2.Spec
			row.VerifiedTreeSha = state.CurrentTreeSha
			checks, err := jsonx.Decode[[]BoardCheck](row.Subchecks.Encode())
			if err != nil {
				return 0, "", DbError{Message: "invalid subchecks"}
			}
			v2, err := boardReplay(h, root, item2, row, &checks, cache)
			if err != nil {
				return 0, "", err
			}
			proof, err := boardHold(h, root, slug, row, v2, &seen)
			if err != nil {
				return 0, "", err
			}
			if err := boardStoreProof(db, slug, row, checks, proof); err != nil {
				return 0, "", err
			}
			if !proof.Passed {
				passed = false
			}
			results = append(results, proof.Result)
		}
		if err := boardCheckTree(h, root, state.CurrentTreeSha, consumers); err != nil {
			return 0, "", err
		}
		if err := executeBound(db, "UPDATE boards SET updated_at=?1 WHERE slug=?2", []Param{ParamReal{boardNow(h)}, ParamText{slug}}); err != nil {
			return 0, "", err
		}
		v2, err := boardSync(h, root, slug)
		if err != nil {
			return 0, "", err
		}
		state = v2
	}
	passed = passed && state.Passed
	elapsed := (h.Clock.Now() - start) / 1000000
	value, err := boardJSON(state)
	if err != nil {
		return 0, "", err
	}
	count := cache.Results.Len()
	var code byte
	if passed {
		code = 0
	} else {
		code = 1
	}
	if slices.Contains(args, "--json") {
		stats := "{\"elapsed_ms\":" + strconv.Itoa(elapsed) + ",\"jobs\":" + strconv.Itoa(opts.Jobs) + ",\"requested_commands\":" + strconv.Itoa(cache.Requested) + ",\"stale_only\":" + strconv.FormatBool(opts.Stale) + ",\"unique_commands\":" + strconv.Itoa(count) + ",\"wait_ms\":" + strconv.Itoa(waited) + "}"
		return code, prettyJSON("{\"board\":" + orderedJSON(value) + ",\"execution\":" + stats + ",\"ok\":" + strconv.FormatBool(passed) + ",\"reverified\":[" + strings.Join(results, ",") + "]}"), nil
	}
	if !opts.Stale {
		return code, boardMarkdown(value), nil
	}
	line := slug + ": " + strconv.Itoa(state.VerifiedFresh) + "/" + strconv.Itoa(state.Total) + " fresh, " + strconv.Itoa(len(selected)) + " rechecked, " + strconv.Itoa(count) + " unique commands, " + strconv.Itoa(elapsed) + " ms"
	if !passed {
		line += ("\n" + boardGap(value))
	}
	return code, line, nil
}
