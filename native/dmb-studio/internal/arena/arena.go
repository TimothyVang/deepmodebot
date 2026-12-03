package arena

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"deepmodebot/dmb-studio/internal/orchestrator"
	"deepmodebot/dmb-studio/internal/sandbox"
	"deepmodebot/dmb-studio/internal/store"
	"github.com/google/uuid"
)

// CandidateSpec selects one harness+model racer in a parallel Arena match.
type CandidateSpec struct {
	Label   string `json:"label,omitempty"`
	Harness string `json:"harness"`
	Model   string `json:"model,omitempty"`
}

// RunRequest launches 2+ candidates concurrently in isolated git worktrees.
type RunRequest struct {
	Prompt             string          `json:"prompt"`
	RepoRoot           string          `json:"repo_root,omitempty"`
	ForceCodeGates     bool            `json:"force_code_gates,omitempty"`
	DiscriminatingTest string          `json:"discriminating_test,omitempty"`
	TestCmd            string          `json:"test_cmd,omitempty"`
	Candidates         []CandidateSpec `json:"candidates"`
}

// DiscriminatingSummary records the result of running arena_discriminate.py across candidates.
type DiscriminatingSummary struct {
	Ran            bool            `json:"ran"`
	Valid          bool            `json:"valid"`
	BaseFailed     bool            `json:"base_failed"`
	PassedByLabel  map[string]bool `json:"passed_by_label,omitempty"`
	Error          string          `json:"error,omitempty"`
	RawOutput      string          `json:"raw_output,omitempty"`
}

// CandidateResult captures one racer's thread, diff, gate scores, and verdict.
type CandidateResult struct {
	Index                int                       `json:"index"`
	Label                string                    `json:"label"`
	Harness              string                    `json:"harness"`
	Model                string                    `json:"model,omitempty"`
	ThreadID             string                    `json:"thread_id"`
	RunID                string                    `json:"run_id,omitempty"`
	Worktree             string                    `json:"worktree,omitempty"`
	BaseCommit           string                    `json:"base_commit,omitempty"`
	Status               string                    `json:"status"` // "running" | "success" | "error"
	Answer               string                    `json:"answer,omitempty"`
	Error                string                    `json:"error,omitempty"`
	Diff                 string                    `json:"diff,omitempty"`
	DiffLines            int                       `json:"diff_lines"`
	GatesPassed          int                       `json:"gates_passed"`
	GatesTotal           int                       `json:"gates_total"`
	DiscriminatingPassed *bool                     `json:"discriminating_passed,omitempty"`
	Verdicts             []store.GateVerdictRecord `json:"verdicts,omitempty"`
	DurationMs           int64                     `json:"duration_ms"`
	Score                float64                   `json:"score"`
}

// MatchRecord stores a full parallel Arena competition.
type MatchRecord struct {
	ID             string                 `json:"id"`
	Prompt         string                 `json:"prompt"`
	RepoRoot       string                 `json:"repo_root"`
	Status         string                 `json:"status"` // "running" | "completed" | "merged"
	WinnerIndex    int                    `json:"winner_index"`
	MergedByIndex  *int                   `json:"merged_index,omitempty"`
	Discriminating *DiscriminatingSummary `json:"discriminating,omitempty"`
	Candidates     []CandidateResult      `json:"candidates"`
	CreatedAt      string                 `json:"created_at"`
	FinishedAt     string                 `json:"finished_at,omitempty"`
}

// Manager coordinates parallel multi-agent races and 1-click winner merges.
type Manager struct {
	Store        *store.Store
	Orchestrator *orchestrator.Engine
	Sandbox      *sandbox.Manager

	mu      sync.RWMutex
	matches map[string]*MatchRecord
}

func NewManager(st *store.Store, orch *orchestrator.Engine, sm *sandbox.Manager) *Manager {
	m := &Manager{
		Store:        st,
		Orchestrator: orch,
		Sandbox:      sm,
		matches:      make(map[string]*MatchRecord),
	}
	m.loadFromStore()
	return m
}

