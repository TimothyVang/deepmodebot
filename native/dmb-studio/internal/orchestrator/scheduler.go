package orchestrator

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"time"

	"deepmodebot/dmb-studio/internal/store"
)

// Scheduler ticks every 30s and runs enabled SQLite cron schedules with non-overlap locking.
type Scheduler struct {
	Engine *Engine
	mu     sync.Mutex
	active map[string]bool
	lastMin map[string]string // scheduleID -> "2006-01-02T15:04"
}

func NewScheduler(eng *Engine) *Scheduler {
	return &Scheduler{
		Engine:  eng,
		active:  make(map[string]bool),
		lastMin: make(map[string]string),
	}
}

// Start runs the background cron loop until ctx is canceled.
func (s *Scheduler) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.Tick(ctx, now.UTC())
			}
		}
	}()
}

// Tick evaluates all enabled schedules for the given minute and triggers due jobs without overlap.
func (s *Scheduler) Tick(ctx context.Context, now time.Time) int {
	list, err := s.Engine.Store.ListSchedules(ctx)
	if err != nil {
		return 0
	}
	minuteKey := now.Format("2006-01-02T15:04")
	launched := 0
	for _, sc := range list {
		if !sc.Enabled || !CronMatches(sc.CronExpr, now) {
			continue
		}
		s.mu.Lock()
		if s.active[sc.ID] || s.lastMin[sc.ID] == minuteKey {
			s.mu.Unlock()
			continue
		}
		s.active[sc.ID] = true
		s.lastMin[sc.ID] = minuteKey
		s.mu.Unlock()

		launched++
		go s.runSchedule(ctx, sc)
	}
	return launched
}

func (s *Scheduler) runSchedule(ctx context.Context, sc store.ScheduleRecord) {
	defer func() {
		s.mu.Lock()
		delete(s.active, sc.ID)
		s.mu.Unlock()
	}()
	var payload struct {
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
	}
	_ = json.Unmarshal(sc.Payload, &payload)
	if strings.TrimSpace(payload.Prompt) == "" {
		payload.Prompt = "Run scheduled Deepmode check: " + sc.Name
	}
	tid := sc.ThreadID
	if tid == "" {
		t, err := s.Engine.CreateThread(ctx, sc.AssistantID, sc.Harness, payload.Model, s.Engine.Cfg.RepoRoot, "none", json.RawMessage(`{"source":"cron"}`))
		if err != nil {
			return
		}
		tid = t.ThreadID
	}
	_, _ = s.Engine.ExecuteRun(ctx, tid, RunInput{
		Prompt:  payload.Prompt,
		Harness: sc.Harness,
		Model:   payload.Model,
	})
	sc.LastRunAt = store.NowISO()
	_ = s.Engine.Store.SaveSchedule(ctx, &sc)
}

// CronMatches checks a standard 5-field cron expression (min hour dom mon dow) against t.
func CronMatches(expr string, t time.Time) bool {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return false
	}
	return matchField(fields[0], t.Minute()) &&
		matchField(fields[1], t.Hour()) &&
		matchField(fields[2], t.Day()) &&
		matchField(fields[3], int(t.Month())) &&
		matchField(fields[4], int(t.Weekday()))
}

func matchField(field string, val int) bool {
	if field == "*" {
		return true
	}
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "*/") {
			step, err := strconv.Atoi(strings.TrimPrefix(part, "*/"))
			if err == nil && step > 0 && val%step == 0 {
				return true
			}
			continue
		}
		if strings.Contains(part, "-") {
			bounds := strings.SplitN(part, "-", 2)
			lo, err1 := strconv.Atoi(bounds[0])
			hi, err2 := strconv.Atoi(bounds[1])
			if err1 == nil && err2 == nil && val >= lo && val <= hi {
				return true
			}
			continue
		}
		if n, err := strconv.Atoi(part); err == nil && n == val {
			return true
		}
	}
	return false
}
