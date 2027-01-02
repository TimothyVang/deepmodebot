package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func httpArenaUpdate(h *Host, db int, id string, c HttpArenaCandidate) (err error) {
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	rec, err := httpArenaRead(db, id)
	if err != nil {
		return err
	}
	if rec.Status != "running" || c.Index >= len(rec.Candidates) || rec.Candidates[c.Index].Status != "running" {
		return DbError{Message: "arena candidate no longer running"}
	}
	rec.Candidates[c.Index] = rt.Clone(c)
	if err := httpArenaSave(h, db, rec); err != nil {
		return err
	}
	if err := execute(db, "COMMIT"); err != nil {
		return err
	}
	return nil
}

func httpArenaTurn(h *Host, db int, cfg StudioConfig, rec HttpArenaMatch, task HttpArenaTask, c *HttpArenaCandidate) error {
	opts := RunCliOpts{
		Prompt:      rec.Prompt,
		Harness:     c.Harness,
		Model:       c.Model,
		ForceGates:  task.Force,
		MaxAttempts: 1,
		Stream:      false,
		SandboxTier: "worktree",
	}
	if opts.Harness == "" {
		opts.Harness = cfg.DefaultHarness
	}
	plan := DryRun{
		RequestedHarness:   opts.Harness,
		Model:              opts.Model,
		Repo:               rec.RepoRoot,
		EffectiveExtraArgs: []string{},
		ForceGates:         task.Force,
		MaxAttempts:        1,
		SandboxTier:        "worktree",
		Route:              nil,
		Stream:             false,
		DryRun:             true,
		ThreadMode:         "create",
	}
	chooseHarness(&plan, cfg, detectHarnesses(h, cfg))
	if plan.SelectedHarness == nil {
		return DbError{Message: rt.Or(plan.HarnessError, "no harness selected")}
	}
	harness := *plan.SelectedHarness
	tValue := LiveThread{
		ID:        c.ThreadID,
		Assistant: "deepmode-arena",
		Harness:   harness,
		Model:     c.Model,
		Repo:      rec.RepoRoot,
		Dir:       c.Worktree,
		Base:      c.BaseCommit,
		Values:    "{\"messages\":[]}",
	}
	v, err := liveID(db)
	if err != nil {
		return err
	}
	r := rootRecord(h, tValue, v, rec.Prompt)
	start := h.Clock.Now()
	if err := claimThread(db, tValue, r); err != nil {
		return err
	}
	c.RunID = r.ID
	outcome, err := attempts(h, db, &tValue, &r, plan, cfg, rec.Prompt, opts, start+300000000000, false, false)
	if err != nil {
		switch failure := err.(type) {
		case DbError:
			outcome = Outcome{Error: failure.Message, Harness: harness}
		}
	}
	c.Answer = outcome.Answer
	c.Error = outcome.Error
	if outcome.Verified {
		r.Status = "success"
	} else {
		r.Status = "error"
	}
	r.Error = outcome.Error
	tValue.Values = liveValues(tValue.Values, rec.Prompt, c.Answer)
	r.Outputs = "{\"answer\":" + jsonx.Encode(c.Answer) + ",\"messages\":" + tValue.Values + "}"
	r.End = liveStamp(h)
	r.Latency = int64((h.Clock.Now() - start) / 1000000)
	// The detached checkout must stay at the shared base until merge.
	var v2 string
	if outcome.Verified {
		v2 = "idle"
	} else {
		v2 = "error"
	}
	if err := finishLive(db, tValue, r, v2, nil, outcome.Harness); err != nil {
		return err
	}
	v3, err := runVerdicts(db, r)
	if err != nil {
		return err
	}
	for _, raw := range v3 {
		verdict, err := jsonx.Parse(raw)
		if err != nil {
			continue
		}
		v4, _ := verdict.Get("ok")
		if rt.Or(v4.AsBool(), false) {
			c.GatesPassed++
		}
		c.Verdicts = append(c.Verdicts, verdict)
	}
	c.GatesTotal = len(c.Verdicts)
	v4, err := httpArenaPatch(h, c.Worktree, task.Base)
	if err != nil {
		return err
	}
	c.Diff = v4
	if !(rt.Trim(c.Diff) == "") {
		c.DiffLines = len(rt.Split(rt.Trim(c.Diff), "\n"))
	}
	ok := outcome.Verified
	if ok {
		v5, _ := httpArenaAccept(h, task, c.Worktree, c.Diff)
		ok = v5
	}
	c.AcceptancePassed = ok
	if !c.AcceptancePassed {
		if c.Error == "" {
			c.Error = "independent acceptance failed or candidate changed"
		}
		c.Status = "error"
	} else {
		c.Status = "success"
	}
	return nil
}