func cloneMatch(src *MatchRecord) *MatchRecord {
	if src == nil {
		return nil
	}
	cp := *src
	if src.MergedByIndex != nil {
		v := *src.MergedByIndex
		cp.MergedByIndex = &v
	}
	if src.Discriminating != nil {
		dcp := *src.Discriminating
		if len(src.Discriminating.PassedByLabel) > 0 {
			dcp.PassedByLabel = make(map[string]bool, len(src.Discriminating.PassedByLabel))
			for k, v := range src.Discriminating.PassedByLabel {
				dcp.PassedByLabel[k] = v
			}
		}
		cp.Discriminating = &dcp
	}
	if len(src.Candidates) > 0 {
		cp.Candidates = make([]CandidateResult, len(src.Candidates))
		for i, c := range src.Candidates {
			cc := c
			if c.DiscriminatingPassed != nil {
				dp := *c.DiscriminatingPassed
				cc.DiscriminatingPassed = &dp
			}
			if len(c.Verdicts) > 0 {
				cc.Verdicts = append([]store.GateVerdictRecord(nil), c.Verdicts...)
			}
			cp.Candidates[i] = cc
		}
	}
	return &cp
}

func (m *Manager) loadFromStore() {
	if m.Store == nil {
		return
	}
	// Load legacy single-key index if present, plus per-match keys
	if raw, ok, err := m.Store.GetStoreItem(context.Background(), "arena", "index"); err == nil && ok {
		var list []*MatchRecord
		if json.Unmarshal(raw, &list) == nil {
			for _, rec := range list {
				if rec != nil && rec.ID != "" {
					m.matches[rec.ID] = rec
				}
			}
		}
	}
	if rows, err := m.Store.ListStoreItems(context.Background(), "arena_match"); err == nil {
		for _, row := range rows {
			var rec MatchRecord
			if json.Unmarshal(row.Value, &rec) == nil && rec.ID != "" {
				m.matches[rec.ID] = &rec
			}
		}
	}
}

func (m *Manager) persistMatch(id string) {
	if m.Store == nil {
		return
	}
	m.mu.RLock()
	cp := cloneMatch(m.matches[id])
	m.mu.RUnlock()
	if cp == nil {
		return
	}
	if raw, err := json.Marshal(cp); err == nil {
		_ = m.Store.PutStoreItem(context.Background(), "arena_match", cp.ID, raw)
	}
}

func (m *Manager) List() []*MatchRecord {
	m.mu.RLock()
	out := make([]*MatchRecord, 0, len(m.matches))
	for _, rec := range m.matches {
		out = append(out, cloneMatch(rec))
	}
	m.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt > out[j].CreatedAt
	})
	return out
}

func (m *Manager) Get(id string) (*MatchRecord, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.matches[id]
	if !ok {
		return nil, false
	}
	return cloneMatch(rec), true
}

// StartMatch spawns all candidates concurrently in isolated git worktrees and grades them on completion.
func (m *Manager) StartMatch(ctx context.Context, req RunRequest) (*MatchRecord, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("prompt is required")
	}
	if len(req.Candidates) == 0 {
		return nil, fmt.Errorf("at least one candidate is required")
	}
	repoRoot := strings.TrimSpace(req.RepoRoot)
	if repoRoot == "" {
		repoRoot = m.Orchestrator.Cfg.RepoRoot
	}
	if strings.HasPrefix(repoRoot, "-") {
		return nil, fmt.Errorf("invalid repo_root")
	}
	match := &MatchRecord{
		ID:          uuid.NewString(),
		Prompt:      req.Prompt,
		RepoRoot:    repoRoot,
		Status:      "running",
		WinnerIndex: -1,
		Candidates:  make([]CandidateResult, len(req.Candidates)),
		CreatedAt:   store.NowISO(),
	}
	for i, c := range req.Candidates {
		lbl := c.Label
		if lbl == "" {
			lbl = c.Harness
			if c.Model != "" {
				lbl += " / " + c.Model
			}
		}
		match.Candidates[i] = CandidateResult{
			Index:   i,
			Label:   lbl,
			Harness: c.Harness,
			Model:   c.Model,
			Status:  "running",
		}
	}
	m.mu.Lock()
	m.matches[match.ID] = match
	snap := cloneMatch(match)
	m.mu.Unlock()
	m.persistMatch(match.ID)

	go m.executeMatch(context.Background(), match, req)
	return snap, nil
}

