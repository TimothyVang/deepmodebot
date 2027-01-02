package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ImpactDashboard struct {
	Root  string
	Ids   []string
	Store *string
	Port  uint16
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *ImpactDashboard) SetDefaults() {
	v.Port = 8768
}

func impactDashboardOptions(root string, args []string) (ImpactDashboard, error) {
	cfg := ImpactDashboard{Root: root, Port: 8768}
	i := 1
	for i < len(args) {
		pair := rt.SplitN(args[i], "=", 2)
		flag := pair[0]
		i++
		var value string
		if len(pair) == 2 {
			value = pair[1]
		} else {
			if i == len(args) || strings.HasPrefix(args[i], "--") {
				return ImpactDashboard{}, UsageError{Message: "missing value for " + flag}
			}
			i++
			value = args[i-1]
		}
		switch flag {
		case "--id":
			if err := impactDashboardID(&cfg, value); err != nil {
				return ImpactDashboard{}, err
			}
			for len(pair) == 1 && i < len(args) && !strings.HasPrefix(args[i], "-") {
				if err := impactDashboardID(&cfg, args[i]); err != nil {
					return ImpactDashboard{}, err
				}
				i++
			}
		case "--store":
			cfg.Store = new(nativeJoin(root, value))
		case "--port":
			port, err := rt.ParseCount(value)
			if err != nil {
				port = 65536
			}
			if port > 65535 {
				return ImpactDashboard{}, UsageError{Message: "invalid dashboard port"}
			}
			cfg.Port = uint16(port)
		default:
			return ImpactDashboard{}, UsageError{Message: "unrecognized dashboard option " + flag}
		}
	}
	if len(cfg.Ids) == 0 {
		return ImpactDashboard{}, UsageError{Message: "provide at least one run ID"}
	}
	return cfg, nil
}

func impactDashboardID(cfg *ImpactDashboard, id string) error {
	if !impactValidID(id) {
		return UsageError{Message: "invalid impact run ID"}
	}
	if !slices.Contains(cfg.Ids, id) {
		cfg.Ids = append(cfg.Ids, id)
	}
	return nil
}

func impactPublicMetrics(row jsonx.Value, keys []string, omitMissing bool) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	for _, key := range keys {
		if omitMissing {
			v, v2 := row.Get(key)
			if rt.TryOK(v, v2, rt.NotFound{}).Err != nil {
				continue
			}
		}
		value, _ := row.Get(key)
		n := rt.Or(value.AsFloat(), -1.0)
		if n >= 0.0 && rt.IsFinite(n) {
			fields.Insert(key, value)
		} else {
			fields.Insert(key, jsonx.Value{})
		}
	}
	return rulesObj(fields)
}

func impactPublicComplete(row jsonx.Value) jsonx.Value {
	v, _ := row.Get("complete")
	return jsonx.Bool(rt.Equal(v.AsBool(), new(true)))
}

func impactPublicArm(arm jsonx.Value) jsonx.Value {
	fields := impactPublicMetrics(arm, []string{"assigned", "pass_rate", "first_run", "all_three", "timed", "worker_seconds", "p50_seconds", "p95_seconds", "accepted_per_worker_hour", "tool_calls", "helper_calls", "cost_estimate", "retried_tasks", "retries", "tool_denials", "tokens", "tokens_per_verified", "verification_seconds", "observed_cost", "observed_verification_seconds", "observed_tokens"}, false)
	v, _ := arm.Get("statuses")
	statuses := impactPublicMetrics(v, []string{"passed", "failed", "error", "blocked", "model_drift", "contaminated", "abandoned", "missing"}, true)
	effort, _ := arm.Get("effort")
	values := impactPublicMetrics(effort, []string{"recorded", "active_seconds", "review_seconds", "rework_seconds", "correction_turns", "interventions", "accepted_per_operator_hour", "corrections_per_verified"}, false)
	summary := tourPut(values, "complete", impactPublicComplete(effort))
	return tourPut(tourPut(fields, "statuses", statuses), "effort", summary)
}

func impactPublicReport(report jsonx.Value) jsonx.Value {
	mode := rt.Or(hookString(report, "mode"), "")
	if mode != "controls" && mode != "agent" {
		mode = "unknown"
	}
	arms, _ := report.Get("arms")
	v, _ := arms.Get("baseline")
	v3 := rt.Tuple2[string, jsonx.Value]{A: "baseline", B: impactPublicArm(v)}
	v2, _ := arms.Get("candidate")
	publicArms := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v3, rt.Tuple2[string, jsonx.Value]{A: "candidate", B: impactPublicArm(v2)}})
	metrics := impactPublicMetrics(report, []string{"assigned", "elapsed_seconds"}, false)
	fields := tourPut(tourPut(metrics, "mode", cockpitStr(mode)), "complete", impactPublicComplete(report))
	return tourPut(fields, "arms", publicArms)
}

func impactDashboardMissing(h *Host, root, id string) bool {
	folder := root
	for _, component := range []string{".scratch", "impact", id} {
		folder = nativeJoin(folder, component)
		info, err := h.Fs.Lstat(folder)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				return true
			}
			if _, ok := err.(sys.IoError); ok {
				return false
			}
		}
		if info.Kind != sys.KindDir {
			return false
		}
	}
	for _, file := range []string{"tasks.json", "plan.json", "digest.json"} {
		if result := rt.Try(h.Fs.Lstat(nativeJoin(folder, file))); result.Err != nil {
			if failure, ok := result.Err.(sys.IoError); ok && failure.Kind == sys.NotFound {
				return true
			}
		}
	}
	return false
}

func impactDashboardRow(h *Host, root, id string) jsonx.Value {
	report, err := impactOperator(h, root, []string{"report", "--id", id})
	if err != nil {
		missing := impactDashboardMissing(h, root, id)
		var status string
		if missing {
			status = "unavailable"
		} else {
			status = "invalid"
		}
		var message string
		if missing {
			message = "Run evidence is unavailable. Check the run ID and local files."
		} else {
			message = "Evidence could not be validated. Inspect the impact report locally."
		}
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(status)}, rt.Tuple2[string, jsonx.Value]{A: "message", B: cockpitStr(message)}})
	}
	var status string
	v, _ := report.Get("complete")
	if rt.Equal(v.AsBool(), new(true)) {
		status = "complete"
	} else {
		status = "partial"
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr(status)}, rt.Tuple2[string, jsonx.Value]{A: "report", B: impactPublicReport(report)}})
}

func impactDashboardFailures(h *Host, store *string) jsonx.Value {
	if store == nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("not_configured")}})
	}
	path := *store
	data, err := impactFailureInspect(h, path, nil)
	if err != nil {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "status", B: cockpitStr("unavailable")}})
	}
	summary, err := jsonx.Parse(data)
	if err != nil {
		summary = jsonx.Value{}
	}
	counts := impactPublicMetrics(summary, []string{"escaped_defects", "recurring", "counterexamples"}, false)
	return tourPut(counts, "status", cockpitStr("available"))
}

func impactDashboardSnapshot(h *Host, cfg ImpactDashboard) string {
	var rows []jsonx.Value
	for _, id := range cfg.Ids {
		rows = append(rows, impactDashboardRow(h, cfg.Root, id))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "updated_at", B: cockpitStr(installNowIso8601Ms(h))}, rt.Tuple2[string, jsonx.Value]{A: "runs", B: tourRows(rows)}, rt.Tuple2[string, jsonx.Value]{A: "failures", B: impactDashboardFailures(h, cfg.Store)}}).Encode()
}
