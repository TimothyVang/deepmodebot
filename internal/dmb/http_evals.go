package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type EvalSpec struct {
	Name      string `json:"name"`
	DatasetID string `json:"dataset_id"`
	Harness   string `json:"harness"`
	Model     string `json:"model"`
}

type EvalCase struct {
	ID     string
	Inputs jsonx.Value
	Oracle EvalOracle
}

type EvalSummary struct {
	Total            int      `json:"total,required"`
	Finished         int      `json:"finished"`
	Scored           int      `json:"scored"`
	Unscored         int      `json:"unscored"`
	Passed           int      `json:"passed"`
	Errors           int      `json:"errors"`
	PassRate         *float64 `json:"pass_rate"`
	AvgMs            int      `json:"avg_ms"`
	FailureLatencyMs int      `json:"failure_latency_ms"`
	AvgFailureMs     int      `json:"avg_failure_ms"`
}

type Experiment struct {
	ID         string      `json:"id,required"`
	Name       string      `json:"name,required"`
	DatasetID  string      `json:"dataset_id,required"`
	Harness    string      `json:"harness,required"`
	Provider   string      `json:"provider"`
	Model      string      `json:"model,required"`
	Status     string      `json:"status"`
	Summary    EvalSummary `json:"summary,required"`
	CreatedAt  string      `json:"created_at,required"`
	FinishedAt string      `json:"finished_at"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *Experiment) SetDefaults() {
	v.Status = "running"
}

// Validate every oracle before creating an experiment or launching a harness.
func evalCases(db int, dataset string) ([]EvalCase, error) {
	row, err := prepareBound(db, "SELECT data_type FROM datasets WHERE id=?1", []Param{ParamText{dataset}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(row)
	}()
	v, err := nextRow(db, row)
	if err != nil {
		return nil, err
	}
	if !v {
		return nil, DbError{Message: "dataset \"" + dataset + "\" not found"}
	}
	kind := columnText(row, 0)
	stmt, err := prepareBound(db, "SELECT id,inputs_json,outputs_json FROM examples WHERE dataset_id=?1 ORDER BY created_at ASC", []Param{ParamText{dataset}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var cases []EvalCase
	for {
		v2, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v2 {
			break
		}
		oracle, err := evalOracle(kind, storeReadValue(stmt, 2))
		if err != nil {
			return nil, err
		}
		cases = append(cases, EvalCase{ID: columnText(stmt, 0), Inputs: storeReadValue(stmt, 1), Oracle: oracle})
	}
	if len(cases) == 0 {
		return nil, DbError{Message: "dataset \"" + dataset + "\" has no examples"}
	}
	return cases, nil
}

func evalSave(db int, exp Experiment) error {
	var summary string
	if exp.Status == "running" {
		summary = "{\"total\":" + strconv.Itoa(exp.Summary.Total) + ",\"finished\":0}"
	} else {
		summary = jsonx.Encode(exp.Summary)
	}
	sql := "INSERT INTO experiments(" + experimentColumns + ") VALUES (?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET status=excluded.status,summary_json=excluded.summary_json,finished_at=excluded.finished_at"
	if err := executeBound(db, sql, []Param{ParamText{exp.ID}, ParamText{exp.Name}, ParamText{exp.DatasetID}, ParamText{exp.Harness}, ParamText{exp.Provider}, ParamText{exp.Model}, ParamText{exp.Status}, ParamText{summary}, ParamText{exp.CreatedAt}, ParamText{exp.FinishedAt}}); err != nil {
		return err
	}
	return nil
}

func evalRecord(h *Host, db int, exp Experiment, example EvalCase, result ChildResult, start string, latency int) (_ bool, err error) {
	id, err := liveID(db)
	if err != nil {
		return false, err
	}
	session := "eval:" + exp.Name
	name := "eval-case-" + firstChars(example.ID, 6)
	end := traceIso(h.Clock.Wall())
	var status string
	if result.FailureKind == "" {
		status = "success"
	} else {
		status = "error"
	}
	tags := []string{"eval", exp.ID, exp.Harness}
	expected := orderedJSON(example.Oracle.Expected)
	outputs := "{\"answer\":" + jsonx.Encode(result.FinalText) + ",\"expected\":" + expected + ",\"example_id\":" + jsonx.Encode(example.ID) + "}"
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return false, err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	v2 := "INSERT OR IGNORE INTO sessions(id,name,created_at) VALUES (?,?,?)"
	v, err := liveID(db)
	if err != nil {
		return false, err
	}
	if err := executeBound(db, v2, []Param{ParamText{v}, ParamText{session}, ParamText{end}}); err != nil {
		return false, err
	}
	sql := "INSERT INTO runs(" + runColumns + ") VALUES (?1,?1,'','',?2,?3,'chain',?4,?5,?6,?7,'',?8,?9,?10,0,0,0,?11,?12,'{}',?13,?14)"
	if err := executeBound(db, sql, []Param{ParamText{id}, ParamText{session}, ParamText{name}, ParamText{status}, ParamText{exp.Harness}, ParamText{exp.Provider}, ParamText{exp.Model}, ParamText{start}, ParamText{end}, ParamInteger{int64(latency)}, ParamText{orderedJSON(example.Inputs)}, ParamText{outputs}, ParamText{jsonx.Encode(tags)}, ParamText{result.FailureKind}}); err != nil {
		return false, err
	}
	if err := indexRun(db, id); err != nil {
		return false, err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return false, err
	}
	passed := !(example.Oracle.Key == "") && result.FailureKind == "" && evalMatches(example.Oracle, result.FinalText)
	if !(example.Oracle.Key == "") {
		v8 := "INSERT INTO feedback(id,run_id,key,score,value_json,comment,source,created_at) VALUES (?,?,?,?,?,'','deepmode-eval',?)"
		v3, err := liveID(db)
		if err != nil {
			return false, err
		}
		v5 := ParamText{v3}
		v6 := ParamText{id}
		v7 := ParamText{example.Oracle.Key}
		var v4 float64
		if passed {
			v4 = 1.0
		} else {
			v4 = 0.0
		}
		if err := executeBound(db, v8, []Param{v5, v6, v7, ParamReal{v4}, ParamText{expected}, ParamText{traceIso(h.Clock.Wall())}}); err != nil {
			return false, err
		}
	}
	return passed, nil
}

func evalRunCase(h *Host, db int, cfg StudioConfig, exp Experiment, example EvalCase) ChildResult {
	v2, err := func() (ChildResult, error) {
		if exp.Harness == "direct" {
			prompt := ChatMessage{Role: "user", Content: evalPrompt(example.Inputs)}
			res, err := providerComplete(h, db, cfg, CompletionRequest{Model: exp.Model, Messages: []ChatMessage{prompt}})
			if err != nil {
				return ChildResult{}, err
			}
			return ChildResult{
				Harness:          "direct",
				Provider:         res.Provider,
				Model:            res.Model,
				FinalText:        res.Text,
				PromptTokens:     res.PromptTokens,
				CompletionTokens: res.CompletionTokens,
				TotalTokens:      res.TotalTokens,
			}, nil
		}
		v, err := runChild(h, ChildRequest{Harness: exp.Harness, Prompt: evalPrompt(example.Inputs), Model: exp.Model, WorkDir: "."})
		if err != nil {
			return ChildResult{}, err
		}
		return v, nil
	}()
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			var v3 string
			if failure.Message == "" {
				v3 = "provider error"
			} else {
				v3 = failure.Message
			}
			v2 = ChildResult{Harness: exp.Harness, FailureKind: v3}
		}
	}
	return v2
}

func evalFinish(h *Host, exp *Experiment, elapsed int) {
	if exp.Summary.Errors == 0 && exp.Summary.Finished == exp.Summary.Total {
		exp.Status = "completed"
	} else {
		exp.Status = "failed"
	}
	if exp.Summary.Scored > 0 {
		exp.Summary.PassRate = new(float64(exp.Summary.Passed) / float64(exp.Summary.Scored))
	}
	if exp.Summary.Errors > 0 {
		exp.Summary.AvgFailureMs = exp.Summary.FailureLatencyMs / exp.Summary.Errors
	}
	exp.Summary.AvgMs = elapsed / exp.Summary.Finished
	exp.FinishedAt = traceIso(h.Clock.Wall())
}

func evalRun(h *Host, db int, cfg StudioConfig, spec EvalSpec) (string, error) {
	cases, err := evalCases(db, spec.DatasetID)
	if err != nil {
		return "", err
	}
	plan := DryRun{
		Repo:               cfg.RepoRoot,
		Stream:             false,
		Route:              nil,
		Model:              spec.Model,
		RequestedHarness:   spec.Harness,
		ForceGates:         false,
		MaxAttempts:        1,
		SandboxTier:        "none",
		EffectiveExtraArgs: []string{},
		DryRun:             true,
		ThreadMode:         "create",
	}
	chooseHarness(&plan, cfg, detectHarnesses(h, cfg))
	if plan.SelectedHarness == nil {
		return "", DbError{Message: rt.Or(plan.HarnessError, "no installed harness")}
	}
	harness := *plan.SelectedHarness
	id, err := liveID(db)
	if err != nil {
		return "", err
	}
	var name string
	if spec.Name == "" {
		name = "eval-" + harness + "-" + id[:6]
	} else {
		name = spec.Name
	}
	exp := Experiment{
		ID:        id,
		Name:      name,
		DatasetID: spec.DatasetID,
		Harness:   harness,
		Model:     spec.Model,
		CreatedAt: traceIso(h.Clock.Wall()),
		Summary:   EvalSummary{Total: len(cases)},
		Status:    "running",
	}
	if err := evalSave(db, exp); err != nil {
		return "", err
	}
	elapsed := 0
	for _, example := range cases {
		start := traceIso(h.Clock.Wall())
		clock := h.Clock.Now()
		result := evalRunCase(h, db, cfg, exp, example)
		latency := (h.Clock.Now() - clock) / 1000000
		if !(result.Provider == "") {
			exp.Provider = result.Provider
		}
		if !(result.Model == "") {
			exp.Model = result.Model
		}
		if result.ExitCode != 0 && result.FailureKind == "" {
			result.FailureKind = "provider exit code " + strconv.Itoa(int(result.ExitCode))
		}
		passed, err := evalRecord(h, db, exp, example, result, start, latency)
		if err != nil {
			return "", err
		}
		failed := !(result.FailureKind == "")
		if !(example.Oracle.Key == "") {
			exp.Summary.Scored++
			if passed {
				exp.Summary.Passed++
			}
		} else {
			exp.Summary.Unscored++
		}
		if failed {
			exp.Summary.Errors++
			exp.Summary.FailureLatencyMs += latency
		}
		elapsed += latency
		exp.Summary.Finished++
	}
	evalFinish(h, &exp, elapsed)
	if err := evalSave(db, exp); err != nil {
		return "", err
	}
	return jsonx.Encode(exp), nil
}