func (m *Manager) executeMatch(ctx context.Context, match *MatchRecord, req RunRequest) {
	var wg sync.WaitGroup
	for i, spec := range req.Candidates {
		wg.Add(1)
		go func(idx int, cs CandidateSpec) {
			defer wg.Done()
			start := time.Now()
			meta, _ := json.Marshal(map[string]any{"arena_match_id": match.ID, "candidate_index": idx})
			tier := "worktree"
			if match.RepoRoot == "" {
				tier = "none"
			}
			th, err := m.Orchestrator.CreateThread(ctx, "deepmode-arena", cs.Harness, cs.Model, match.RepoRoot, tier, meta)
			if err != nil {
				m.updateCandidate(match, idx, func(cr *CandidateResult) {
					cr.Status = "error"
					cr.Error = err.Error()
					cr.DurationMs = time.Since(start).Milliseconds()
				})
				return
			}
			m.updateCandidate(match, idx, func(cr *CandidateResult) {
				cr.ThreadID = th.ThreadID
				cr.Worktree = th.WorktreePath
				cr.BaseCommit = th.BaseCommit
			})

			run, runErr := m.Orchestrator.ExecuteRun(ctx, th.ThreadID, orchestrator.RunInput{
				Prompt:         req.Prompt,
				Harness:        cs.Harness,
				Model:          cs.Model,
				ForceCodeGates: req.ForceCodeGates,
			})
			allVerdicts, _ := m.Store.ListGateVerdicts(ctx, th.ThreadID, 50)
			runID := ""
			if run != nil {
				runID = run.ID
			}
			verdicts := LatestAttemptVerdicts(allVerdicts, runID)
			diff := m.Sandbox.Diff(ctx, th.WorktreePath, th.BaseCommit)
			passed := 0
			for _, v := range verdicts {
				if v.OK {
					passed++
				}
			}
			m.updateCandidate(match, idx, func(cr *CandidateResult) {
				cr.DurationMs = time.Since(start).Milliseconds()
				cr.Diff = diff
				if diff != "" {
					cr.DiffLines = len(strings.Split(strings.TrimSpace(diff), "\n"))
				}
				cr.Verdicts = verdicts
				cr.GatesTotal = len(verdicts)
				cr.GatesPassed = passed
				if run != nil {
					cr.RunID = run.ID
					var out struct {
						Answer string `json:"answer"`
					}
					_ = json.Unmarshal(run.Outputs, &out)
					cr.Answer = out.Answer
					cr.Status = run.Status
					cr.Error = run.Error
				}
				if runErr != nil {
					cr.Status = "error"
					cr.Error = runErr.Error()
				}
				cr.Score = scoreCandidate(cr)
			})
		}(i, spec)
	}
	wg.Wait()

	if strings.TrimSpace(req.DiscriminatingTest) != "" && match.RepoRoot != "" {
		m.runDiscriminatingGate(ctx, match, req)
	}

	m.mu.Lock()
	bestIdx := -1
	bestScore := -1.0
	for i := range match.Candidates {
		match.Candidates[i].Score = scoreCandidate(&match.Candidates[i])
		if match.Candidates[i].Score > bestScore {
			bestScore = match.Candidates[i].Score
			bestIdx = i
		}
	}
	match.WinnerIndex = bestIdx
	match.Status = "completed"
	match.FinishedAt = store.NowISO()
	m.mu.Unlock()
	m.persistMatch(match.ID)
}

