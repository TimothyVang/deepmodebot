package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type HttpDashboard struct {
	FailedRuns    int64 `json:"failed_runs"`
	PassedGates   int64 `json:"passed_gates"`
	TotalDatasets int64 `json:"total_datasets"`
	TotalGates    int64 `json:"total_gates"`
	TotalRuns     int64 `json:"total_runs"`
	TotalThreads  int64 `json:"total_threads"`
	TotalTokens   int64 `json:"total_tokens"`
}

// Studio tolerates older databases where one of the dashboard tables is
// missing. Query the counters for each table independently.
func httpDashboard(db int) HttpDashboard {
	v, _ := scalar(db, "SELECT COUNT(*) FROM threads")
	v2, _ := scalar(db, "SELECT COUNT(*) FROM datasets")
	stats := HttpDashboard{TotalThreads: v, TotalDatasets: v2}
	if result := rt.Try(prepare(db, "SELECT COUNT(*), COUNT(CASE WHEN status='error' THEN 1 END), COALESCE(SUM(total_tokens),0) FROM runs")); result.Err == nil {
		func() {
			defer func() {
				SqliteFinalize(result.Value)
			}()
			v3, _ := nextRow(db, result.Value)
			if v3 {
				stats.TotalRuns = SqliteNumber(result.Value, 0)
				stats.FailedRuns = SqliteNumber(result.Value, 1)
				stats.TotalTokens = SqliteNumber(result.Value, 2)
			}
		}()
	}
	if result2 := rt.Try(prepare(db, "SELECT COUNT(*), COUNT(CASE WHEN ok=1 THEN 1 END) FROM gate_verdicts")); result2.Err == nil {
		func() {
			defer func() {
				SqliteFinalize(result2.Value)
			}()
			v3, _ := nextRow(db, result2.Value)
			if v3 {
				stats.TotalGates = SqliteNumber(result2.Value, 0)
				stats.PassedGates = SqliteNumber(result2.Value, 1)
			}
		}()
	}
	return stats
}

type HttpStudioStats struct {
	BindAddr           string        `json:"bind_addr,required"`
	CaBundle           string        `json:"ca_bundle,required"`
	ConnectedProviders int           `json:"connected_providers,required"`
	DBPath             string        `json:"db_path,required"`
	OmpAgentDir        string        `json:"omp_agent_dir,required"`
	OmpDBConnected     bool          `json:"omp_db_connected,required"`
	Stats              HttpDashboard `json:"stats,required"`
	TotalProviders     int           `json:"total_providers,required"`
	UseSubscription    bool          `json:"use_subscription,required"`
}

func httpStatsPayload(h *Host, server StudioMcp, providers []ProviderSummary) string {
	cfg := server.Cfg
	omp := rt.Or(cfg.OmpAgentDir, "")
	count := 0
	for _, row := range providers {
		if row.Connected {
			count++
		}
	}
	var ca string
	if cfg.CaBundle == "" {
		ca = childCa(h)
	} else {
		ca = cfg.CaBundle
	}
	return jsonx.Encode(HttpStudioStats{
		BindAddr:           cfg.BindAddr,
		CaBundle:           ca,
		ConnectedProviders: count,
		DBPath:             cfg.DBPath,
		OmpAgentDir:        omp,
		OmpDBConnected:     !(omp == "") && fileExists(h, nativeJoin(omp, "agent.db")),
		Stats:              httpDashboard(server.DB),
		TotalProviders:     len(providers),
		UseSubscription:    cfg.UseSubscription,
	})
}

func httpCatalogLower(value string) string {
	var result strings.Builder
	for ch := range rt.Chars(value) {
		result.WriteRune(rune(rt.LowerChar(ch)))
		if ch == 0x130 {
			result.WriteRune(rune(uint32(0x307)))
		}
	}
	return result.String()
}

func httpProviderPayload(providers []ProviderSummary, query string) string {
	needle := httpCatalogLower(rt.Trim(query))
	var matchesValue []string
	for _, provider := range providers {
		if needle == "" || strings.Contains(httpCatalogLower(provider.ID), needle) || strings.Contains(httpCatalogLower(provider.Name), needle) {
			matchesValue = append(matchesValue, jsonx.Encode(provider))
		}
	}
	return "{\"providers\":[" + strings.Join(matchesValue, ",") + "],\"total\":" + strconv.Itoa(len(matchesValue)) + "}"
}

