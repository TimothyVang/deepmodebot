package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var dagStates []string = []string{"open", "falsified", "sorry_stub", "proved_single", "proved_dual_verified", "kernel_verified"}

type DagNode struct {
	ID        string   `json:"id,required"`
	Statement string   `json:"statement,required"`
	DependsOn []string `json:"depends_on"`
	Status    string   `json:"status"`
	Auditors  []string `json:"auditors"`
	Receipt   string   `json:"receipt"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *DagNode) SetDefaults() {
	v.Status = "open"
}

type ClaimDag struct {
	Slug  string                  `json:"slug,required"`
	Goal  string                  `json:"goal,required"`
	Nodes rt.Map[string, DagNode] `json:"nodes,required"`
}

type DagSummary struct {
	Slug             string   `json:"slug,required"`
	Goal             string   `json:"goal,required"`
	TheoremProved    bool     `json:"theorem_proved,required"`
	NodeCount        int      `json:"node_count,required"`
	ReadyLeaves      []string `json:"ready_leaves"`
	SorryStubs       []string `json:"sorry_stubs"`
	PendingDualAudit []string `json:"pending_dual_audit"`
	Falsified        []string `json:"falsified"`
	Errors           []string `json:"errors"`
}

type DagArgs struct {
	Sub       string
	Flags     rt.Map[string, string]
	DependsOn *[]string
	Strict    bool
	JSON      bool
}

func dagAuditors(auditors []string) []string {
	var seen rt.Set[string]
	var out []string
	for _, raw := range auditors {
		name := rt.Trim(raw)
		key := rt.AsciiLower(name)
		if name == "" || seen.Has(key) {
			continue
		}
		seen.Insert(key)
		out = append(out, name)
	}
	return out
}

func dagProved(status string) bool {
	return status == "proved_dual_verified" || status == "kernel_verified"
}

// Keep the depth-first traversal off the call stack even for long chains of claims.
func dagCycles(nodes rt.Map[string, DagNode], names []string) []string {
	var seen rt.Set[string]
	var active rt.Set[string]
	var errorsValue []string
	for _, name := range names {
		if seen.Has(name) {
			continue
		}
		stack := []rt.Tuple2[string, int]{rt.Tuple2[string, int]{A: name, B: 0}}
		for !(len(stack) == 0) {
			pair, ok := rt.Pop(&stack)
			id, i := pair.A, pair.B
			if !ok {
				break
			}
			if i == 0 {
				seen.Insert(id)
				active.Insert(id)
			}
			found := nodes.Lookup(id)
			if found == nil {
				continue
			}
			node := *found
			if i >= len(node.DependsOn) {
				active.Remove(id)
				continue
			}
			dep := node.DependsOn[i]
			stack = append(stack, rt.Tuple2[string, int]{A: id, B: i + 1})
			if nodes.Lookup(dep) == nil {
				errorsValue = append(errorsValue, "node '"+id+"' depends on unknown node '"+dep+"'")
			} else if active.Has(dep) {
				errorsValue = append(errorsValue, "dependency cycle detected: '"+id+"' -> '"+dep+"'")
			} else if !seen.Has(dep) {
				stack = append(stack, rt.Tuple2[string, int]{A: dep, B: 0})
			}
		}
	}
	return errorsValue
}

func dagReady(dag ClaimDag, id string, info DagNode, claimed bool, out *DagSummary) bool {
	ready := true
	for _, dep := range info.DependsOn {
		found := dag.Nodes.Lookup(dep)
		if found == nil {
			ready = false
			continue
		}
		parent := *found
		if !dagProved(parent.Status) {
			ready = false
			if claimed {
				out.Errors = append(out.Errors, "node '"+id+"' cannot be marked '"+info.Status+"' while dependency '"+dep+"' is '"+parent.Status+"'")
			}
		}
	}
	return ready
}

func dagSummary(dag ClaimDag) DagSummary {
	names := slices.Clone(dag.Nodes.Keys())
	rt.Sort(names)
	out := DagSummary{
		Slug:          dag.Slug,
		Goal:          dag.Goal,
		NodeCount:     len(names),
		TheoremProved: !(len(names) == 0),
		Errors:        dagCycles(dag.Nodes, names),
	}
	for _, id := range names {
		found := dag.Nodes.Lookup(id)
		if found == nil {
			continue
		}
		info := *found
		status := info.Status
		if rt.Trim(id) == "" || rt.Trim(info.ID) == "" {
			out.Errors = append(out.Errors, "node id must be non-empty")
		}
		if !slices.Contains(dagStates, status) {
			out.Errors = append(out.Errors, "node '"+id+"' has invalid status "+simDebug(status))
		}
		claimed := dagProved(status) || status == "proved_single"
		if claimed && rt.Trim(info.Receipt) == "" {
			out.Errors = append(out.Errors, "node '"+id+"' status '"+status+"' requires a non-empty receipt")
		}
		if status == "proved_dual_verified" && len(dagAuditors(info.Auditors)) < 2 {
			out.Errors = append(out.Errors, "node '"+id+"' status 'proved_dual_verified' requires >=2 distinct auditors")
		}
		ready := dagReady(dag, id, info, claimed, &out)
		if !dagProved(status) {
			out.TheoremProved = false
		}
		switch status {
		case "falsified":
			out.Falsified = append(out.Falsified, id)
		case "sorry_stub":
			out.SorryStubs = append(out.SorryStubs, id)
		case "proved_single":
			out.PendingDualAudit = append(out.PendingDualAudit, id)
		default:
		}
		if ready && (status == "open" || status == "sorry_stub") {
			out.ReadyLeaves = append(out.ReadyLeaves, id)
		}
	}
	if !(len(out.Errors) == 0) {
		out.TheoremProved = false
	}
	return out
}

func dagRender(dag ClaimDag, summary DagSummary) string {
	var verdict string
	if summary.TheoremProved {
		verdict = "THEOREM_PROVED"
	} else {
		verdict = "IN_PROGRESS"
	}
	lines := []string{"# Proof & Invariant Claim-DAG Ledger (`" + dag.Slug + "`)", "", "- **Goal:** " + dag.Goal, "- **Overall Verdict:** `" + verdict + "`", "- **Tractable Ready Leaves (prove next):** `" + jsonx.Encode(summary.ReadyLeaves) + "`", "- **Awaiting 2nd Independent Audit (`Siege` dual-audit gate):** `" + jsonx.Encode(summary.PendingDualAudit) + "`", "- **Active `sorry` Stubs:** `" + jsonx.Encode(summary.SorryStubs) + "`", "- **Falsified / Counterexample Found:** `" + jsonx.Encode(summary.Falsified) + "`", "", "| Node | Status | Depends On | Auditors | Receipt | Statement |", "| :--- | :--- | :--- | :--- | :--- | :--- |"}
	names := slices.Clone(dag.Nodes.Keys())
	rt.Sort(names)
	for _, id := range names {
		found := dag.Nodes.Lookup(id)
		if found == nil {
			continue
		}
		node := *found
		var deps string
		if len(node.DependsOn) == 0 {
			deps = "-"
		} else {
			deps = strings.Join(node.DependsOn, ", ")
		}
		var namesText string
		if len(node.Auditors) == 0 {
			namesText = "-"
		} else {
			namesText = strings.Join(node.Auditors, ", ")
		}
		var receipt string
		if node.Receipt == "" {
			receipt = "-"
		} else {
			receipt = node.Receipt
		}
		lines = append(lines, "| `"+id+"` | `"+node.Status+"` | "+deps+" | "+namesText+" | `"+receipt+"` | "+node.Statement+" |")
	}
	return strings.Join(lines, "\n") + "\n"
}

func dagInit(slug, goal string, initial []DagNode) (ClaimDag, error) {
	var nodes rt.Map[string, DagNode]
	for _, raw := range initial {
		id := rt.Trim(raw.ID)
		if id == "" {
			return ClaimDag{}, DbError{Message: "node id must be non-empty"}
		}
		if !slices.Contains(dagStates, raw.Status) {
			return ClaimDag{}, DbError{Message: "invalid status " + simDebug(raw.Status)}
		}
		var statement string
		if rt.Trim(raw.Statement) == "" {
			statement = id
		} else {
			statement = raw.Statement
		}
		nodes.Insert(id, DagNode{
			ID:        id,
			Statement: statement,
			DependsOn: slices.Clone(raw.DependsOn),
			Status:    raw.Status,
			Auditors:  dagAuditors(raw.Auditors),
			Receipt:   rt.Trim(raw.Receipt),
		})
	}
	if nodes.Len() == 0 {
		nodes.Insert("root_goal", DagNode{ID: "root_goal", Statement: goal, Status: "open"})
	}
	return ClaimDag{Slug: slug, Goal: goal, Nodes: nodes}, nil
}

func dagUpdate(dag *ClaimDag, opts DagArgs, id, status string) error {
	statement, ok := opts.Flags.Get("--statement")
	if !ok {
		statement = id
	}
	entry, ok2 := dag.Nodes.GetClone(id)
	if !ok2 {
		entry = DagNode{ID: id, Statement: statement, Status: "open"}
	}
	if opts.Flags.Lookup("--statement") != nil && !(statement == "") {
		entry.Statement = statement
	}
	if opts.DependsOn != nil {
		entry.DependsOn = slices.Clone(*opts.DependsOn)
	}
	v, _ := opts.Flags.Get("--receipt")
	receipt := rt.Trim(v)
	if !(receipt == "") {
		entry.Receipt = receipt
	}
	v2, _ := opts.Flags.Get("--auditor")
	auditor := rt.Trim(v2)
	normalized := rt.AsciiLower(auditor)
	var found bool
	found2 := false
	for _, raw := range entry.Auditors {
		if rt.AsciiLower(rt.Trim(raw)) == normalized {
			found = true
			found2 = true
			break
		}
	}
	if !found2 {
		found = false
	}
	if !(auditor == "") && !found {
		entry.Auditors = append(entry.Auditors, auditor)
	}
	count := len(dagAuditors(entry.Auditors))
	if status == "proved_dual_verified" && count < 2 {
		return DbError{Message: "node '" + id + "' cannot be marked 'proved_dual_verified' with " + strconv.Itoa(count) + " distinct auditor(s); Siege dual-audit gate requires >=2 distinct independent auditors (or use 'kernel_verified' with Lean/TLC/Z3 receipt)"}
	}
	if (dagProved(status) || status == "proved_single") && rt.Trim(entry.Receipt) == "" {
		return DbError{Message: "node '" + id + "' status '" + status + "' requires a non-empty --receipt"}
	}
	entry.Status = status
	dag.Nodes.Insert(id, entry)
	return nil
}

func dagParse(args []string) (DagArgs, error) {
	sub, ok := rt.At(args, 0)
	if !ok {
		return DagArgs{}, DbError{Message: "usage: verify-proof dag <init|update|status> ..."}
	}
	allowed := []string{"--root", "--slug"}
	required := []string{"--root", "--slug"}
	missing := "dag status requires --root and --slug"
	switch sub {
	case "init":
		allowed = append(allowed, "--goal")
		allowed = append(allowed, "--nodes-json")
		required = append(required, "--goal")
		missing = "dag init requires --root, --slug, --goal"
	case "update":
		for _, key := range []string{"--node", "--status", "--statement", "--receipt", "--auditor"} {
			allowed = append(allowed, key)
		}
		required = append(required, "--node")
		required = append(required, "--status")
		missing = "dag update requires --root, --slug, --node, --status"
	case "status":
	default:
		return DagArgs{}, DbError{Message: "dag: unknown subcommand " + simDebug(sub)}
	}
	opts := DagArgs{Sub: sub, Flags: rt.Map[string, string]{}}
	i := 1
	for i < len(args) {
		key := args[i]
		i++
		if key == "--json" {
			opts.JSON = true
			continue
		}
		if key == "--strict" && sub == "status" {
			opts.Strict = true
			continue
		}
		if key == "--depends-on" && sub == "update" {
			var deps []string
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				deps = append(deps, args[i])
				i++
			}
			opts.DependsOn = new(deps)
			continue
		}
		if !slices.Contains(allowed, key) {
			return DagArgs{}, DbError{Message: "dag " + sub + ": unknown arg " + simDebug(key)}
		}
		value, ok2 := rt.At(args, i)
		if !ok2 {
			return DagArgs{}, DbError{Message: "missing value for " + key}
		}
		opts.Flags.Insert(key, value)
		i++
	}
	for _, key := range required {
		if opts.Flags.Lookup(key) == nil {
			return DagArgs{}, DbError{Message: missing}
		}
	}
	return opts, nil
}

func dagRead(h *Host, path string) (string, error) {
	v, err := h.Fs.ReadText(path)
	if err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			return "", DbError{Message: gateMapError(failure.Kind)}
		default:
			return "", DbError{Message: "stream did not contain valid UTF-8"}
		}
	}
	return v, nil
}

func dagInitial(h *Host, path string) ([]DagNode, error) {
	raw, err := dagRead(h, path)
	if err != nil {
		return nil, err
	}
	v, err := jsonx.Decode[[]DagNode](raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		return nil, DbError{Message: guardJSONError(raw, bad)}
	}
	return v, nil
}

func dagEncode(dag ClaimDag) string {
	names := slices.Clone(dag.Nodes.Keys())
	rt.Sort(names)
	var rows []string
	for _, name := range names {
		found := dag.Nodes.Lookup(name)
		if found == nil {
			continue
		}
		node := *found
		rows = append(rows, jsonx.Encode(name)+":"+jsonx.Encode(node))
	}
	payload := "{\"slug\":" + jsonx.Encode(dag.Slug) + ",\"goal\":" + jsonx.Encode(dag.Goal) + ",\"nodes\":{" + strings.Join(rows, ",") + "}}"
	return prettyJSON(payload) + "\n"
}

func dagRun(h *Host, opts DagArgs) (DagSummary, string, string, error) {
	var initial []DagNode
	v, v2 := opts.Flags.Get("--nodes-json")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		v3, err := dagInitial(h, result.Value)
		if err != nil {
			failure := err.(DbError)
			return DagSummary{}, "", "", DbError{Message: "failed to read nodes-json: " + failure.Message}
		}
		initial = v3
	}
	v3, _ := opts.Flags.Get("--node")
	id := rt.Trim(v3)
	status, _ := opts.Flags.Get("--status")
	if opts.Sub == "update" {
		if id == "" {
			return DagSummary{}, "", "", DbError{Message: "node_id must be non-empty"}
		}
		if !slices.Contains(dagStates, status) {
			return DagSummary{}, "", "", DbError{Message: "invalid status " + simDebug(status) + "; choose from " + simDebugList(dagStates)}
		}
	}
	v4, _ := opts.Flags.Get("--root")
	root, err := proofRoot(h, v4)
	if err != nil {
		return DagSummary{}, "", "", err
	}
	slug, _ := opts.Flags.Get("--slug")
	if !gapSlug(slug) {
		return DagSummary{}, "", "", DbError{Message: "invalid slug " + simDebug(slug) + ": use lowercase kebab-case"}
	}
	base, err := proofContained(h, nativeJoin(root, ".scratch/formal-verification"), root)
	if err != nil {
		return DagSummary{}, "", "", err
	}
	if err := h.Fs.MakeDirAll(base); err != nil {
		failure := err.(sys.IoError)
		return DagSummary{}, "", "", DbError{Message: gateMapError(failure.Kind)}
	}
	path := nativeJoin(base, slug+"-dag.json")
	ledger := nativeJoin(base, slug+"-ledger.md")
	var dag ClaimDag
	if opts.Sub == "init" {
		v5, _ := opts.Flags.Get("--goal")
		v6, err := dagInit(slug, v5, initial)
		if err != nil {
			return DagSummary{}, "", "", err
		}
		dag = v6
	} else {
		if !fileExists(h, path) {
			var reason string
			if opts.Sub == "status" {
				reason = "not found"
			} else {
				reason = "not initialized"
			}
			return DagSummary{}, "", "", DbError{Message: "claim DAG " + reason + ": " + path}
		}
		v5, err := proofContained(h, path, root)
		if err != nil {
			return DagSummary{}, "", "", err
		}
		raw, err := dagRead(h, v5)
		if err != nil {
			return DagSummary{}, "", "", err
		}
		v6, err := jsonx.Decode[ClaimDag](raw)
		if err != nil {
			bad := err.(jsonx.Bad)
			return DagSummary{}, "", "", DbError{Message: guardJSONError(raw, bad)}
		}
		dag = v6
	}
	if opts.Sub == "update" {
		if err := dagUpdate(&dag, opts, id, status); err != nil {
			return DagSummary{}, "", "", err
		}
	}
	summary := dagSummary(dag)
	if opts.Sub != "status" {
		if !(len(summary.Errors) == 0) {
			var what string
			if opts.Sub == "init" {
				what = "claim DAG"
			} else {
				what = "DAG update"
			}
			return DagSummary{}, "", "", DbError{Message: "invalid " + what + ": " + jsonx.Encode(summary.Errors)}
		}
		if err := proofWrite(h, path, root, dagEncode(dag)); err != nil {
			return DagSummary{}, "", "", err
		}
		if err := proofWrite(h, ledger, root, dagRender(dag, summary)); err != nil {
			return DagSummary{}, "", "", err
		}
	}
	return summary, path, ledger, nil
}

func dagOutput(opts DagArgs, summary DagSummary, path, ledger string) string {
	if opts.JSON {
		raw := jsonx.Encode(summary)
		if opts.Sub != "status" {
			fields := raw[:len(raw)-1]
			raw = fields + ",\"dag_path\":" + jsonx.Encode(path) + ",\"ledger_path\":" + jsonx.Encode(ledger) + "}"
		}
		v, err := jsonx.Parse(raw)
		if err != nil {
			v = jsonx.Value{}
		}
		return prettyJSON(orderedJSON(v))
	}
	ready := jsonx.Encode(summary.ReadyLeaves)
	switch opts.Sub {
	case "init":
		return "dag init: " + jsonx.Encode(ledger) + " (ready_leaves=" + ready + ")"
	case "update":
		return "dag update: proved=" + strconv.FormatBool(summary.TheoremProved) + " ready_leaves=" + ready
	default:
		return "dag status: proved=" + strconv.FormatBool(summary.TheoremProved) + " ready=" + ready
	}
}

func proofDagCLI(h *Host, args []string) (byte, error) {
	opts, err := dagParse(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	summary, path, ledger, err := dagRun(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("dag " + opts.Sub + ": " + failure.Message)
		return 2, nil
	}
	text := dagOutput(opts, summary, path, ledger)
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	if opts.Strict && !summary.TheoremProved {
		return 2, nil
	}
	return 0, nil
}
