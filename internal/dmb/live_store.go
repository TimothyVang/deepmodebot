package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func liveID(db int) (string, error) {
	stmt, err := prepare(db, "SELECT lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)),2) || '-' || substr('89ab',(random() & 3)+1,1) || substr(hex(randomblob(2)),2) || '-' || hex(randomblob(6)))")
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return "", err
	}
	if !v {
		return "", DbError{Message: "cannot generate Studio id"}
	}
	return columnText(stmt, 0), nil
}

func liveStamp(h *Host) string {
	return rt.FormatTime(h.Clock.Wall())
}

type LiveThread struct {
	ID        string
	Assistant string
	Harness   string
	Model     string
	Repo      string
	Dir       string
	Base      string
	Session   string
	Values    string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LiveThread) SetDefaults() {
	v.Assistant = "deepmode-worker"
	v.Values = "{\"messages\":[]}"
}

func liveThread(h *Host, db int, plan DryRun, opts RunCliOpts, repo string) (LiveThread, error) {
	if plan.ThreadID != nil {
		var out LiveThread
		leave, err := func() (leave bool, err error) {
			stmt, err := prepareBound(db, "SELECT "+threadColumns+" FROM threads WHERE thread_id=?1", []Param{ParamText{*plan.ThreadID}})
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
			if !v {
				return false, DbError{Message: "thread \"" + *plan.ThreadID + "\" not found"}
			}
			out = LiveThread{
				ID:        *plan.ThreadID,
				Assistant: columnText(stmt, 1),
				Harness:   columnText(stmt, 3),
				Model:     columnText(stmt, 4),
				Repo:      columnText(stmt, 5),
				Dir:       columnText(stmt, 6),
				Base:      columnText(stmt, 7),
				Session:   columnText(stmt, 8),
				Values:    columnText(stmt, 10),
			}
			return true, nil
		}()
		if err != nil {
			return LiveThread{}, err
		}
		if leave {
			return out, nil
		}
	}
	if opts.ContinueLatest {
		return LiveThread{}, DbError{Message: "no prior thread found for " + repo + "; omit --continue to create one"}
	}
	id, err := liveID(db)
	if err != nil {
		return LiveThread{}, err
	}
	sb, err := createSandbox(h, repo, plan.SandboxTier, id)
	if err != nil {
		return LiveThread{}, err
	}
	stamp := liveStamp(h)
	tValue := LiveThread{
		ID:        id,
		Harness:   opts.Harness,
		Model:     opts.Model,
		Repo:      plan.Repo,
		Dir:       sb.RootPath,
		Base:      sb.BaseCommit,
		Assistant: "deepmode-worker",
		Values:    "{\"messages\":[]}",
	}
	if err := executeBound(db, `INSERT INTO threads(thread_id,harness,model,repo_root,worktree_path,base_commit,metadata_json,created_at,updated_at) VALUES (?1,?2,?3,?4,?5,?6,'{"source":"deepmode-cli"}',?7,?7)`, []Param{ParamText{tValue.ID}, ParamText{tValue.Harness}, ParamText{tValue.Model}, ParamText{tValue.Repo}, ParamText{tValue.Dir}, ParamText{tValue.Base}, ParamText{stamp}}); err != nil {
		return LiveThread{}, err
	}
	return tValue, nil
}

type LiveRun struct {
	ID           string
	Trace        string
	Parent       string
	Thread       string
	Name         string
	Kind         string
	Status       string
	Harness      string
	Provider     string
	Model        string
	Start        string
	End          string
	Latency      int64
	InputTokens  int64
	OutputTokens int64
	Tokens       int64
	Inputs       string
	Outputs      string
	Tags         string
	Error        string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *LiveRun) SetDefaults() {
	v.Kind = "chain"
	v.Status = "running"
	v.Outputs = "{}"
	v.Tags = "[]"
}

func indexRun(db int, id string) error {
	if err := executeBound(db, "INSERT INTO runs_fts(rowid,id,name,inputs_json,outputs_json,error,tags_json) SELECT rowid,id,name,inputs_json,outputs_json,error,tags_json FROM runs WHERE id=?1", []Param{ParamText{id}}); err != nil {
		return err
	}
	return nil
}

func insertLiveRun(db int, r LiveRun) (err error) {
	if err := execute(db, "SAVEPOINT insert_run"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK TO insert_run; RELEASE insert_run")
		}
	}()
	if err := executeBound(db, "INSERT INTO runs("+runColumns+") VALUES (?1,?2,?3,?4,'deepmode-studio',?5,?6,?7,?8,?9,?10,'',?11,?12,?13,?14,?15,?16,?17,?18,'{}',?19,?20)", []Param{ParamText{r.ID}, ParamText{r.Trace}, ParamText{r.Parent}, ParamText{r.Thread}, ParamText{r.Name}, ParamText{r.Kind}, ParamText{r.Status}, ParamText{r.Harness}, ParamText{r.Provider}, ParamText{r.Model}, ParamText{r.Start}, ParamText{r.End}, ParamInteger{r.Latency}, ParamInteger{r.InputTokens}, ParamInteger{r.OutputTokens}, ParamInteger{r.Tokens}, ParamText{r.Inputs}, ParamText{r.Outputs}, ParamText{r.Tags}, ParamText{r.Error}}); err != nil {
		return err
	}
	if err := indexRun(db, r.ID); err != nil {
		return err
	}
	if err := execute(db, "RELEASE insert_run"); err != nil {
		return err
	}
	return nil
}

