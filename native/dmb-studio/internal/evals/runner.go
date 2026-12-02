package evals

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"deepmodebot/dmb-studio/internal/harness"
	"deepmodebot/dmb-studio/internal/store"
	"github.com/google/uuid"
)

// RunSpec launches a local cross-harness evaluation experiment over a SQLite dataset.
type RunSpec struct {
	Name      string `json:"name"`
	DatasetID string `json:"dataset_id"`
	Harness   string `json:"harness"`
	Model     string `json:"model,omitempty"`
}

// Runner executes datasets locally using user subscriptions or direct omp providers.
type Runner struct {
	Store   *store.Store
	Harness *harness.Manager
}

func NewRunner(st *store.Store, hm *harness.Manager) *Runner {
	return &Runner{Store: st, Harness: hm}
}

func (r *Runner) RunDataset(ctx context.Context, spec RunSpec) (*store.ExperimentRecord, error) {
	examples, err := r.Store.ListExamples(ctx, spec.DatasetID)
	if err != nil {
		return nil, err
	}
	if len(examples) == 0 {
		return nil, fmt.Errorf("dataset %q has no examples", spec.DatasetID)
	}
	chosen, err := r.Harness.SelectHarness(ctx, spec.Harness)
	if err != nil {
		return nil, err
	}
	exp := &store.ExperimentRecord{
		ID:        uuid.NewString(),
		Name:      spec.Name,
		DatasetID: spec.DatasetID,
		Harness:   chosen,
		Model:     spec.Model,
		Status:    "running",
	}
	if exp.Name == "" {
		exp.Name = fmt.Sprintf("eval-%s-%s", chosen, exp.ID[:6])
	}
	_ = r.Store.SaveExperiment(ctx, exp)

	passed := 0
	total := len(examples)
	var totalMs int64

	for _, ex := range examples {
		var inMap map[string]any
		_ = json.Unmarshal(ex.Inputs, &inMap)
		prompt := extractPrompt(inMap)
		var outMap map[string]any
		_ = json.Unmarshal(ex.Outputs, &outMap)
		expected := extractExpected(outMap)

		runID := uuid.NewString()
		startISO := store.NowISO()
		res, runErr := r.Harness.Run(ctx, harness.RunRequest{
			Harness: chosen,
			Model:   spec.Model,
			Prompt:  prompt,
		})
		ans := ""
		errStr := ""
		status := "success"
		var durMs int64
		if res != nil {
			ans = res.FinalText
			durMs = res.DurationMs
			totalMs += durMs
			if res.Provider != "" {
				exp.Provider = res.Provider
			}
			if res.Model != "" {
				exp.Model = res.Model
			}
		}
		if runErr != nil {
			status = "error"
			errStr = runErr.Error()
		}
		outRaw, _ := json.Marshal(map[string]any{"answer": ans, "expected": expected})
		_ = r.Store.UpsertRun(ctx, &store.RunRecord{
			ID:          runID,
			TraceID:     runID,
			SessionName: "eval:" + exp.Name,
			Name:        fmt.Sprintf("eval-case-%s", ex.ID[:6]),
			RunType:     "chain",
			Status:      status,
			Harness:     chosen,
			Provider:    exp.Provider,
			Model:       exp.Model,
			StartTime:   startISO,
			EndTime:     store.NowISO(),
			LatencyMs:   durMs,
			Inputs:      ex.Inputs,
			Outputs:     outRaw,
			Tags:        []string{"eval", exp.ID, chosen},
			Error:       errStr,
		})

		score := 0.0
		if status == "success" && scoreAnswer(ans, expected) {
			score = 1.0
			passed++
		}
		_ = r.Store.CreateFeedback(ctx, &store.FeedbackRecord{
			RunID:   runID,
			Key:     "exact_or_contains",
			Score:   &score,
			Comment: fmt.Sprintf("expected=%q", expected),
			Source:  "deepmode-eval",
		})
	}

	avgMs := int64(0)
	if total > 0 {
		avgMs = totalMs / int64(total)
	}
	summary, _ := json.Marshal(map[string]any{
		"total":     total,
		"passed":    passed,
		"pass_rate": float64(passed) / float64(total),
		"avg_ms":    avgMs,
	})
	exp.Status = "completed"
	exp.Summary = summary
	exp.FinishedAt = store.NowISO()
	_ = r.Store.SaveExperiment(ctx, exp)
	return exp, nil
}

func extractPrompt(m map[string]any) string {
	for _, k := range []string{"prompt", "question", "input", "query", "text"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func extractExpected(m map[string]any) string {
	for _, k := range []string{"expected", "answer", "output", "contains", "target"} {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func scoreAnswer(answer, expected string) bool {
	if strings.TrimSpace(expected) == "" {
		return strings.TrimSpace(answer) != ""
	}
	return strings.Contains(strings.ToLower(answer), strings.ToLower(strings.TrimSpace(expected)))
}