func httpArenaCandidate(h *Host, db int, cfg StudioConfig, rec HttpArenaMatch, task HttpArenaTask, c *HttpArenaCandidate) error {
	v, err := sandboxRepo(h, "", cfg.RepoRoot)
	if err != nil {
		return err
	}
	if rec.RepoRoot != v || task.Base == "" || httpArenaHead(h, rec.RepoRoot) != task.Base {
		return DbError{Message: "candidate is not isolated at the shared base"}
	}
	id, err := liveID(db)
	if err != nil {
		return err
	}
	box, err := createSandbox(h, rec.RepoRoot, "worktree", id)
	if err != nil {
		return err
	}
	c.ThreadID = id
	c.Worktree = box.RootPath
	c.BaseCommit = box.BaseCommit
	if c.Worktree == "" || c.Worktree == rec.RepoRoot || c.BaseCommit != task.Base || httpArenaHead(h, c.Worktree) != task.Base {
		return DbError{Message: "candidate is not isolated at the shared base"}
	}
	metadata := "{\"arena_match_id\":" + jsonx.Encode(rec.ID) + ",\"candidate_index\":" + strconv.Itoa(c.Index) + "}"
	if err := executeBound(db, "INSERT INTO threads(thread_id,assistant_id,harness,model,repo_root,worktree_path,base_commit,metadata_json,created_at,updated_at) VALUES (?1,'deepmode-arena',?2,?3,?4,?5,?6,?7,?8,?8)", []Param{ParamText{id}, ParamText{c.Harness}, ParamText{c.Model}, ParamText{rec.RepoRoot}, ParamText{c.Worktree}, ParamText{c.BaseCommit}, ParamText{metadata}, ParamText{liveStamp(h)}}); err != nil {
		return err
	}
	if err := httpArenaUpdate(h, db, rec.ID, *c); err != nil {
		return err
	}
	if err := httpArenaTurn(h, db, cfg, rec, task, c); err != nil {
		return err
	}
	return nil
}

func httpArenaScore(c HttpArenaCandidate) float64 {
	if c.AcceptancePassed && c.Status == "success" {
		return 1.0 / (1.0 + float64(c.DurationMs))
	}
	return 0.0
}

func httpArenaFinish(rec *HttpArenaMatch, stamp string) {
	var best float64
	rec.WinnerIndex = -1
	for i := range len(rec.Candidates) {
		if rec.Candidates[i].Status == "running" {
			rec.Candidates[i].Status = "error"
			rec.Candidates[i].Error = "candidate task failed"
		}
		score := httpArenaScore(rec.Candidates[i])
		rec.Candidates[i].Score = score
		if score > best {
			best = score
			rec.WinnerIndex = int32(i)
		}
	}
	if rec.WinnerIndex < 0 {
		rec.Status = "error"
	} else {
		rec.Status = "completed"
	}
	rec.FinishedAt = stamp
}

func httpArenaPool(h *Host, job HttpJob, task HttpArenaTask, count int) {
	var workers []*sys.Child
	next := 0
	for next < count || !(len(workers) == 0) {
		for next < count && len(workers) < 4 {
			spec := rt.Clone(task)
			spec.Index = new(next)
			next++
			sub := rt.Clone(job)
			sub.Args = jsonx.Encode(spec)
			child, err := httpStartJob(h, sub)
			if err != nil {
				continue
			}
			workers = append(workers, child)
		}
		i := 0
		for i < len(workers) {
			chunk := []byte(nil)
			var eof bool
			subject := rt.Try(workers[i].ReadStdoutWithin(&chunk, 10000000))
			if subject.Err == nil {
				eof = subject.Value == 0
			} else {
				errValue := subject.Err.(sys.IoError)
				eof = errValue.Kind != sys.TimedOut
			}
			if !eof {
				i++
				continue
			}
			child, ok := rt.SwapRemove(&workers, i)
			if !ok {
				break
			}
			child.Abort()
		}
	}
	rt.Each(workers, (*sys.Child).Abort)
}

func httpArenaWorker(h *Host, db int, job HttpJob) (_ string, err error) {
	task, err := jsonx.Decode[HttpArenaTask](job.Args)
	if err != nil {
		return "", DbError{Message: "invalid arena task"}
	}
	rec, err := httpArenaRead(db, task.ID)
	if err != nil {
		return "", err
	}
	if rec.Status != "running" {
		return "", DbError{Message: "arena match is no longer running"}
	}
	if task.Index != nil {
		if *task.Index >= len(rec.Candidates) {
			return "", DbError{Message: "invalid candidate index"}
		}
		c := rt.Clone(rec.Candidates[*task.Index])
		start := h.Clock.Now()
		if err := httpArenaCandidate(h, db, job.Cfg, rec, task, &c); err != nil {
			switch failure := err.(type) {
			case DbError:
				c.Status = "error"
				c.Error = failure.Message
				c.AcceptancePassed = false
			}
		}
		c.DurationMs = (h.Clock.Now() - start) / 1000000
		c.Score = httpArenaScore(c)
		if err := httpArenaUpdate(h, db, rec.ID, c); err != nil {
			return "", err
		}
	} else {
		err := func() (err error) {
			httpArenaPool(h, job, task, len(rec.Candidates))
			if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
				return err
			}
			defer func() {
				if err != nil {
					_ = execute(db, "ROLLBACK")
				}
			}()
			finalRecord, err := httpArenaRead(db, task.ID)
			if err != nil {
				return err
			}
			httpArenaFinish(&finalRecord, liveStamp(h))
			if err := httpArenaSave(h, db, finalRecord); err != nil {
				return err
			}
			if err := execute(db, "COMMIT"); err != nil {
				return err
			}
			return nil
		}()
		if err != nil {
			return "", err
		}
	}
	return "{}", nil
}