func claimThread(db int, tValue LiveThread, r LiveRun) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if err := executeBound(db, "UPDATE threads SET status='busy',harness=?2,model=?3,updated_at=?4 WHERE thread_id=?1 AND status!='busy' AND values_json=?5", []Param{ParamText{tValue.ID}, ParamText{r.Harness}, ParamText{r.Model}, ParamText{r.Start}, ParamText{tValue.Values}}); err != nil {
		return err
	}
	if SqliteChanges(db) != 1 {
		return DbError{Message: "thread is busy or was changed by another run"}
	}
	v2 := "INSERT OR IGNORE INTO sessions(id,name,created_at) VALUES (?1,'deepmode-studio',?2)"
	v, err := liveID(db)
	if err != nil {
		return err
	}
	if err := executeBound(db, v2, []Param{ParamText{v}, ParamText{r.Start}}); err != nil {
		return err
	}
	if err := insertLiveRun(db, r); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func liveValues(raw string, prompt, answer string) string {
	var parts []string
	if result := rt.Try(jsonx.Parse(raw)); result.Err == nil {
		v, v2 := result.Value.Get("messages")
		if result2 := rt.TryOK(v, v2, rt.NotFound{}); result2.Err == nil && result2.Value.IsList() {
			items := result2.Value.Items()
			for i := range len(items) {
				parts = append(parts, orderedJSON(items[i]))
			}
		}
	}
	parts = append(parts, "{\"content\":"+jsonx.Encode(prompt)+`,"role":"user","type":"human"}`)
	parts = append(parts, "{\"content\":"+jsonx.Encode(answer)+`,"role":"assistant","type":"ai"}`)
	return "{\"messages\":[" + strings.Join(parts, ",") + "]}"
}

func insertCheckpoint(db int, tValue LiveThread, r LiveRun, commit, harness string) error {
	stmt, err := prepareBound(db, "SELECT checkpoint_id,turn_index FROM checkpoints WHERE thread_id=?1 ORDER BY turn_index DESC LIMIT 1", []Param{ParamText{tValue.ID}})
	if err != nil {
		return err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	parent := ""
	var turn int64 = 1
	v, err := nextRow(db, stmt)
	if err != nil {
		return err
	}
	if v {
		parent = columnText(stmt, 0)
		turn = SqliteNumber(stmt, 1) + 1
	}
	v3 := "INSERT INTO checkpoints(" + checkpointColumns + ") VALUES (?1,?2,?3,?4,?5,?6,?7,?8,?9,?10)"
	v2, err := liveID(db)
	if err != nil {
		return err
	}
	if err := executeBound(db, v3, []Param{ParamText{v2}, ParamText{tValue.ID}, ParamText{parent}, ParamInteger{turn}, ParamText{commit}, ParamText{harness}, ParamText{r.Model}, ParamText{tValue.Values}, ParamText{`{"run_id":"` + r.ID + "\"}"}, ParamText{r.End}}); err != nil {
		return err
	}
	return nil
}

func finishLive(db int, tValue LiveThread, r LiveRun, status string, commit *string, harness string) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	if err := executeBound(db, "UPDATE runs SET status=?2,provider=?3,model=?4,end_time=?5,latency_ms=?6,prompt_tokens=?7,completion_tokens=?8,total_tokens=?9,outputs_json=?10,error=?11 WHERE id=?1 AND status='running'", []Param{ParamText{r.ID}, ParamText{r.Status}, ParamText{r.Provider}, ParamText{r.Model}, ParamText{r.End}, ParamInteger{r.Latency}, ParamInteger{r.InputTokens}, ParamInteger{r.OutputTokens}, ParamInteger{r.Tokens}, ParamText{r.Outputs}, ParamText{r.Error}}); err != nil {
		return err
	}
	if SqliteChanges(db) != 1 {
		return DbError{Message: "run cancelled"}
	}
	if err := executeBound(db, "DELETE FROM runs_fts WHERE rowid=(SELECT rowid FROM runs WHERE id=?1)", []Param{ParamText{r.ID}}); err != nil {
		return err
	}
	if SqliteChanges(db) == 0 {
		if err := executeBound(db, "DELETE FROM runs_fts WHERE id=?1", []Param{ParamText{r.ID}}); err != nil {
			return err
		}
	}
	if err := indexRun(db, r.ID); err != nil {
		return err
	}
	if err := executeBound(db, "UPDATE threads SET status=?2,native_session_id=?3,values_json=?4,updated_at=?5 WHERE thread_id=?1 AND status='busy'", []Param{ParamText{tValue.ID}, ParamText{status}, ParamText{tValue.Session}, ParamText{tValue.Values}, ParamText{r.End}}); err != nil {
		return err
	}
	if SqliteChanges(db) != 1 {
		return DbError{Message: "thread is no longer busy"}
	}
	if commit != nil {
		if err := insertCheckpoint(db, tValue, r, *commit, harness); err != nil {
			return err
		}
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}
