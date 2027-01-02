package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type StudioPerf struct {
	ModelKey     string  `json:"model_key,required"`
	Samples      float64 `json:"samples,required"`
	OutputTokens float64 `json:"output_tokens,required"`
	GenMs        float64 `json:"gen_ms,required"`
	TokPerSec    float64 `json:"tok_per_sec,required"`
	AvgTtftMs    float64 `json:"avg_ttft_ms,required"`
}

type StudioQuotaWindow struct {
	Provider     string  `json:"provider,required"`
	Email        string  `json:"email,omitempty"`
	Label        string  `json:"label,required"`
	WindowLabel  string  `json:"window_label,omitempty"`
	UsedFraction float64 `json:"used_fraction,required"`
	Status       string  `json:"status,omitempty"`
	ResetsAt     string  `json:"resets_at,omitempty"`
	RecordedAt   string  `json:"recorded_at,omitempty"`
}

type StudioAnalytics struct {
	OmpDBConnected bool                `json:"omp_db_connected"`
	ModelPerf      []StudioPerf        `json:"model_perf"`
	QuotaWindows   []StudioQuotaWindow `json:"quota_windows"`
}

func analyticsStamp(value int64) string {
	var seconds int64
	if value > 1000000000000 {
		seconds = value / 1000
	} else {
		seconds = value
	}
	if seconds <= 0 || seconds > 9223372036 {
		return ""
	}
	return rt.FormatTime(rt.Timestamp{Ns: seconds * 1000000000})
}

func analyticsPerf(db int) ([]StudioPerf, error) {
	stmt, err := prepare(db, "SELECT model_key,samples,output_tokens,gen_ms,ttft_samples,ttft_ms FROM model_perf WHERE samples>0 ORDER BY output_tokens DESC LIMIT 40")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []StudioPerf
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		tokens := SqliteReal(stmt, 2)
		ms := SqliteReal(stmt, 3)
		first := SqliteReal(stmt, 4)
		v3 := columnText(stmt, 0)
		v4 := SqliteReal(stmt, 1)
		var v2 float64
		if ms > 0.0 {
			v2 = tokens / ms * 1000.0
		} else {
			v2 = 0.0
		}
		var v5 float64
		if first > 0.0 {
			v5 = SqliteReal(stmt, 5) / first
		} else {
			v5 = 0.0
		}
		rows = append(rows, StudioPerf{ModelKey: v3, Samples: v4, OutputTokens: tokens, GenMs: ms, TokPerSec: v2, AvgTtftMs: v5})
	}
	return rows, nil
}

func analyticsWindows(db int) ([]StudioQuotaWindow, error) {
	stmt, err := prepare(db, "SELECT provider,COALESCE(email,''),label,COALESCE(window_label,''),COALESCE(used_fraction,0),COALESCE(status,''),COALESCE(resets_at,0),recorded_at FROM usage_history WHERE id IN (SELECT MAX(id) FROM usage_history GROUP BY provider,account_key,limit_id) ORDER BY recorded_at DESC LIMIT 40")
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	var rows []StudioQuotaWindow
	for {
		v, err := nextRow(db, stmt)
		if err != nil {
			return nil, err
		}
		if !v {
			break
		}
		rows = append(rows, StudioQuotaWindow{
			Provider:     columnText(stmt, 0),
			Email:        columnText(stmt, 1),
			Label:        columnText(stmt, 2),
			WindowLabel:  columnText(stmt, 3),
			UsedFraction: SqliteReal(stmt, 4),
			Status:       columnText(stmt, 5),
			ResetsAt:     analyticsStamp(SqliteNumber(stmt, 6)),
			RecordedAt:   analyticsStamp(SqliteNumber(stmt, 7)),
		})
	}
	return rows, nil
}

func httpAnalytics(h *Host, cfg StudioConfig) StudioAnalytics {
	omp := rt.Or(cfg.OmpAgentDir, "")
	path := nativeJoin(omp, "agent.db")
	if omp == "" || !fileExists(h, path) {
		return StudioAnalytics{}
	}
	data := StudioAnalytics{OmpDBConnected: true}
	db, err := openDB(path, true)
	if err != nil {
		return data
	}
	defer func() {
		SqliteClose(db)
	}()
	// Older versions of agent.db can have just one of the two tables.
	v, _ := analyticsPerf(db)
	data.ModelPerf = v
	v2, _ := analyticsWindows(db)
	data.QuotaWindows = v2
	return data
}