// LatestAttemptVerdicts filters historical retry verdicts down to the final attempt for the given run.
func LatestAttemptVerdicts(verdicts []store.GateVerdictRecord, runID string) []store.GateVerdictRecord {
	if len(verdicts) == 0 {
		return nil
	}
	scoped := verdicts
	if runID != "" {
		var matched []store.GateVerdictRecord
		for _, v := range verdicts {
			if v.RunID == runID {
				matched = append(matched, v)
			}
		}
		if len(matched) > 0 {
			scoped = matched
		}
	}
	maxAttempt := -1
	for _, v := range scoped {
		if v.Attempt > maxAttempt {
			maxAttempt = v.Attempt
		}
	}
	var out []store.GateVerdictRecord
	for _, v := range scoped {
		if v.Attempt == maxAttempt {
			out = append(out, v)
		}
	}
	return out
}

func (m *Manager) findDiscriminateScript() string {
	var roots []string
	if m.Orchestrator != nil && m.Orchestrator.Cfg != nil {
		if m.Orchestrator.Cfg.DeepmodeRoot != "" {
			roots = append(roots, m.Orchestrator.Cfg.DeepmodeRoot)
		}
		if m.Orchestrator.Cfg.RepoRoot != "" {
			roots = append(roots, m.Orchestrator.Cfg.RepoRoot)
		}
	}
	if wd, err := os.Getwd(); err == nil {
		roots = append(roots, wd, filepath.Dir(wd), filepath.Dir(filepath.Dir(wd)))
	}
	for _, r := range roots {
		for _, rel := range []string{
			filepath.Join("plugins", "deepmodebot", "skills", "deepmodebot", "assets", "arena", "arena_discriminate.py"),
			filepath.Join("skills", "deepmodebot", "assets", "arena", "arena_discriminate.py"),
		} {
			p := filepath.Join(r, rel)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	return ""
}

func findArenaPython() string {
	candidates := []string{"python3", "python"}
	if runtime.GOOS == "windows" {
		candidates = []string{"python", "py", "python3"}
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

func (m *Manager) runDiscriminatingGate(ctx context.Context, match *MatchRecord, req RunRequest) {
	script := m.findDiscriminateScript()
	py := findArenaPython()
	if script == "" || py == "" {
		return
	}
	var dirs []string
	idxByDir := map[string]int{}
	baseCommit := ""
	m.mu.RLock()
	for i, c := range match.Candidates {
		if c.Status != "error" && c.Worktree != "" {
			dirs = append(dirs, c.Worktree)
			idxByDir[c.Worktree] = i
			if baseCommit == "" && c.BaseCommit != "" {
				baseCommit = c.BaseCommit
			}
		}
	}
	m.mu.RUnlock()
	if len(dirs) < 2 || baseCommit == "" {
		return
	}
	args := []string{"-B", script, "run", "--root", match.RepoRoot, "--base", baseCommit, "--candidates"}
	args = append(args, dirs...)
	args = append(args, "--test", req.DiscriminatingTest)
	if strings.TrimSpace(req.TestCmd) != "" {
		args = append(args, "--test-cmd", req.TestCmd)
	}
	args = append(args, "--json")
	runCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, py, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()

	summary := &DiscriminatingSummary{
		Ran:           true,
		PassedByLabel: map[string]bool{},
		RawOutput:     strings.TrimSpace(out.String()),
	}
	var parsed struct {
		OK         bool `json:"ok"`
		Base       struct {
			Passed bool `json:"passed"`
		} `json:"base"`
		Candidates []struct {
			Target string `json:"target"`
			Passed bool   `json:"passed"`
		} `json:"candidates"`
	}
	if jErr := json.Unmarshal(out.Bytes(), &parsed); jErr == nil {
		summary.Valid = parsed.OK
		summary.BaseFailed = !parsed.Base.Passed
		m.mu.Lock()
		for _, cRes := range parsed.Candidates {
			if idx, ok := idxByDir[cRes.Target]; ok {
				p := cRes.Passed
				match.Candidates[idx].DiscriminatingPassed = &p
				summary.PassedByLabel[match.Candidates[idx].Label] = p
			}
		}
		match.Discriminating = summary
		m.mu.Unlock()
		return
	}
	if err != nil {
		summary.Error = err.Error()
	}
	m.mu.Lock()
	match.Discriminating = summary
	m.mu.Unlock()
}

func (m *Manager) updateCandidate(match *MatchRecord, idx int, fn func(*CandidateResult)) {
	m.mu.Lock()
	fn(&match.Candidates[idx])
	m.mu.Unlock()
	m.persistMatch(match.ID)
}

func scoreCandidate(cr *CandidateResult) float64 {
	if cr.Status == "error" {
		return 0
	}
	score := 50.0
	if cr.GatesTotal > 0 {
		score += 40.0 * (float64(cr.GatesPassed) / float64(cr.GatesTotal))
	} else {
		score += 30.0
	}
	if cr.DiffLines > 0 {
		score += 5.0
	}
	if cr.DiscriminatingPassed != nil {
		if *cr.DiscriminatingPassed {
			score += 50.0
		} else {
			score -= 50.0
		}
	}
	// Mild speed tie-breaker (up to 5 points for faster runs under 60s)
	if cr.DurationMs > 0 && cr.DurationMs < 60_000 {
		score += 5.0 * (1.0 - float64(cr.DurationMs)/60_000.0)
	}
	return score
}

// MergeWinner applies the chosen candidate's verified patch cleanly onto match.RepoRoot (fail-closed via git apply --check).
func (m *Manager) MergeWinner(ctx context.Context, matchID string, candidateIndex int) (string, error) {
	match, ok := m.Get(matchID)
	if !ok {
		return "", fmt.Errorf("arena match %q not found", matchID)
	}
	if candidateIndex < 0 || candidateIndex >= len(match.Candidates) {
		return "", fmt.Errorf("invalid candidate index %d", candidateIndex)
	}
	cand := match.Candidates[candidateIndex]
	if match.RepoRoot == "" || strings.HasPrefix(match.RepoRoot, "-") {
		return "", fmt.Errorf("match has no valid target repo_root")
	}
	diff := cand.Diff
	if diff == "" && cand.Worktree != "" && cand.BaseCommit != "" {
		diff = m.Sandbox.Diff(ctx, cand.Worktree, cand.BaseCommit)
	}
	if strings.TrimSpace(diff) == "" {
		return "Candidate produced no file diff to merge.", nil
	}
	// Fail-closed dry-run check before applying!
	chk := exec.CommandContext(ctx, "git", "-C", match.RepoRoot, "apply", "--check", "-")
	chk.Stdin = strings.NewReader(diff)
	var chkErr bytes.Buffer
	chk.Stderr = &chkErr
	if err := chk.Run(); err != nil {
		return "", fmt.Errorf("git apply --check failed (refusing dirty merge): %s", strings.TrimSpace(chkErr.String()))
	}
	apply := exec.CommandContext(ctx, "git", "-C", match.RepoRoot, "apply", "-")
	apply.Stdin = strings.NewReader(diff)
	var applyErr bytes.Buffer
	apply.Stderr = &applyErr
	if err := apply.Run(); err != nil {
		return "", fmt.Errorf("git apply failed: %s", strings.TrimSpace(applyErr.String()))
	}
	m.mu.Lock()
	if live, exists := m.matches[matchID]; exists {
		idxCopy := candidateIndex
		live.MergedByIndex = &idxCopy
		live.Status = "merged"
	}
	m.mu.Unlock()
	m.persistMatch(matchID)
	return fmt.Sprintf("Merged candidate #%d (%s) into %s (%d diff lines)", candidateIndex, cand.Label, match.RepoRoot, cand.DiffLines), nil
}