type HttpModel struct {
	Created int64  `json:"created,required"`
	ID      string `json:"id,required"`
	Object  string `json:"object"`
	OwnedBy string `json:"owned_by,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpModel) SetDefaults() {
	v.Object = "model"
}

func httpModelPayload(providers []ProviderSummary, now int64) string {
	var models []HttpModel
	for _, row := range providers {
		if !row.Connected {
			continue
		}
		if len(row.Models) == 0 && !(row.DefaultModel == "") {
			models = append(models, HttpModel{Created: now, ID: row.ID + "/" + row.DefaultModel, OwnedBy: row.ID, Object: "model"})
		}
		for _, name := range row.Models {
			models = append(models, HttpModel{Created: now, ID: row.ID + "/" + name, OwnedBy: row.ID, Object: "model"})
		}
	}
	return "{\"data\":" + jsonx.Encode(models) + `,"object":"list"}`
}

type HttpHarness struct {
	Allowed    bool   `json:"allowed,required"`
	Binary     string `json:"binary,omitempty"`
	ID         string `json:"id,required"`
	Installed  bool   `json:"installed,required"`
	Label      string `json:"label,required"`
	Mode       string `json:"mode,required"`
	SupportsFs bool   `json:"supports_fs"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpHarness) SetDefaults() {
	v.SupportsFs = true
}

func httpHarnessPayload(cfg StudioConfig, harnesses []Harness) string {
	var rows []HttpHarness
	for _, hValue := range harnesses {
		rows = append(rows, HttpHarness{
			ID:         hValue.ID,
			Label:      hValue.Label,
			Binary:     hValue.Binary,
			Mode:       hValue.Mode,
			Installed:  hValue.Installed,
			Allowed:    hValue.Allowed,
			SupportsFs: true,
		})
	}
	return "{\"allowed\":" + jsonx.Encode(cfg.AllowedHarnesses) + ",\"harnesses\":" + jsonx.Encode(rows) + ",\"priority\":" + jsonx.Encode(cfg.HarnessPriority) + "}"
}

func httpAssistantPayload(cfg StudioConfig, now string) string {
	stamp := jsonx.Encode(now)
	harness := jsonx.Encode(cfg.DefaultHarness)
	data := `[{"assistant_id":"deepmode-worker","config":{"configurable":{"default_harness":` + harness + "}},"
	data += ("\"created_at\":" + stamp + `,"graph_id":"deepmode-worker","metadata":{"self_hosted":true,"subscription_first":` + strconv.FormatBool(cfg.UseSubscription) + "},")
	data += (`"name":"Deepmode Worker (Guarded Multi-Harness)","updated_at":` + stamp + "}]")
	return data
}

func httpCatalog(h *Host, server StudioMcp, req HttpRequest) (*HttpResponse, error) {
	if req.Path == "/assistants" || req.Path == "/assistants/search" {
		return new(httpJSON(200, httpAssistantPayload(server.Cfg, liveStamp(h)))), nil
	}
	switch req.Path {
	case "/api/studio/stats", "/api/studio/providers", "/api/providers", "/api/studio/harnesses", "/api/harnesses", "/v1/models":
	default:
		return nil, nil
	}
	if req.Method != "GET" && req.Method != "HEAD" {
		return new(HttpResponse{Status: 405, ContentType: ""}), nil
	}
	var body string
	switch req.Path {
	case "/api/studio/stats":
		v, err := listProviders(h, server.Cfg, false)
		if err != nil {
			return nil, err
		}
		body = httpStatsPayload(h, server, v)
	case "/api/studio/providers", "/api/providers":
		connected, _ := req.Query.Get("connected")
		list, err := listProviders(h, server.Cfg, connected == "true" || connected == "1")
		if err != nil {
			return nil, err
		}
		v2, _ := req.Query.Get("q")
		body = httpProviderPayload(list, v2)
	case "/v1/models":
		v3, err := listProviders(h, server.Cfg, true)
		if err != nil {
			return nil, err
		}
		body = httpModelPayload(v3, h.Clock.Wall().Ns/1000000000)
	default:
		body = httpHarnessPayload(server.Cfg, detectHarnesses(h, server.Cfg))
	}
	return new(httpJSON(200, body)), nil
}
