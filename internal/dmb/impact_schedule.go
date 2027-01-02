package dmb

import (
	"encoding/hex"
	"math"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const impactScheduleUsage string = "impact-schedule <status|cancel> --id ID; impact-schedule <validate-limits|plan-jobs|claim> (JSON on stdin)"

func impactValidID(id string) bool {
	if id == "" || len(id) > 80 || id[0] < 97 || id[0] > 122 {
		return false
	}
	for i := range len(id) {
		b := id[i]
		if !(b >= 97 && b <= 122) && !(b >= 48 && b <= 57) && b != 45 {
			return false
		}
	}
	if ciIn([]string{"aux", "con", "nul", "prn"}, id) {
		return false
	}
	return !(len(id) == 4 && (strings.HasPrefix(id, "com") || strings.HasPrefix(id, "lpt")) && id[3] >= 49 && id[3] <= 57)
}

type ImpactTiming struct {
	Count    int
	Wall     int
	Interval int
	Delay    int
}

func impactLimit(limits jsonx.Value, field string, minimum int) (int, error) {
	value, _ := limits.Get(field)
	if evalInteger(value) {
		if found := value.AsInt(); found != nil && *found >= minimum {
			return *found, nil
		}
	}
	return 0, UsageError{Message: "invalid " + field}
}

func impactValidateLimits(limits jsonx.Value) (ImpactTiming, error) {
	count, err := impactLimit(limits, "count", 1)
	if err != nil {
		return ImpactTiming{}, err
	}
	wall, err := impactLimit(limits, "wall_seconds", 1)
	if err != nil {
		return ImpactTiming{}, err
	}
	if _, err := impactLimit(limits, "max_attempts", 1); err != nil {
		return ImpactTiming{}, err
	}
	if _, err := impactLimit(limits, "min_free_mib", 1); err != nil {
		return ImpactTiming{}, err
	}
	interval, err := impactLimit(limits, "interval", 0)
	if err != nil {
		return ImpactTiming{}, err
	}
	delay, err := impactLimit(limits, "delay", 0)
	if err != nil {
		return ImpactTiming{}, err
	}
	v, _ := limits.Get("budget")
	budget := rt.Or(v.AsFloat(), -1.0)
	if count > 100 || wall > 604800 || !rt.IsFinite(budget) || budget < 0.0 {
		return ImpactTiming{}, UsageError{Message: "require finite nonnegative budget, at most 100 runs and a seven-day deadline"}
	}
	// Compare by division so even a u64::MAX interval cannot wrap the last due time.
	if delay >= wall || count > 1 && interval > (wall-1-delay)/(count-1) {
		return ImpactTiming{}, UsageError{Message: "schedule cannot fit inside wall deadline"}
	}
	return ImpactTiming{Count: count, Wall: wall, Interval: interval, Delay: delay}, nil
}

func impactPlanJobs(timing ImpactTiming, id string, seed jsonx.Value, now int) (jsonx.Value, error) {
	if !impactValidID(id) || !impactValidID(id+"-job-"+strconv.Itoa(timing.Count)) {
		return jsonx.Value{}, UsageError{Message: "invalid schedule or job identifier"}
	}
	if !evalInteger(seed) {
		return jsonx.Value{}, UsageError{Message: "integer seed required within the supported 64-bit range"}
	}
	if now > math.MaxInt-timing.Wall {
		return jsonx.Value{}, UsageError{Message: "schedule deadline overflow"}
	}
	signed := rt.Or(seed.AsInt64(), 0)
	unsigned := rt.Or(seed.AsInt(), 0)
	var jobs []jsonx.Value
	for index := range timing.Count {
		var next jsonx.Value
		if signed < 0 {
			value := signed + int64(index)
			v, err := jsonx.Parse(strconv.FormatInt(value, 10))
			if err != nil {
				v = jsonx.Value{}
			}
			next = v
		} else {
			if unsigned > math.MaxInt-index {
				return jsonx.Value{}, UsageError{Message: "schedule seed overflow"}
			}
			next = cockpitNum(unsigned + index)
		}
		jobs = append(jobs, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id + "-job-" + strconv.Itoa(index+1))}, rt.Tuple2[string, jsonx.Value]{A: "due", B: cockpitNum(now + timing.Delay + index*timing.Interval)}, rt.Tuple2[string, jsonx.Value]{A: "seed", B: next}}))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "jobs", B: tourRows(jobs)}, rt.Tuple2[string, jsonx.Value]{A: "deadline", B: cockpitNum(now + timing.Wall)}}), nil
}

func impactJobIds(id string, plan jsonx.Value) ([]string, error) {
	v, _ := plan.Get("jobs")
	if !v.IsList() {
		return nil, UsageError{Message: "schedule plan has no jobs array"}
	}
	items := v.Items()
	var names []string
	for i := range len(items) {
		v2, _ := items[i].Get("id")
		found := v2.AsString()
		if found == nil {
			return nil, UsageError{Message: "schedule job has no ID"}
		}
		name := *found
		if name != id+"-job-"+strconv.Itoa(i+1) || !impactValidID(name) {
			return nil, UsageError{Message: "schedule plan has an invalid job ID"}
		}
		names = append(names, name)
	}
	return names, nil
}

func impactSchedulePlan(h *Host, root, id string) (string, []byte, error) {
	folder, err := impactEvidenceDirectory(h, root, ".scratch/impact/schedules/"+id)
	if err != nil {
		return "", nil, err
	}
	v, err := impactReadArtifact(h, folder, "plan.json")
	if err != nil {
		return "", nil, err
	}
	if v == nil {
		return "", nil, UsageError{Message: "missing schedule plan"}
	}
	data := *v
	return folder, data, nil
}

func impactScheduleJSON(data []byte) (jsonx.Value, error) {
	raw, err := rt.Text(data)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid UTF-8"}
	}
	subject := rt.Try(jsonx.Parse(raw))
	if subject.Err == nil {
		return subject.Value, nil
	}
	errValue := subject.Err.(jsonx.Bad)
	return jsonx.Value{}, UsageError{Message: guardJSONError(raw, errValue)}
}

// The final name is linked only after the entire marker has been written and closed.
// A competing claim fails without replacing the original evidence.
func impactPublishMarker(h *Host, folder, name string, value jsonx.Value, label string) error {
	var description string
	if label == "" {
		description = name
	} else {
		description = label
	}
	var body string
	if label == "" {
		body = orderedJSON(value)
	} else {
		body = prettyJSON(orderedJSON(value))
	}
	staged := nativeJoin(folder, ".schedule-"+strconv.FormatInt(h.Clock.Wall().Ns, 10)+"-"+strconv.Itoa(h.Clock.Now())+".tmp")
	target := nativeJoin(folder, name)
	fd, err := h.Fs.OpenMode(staged, sys.OpenCreateNew, 384)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "staging " + description + ": " + gateMapError(failure.Kind)}
	}
	defer func() {
		_ = h.Fs.Remove(staged)
	}()
	{
		err := func() (err error) {
			defer func() {
				_ = h.Fs.Close(fd)
			}()
			if err := h.Fs.WriteAll(fd, []byte(body+"\n")); err != nil {
				failure := err.(sys.IoError)
				return UsageError{Message: "publishing " + description + ": " + gateMapError(failure.Kind)}
			}
			return nil
		}()
		if err != nil {
			return err
		}
	}
	if err := h.Fs.Link(staged, target); err != nil {
		failure := err.(sys.IoError)
		if name == "claimed.json" && failure.Kind == sys.Exists {
			return UsageError{Message: "schedule already claimed"}
		}
		return UsageError{Message: "publishing " + description + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func impactScheduleTime(h *Host) (int, float64, error) {
	ns := h.Clock.Wall().Ns
	if ns < 0 {
		return 0, 0, UsageError{Message: "system clock precedes Unix epoch"}
	}
	return int(ns) / 1000000000, float64(ns) / 1000000000.0, nil
}

func impactClaim(h *Host, root string, packet jsonx.Value) error {
	id := boardDisplay(packet, "id", "")
	if !impactValidID(id) {
		return UsageError{Message: "invalid schedule ID"}
	}
	folder, data, err := impactSchedulePlan(h, root, id)
	if err != nil {
		return err
	}
	snapshotValue := hex.EncodeToString(rt.SHA256(data))
	if boardDisplay(packet, "snapshot", "") != snapshotValue {
		return UsageError{Message: "schedule plan changed before claim"}
	}
	plan, err := impactScheduleJSON(data)
	if err != nil {
		return err
	}
	v, _ := packet.Get("approval")
	found := v.AsString()
	if found == nil {
		return UsageError{Message: "missing schedule approval"}
	}
	approval := *found
	if boardDisplay(plan, "id", "") != id {
		return UsageError{Message: "approval is not bound to this schedule"}
	}
	v2, _ := plan.Get("request")
	mode := boardDisplay(v2, "mode", "")
	if mode == "campaign" {
		v3, _ := packet.Get("allow_model_runs")
		if !rt.Equal(v3.AsBool(), new(true)) {
			return UsageError{Message: "model schedule requires explicit --allow-model-runs"}
		}
	} else if mode != "controls" {
		return UsageError{Message: "invalid schedule mode"}
	}
	if _, err := impactJobIds(id, plan); err != nil {
		return err
	}
	subject := rt.Try(h.Fs.Lstat(nativeJoin(folder, "cancel")))
	if subject.Err == nil {
		return UsageError{Message: "schedule cancelled"}
	}
	errValue := subject.Err.(sys.IoError)
	if errValue.Kind != sys.NotFound {
		return UsageError{Message: "checking schedule cancellation: " + gateMapError(errValue.Kind)}
	}
	now, started, err := impactScheduleTime(h)
	if err != nil {
		return err
	}
	v3, _ := plan.Get("deadline")
	if now >= rt.Or(v3.AsInt(), 0) {
		return UsageError{Message: "wall deadline exceeded"}
	}
	if err := impactPublishMarker(h, folder, "claimed.json", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "approval", B: cockpitStr(approval)}, rt.Tuple2[string, jsonx.Value]{A: "snapshot", B: cockpitStr(snapshotValue)}, rt.Tuple2[string, jsonx.Value]{A: "started", B: dlReal(started)}}), ""); err != nil {
		return err
	}
	return nil
}

func impactScheduleState(h *Host, folder string) string {
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "completed.json", B: "completed"}, rt.Tuple2[string, string]{A: "stopped.json", B: "stopped"}, rt.Tuple2[string, string]{A: "cancel", B: "cancel_requested"}, rt.Tuple2[string, string]{A: "claimed.json", B: "claimed"}} {
		v, _ := h.Fs.Exists(nativeJoin(folder, item.A))
		if v {
			return item.B
		}
	}
	return "prepared"
}

func impactScheduleControl(h *Host, root string, action, id string) (jsonx.Value, error) {
	folder, data, err := impactSchedulePlan(h, root, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	plan, err := impactScheduleJSON(data)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := plan.Get("jobs")
	if !v.IsList() {
		return jsonx.Value{}, UsageError{Message: "schedule plan has no jobs array"}
	}
	if boardDisplay(plan, "id", "") != id {
		return jsonx.Value{}, UsageError{Message: "schedule plan ID does not match requested ID"}
	}
	jobs, err := impactJobIds(id, plan)
	if err != nil {
		return jsonx.Value{}, err
	}
	if action == "cancel" {
		state := impactScheduleState(h, folder)
		if state == "completed" || state == "stopped" {
			return jsonx.Value{}, UsageError{Message: "schedule already " + state}
		}
		_, requested, err := impactScheduleTime(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := impactPublishMarker(h, folder, "cancel", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "requested", B: dlReal(requested)}}), ""); err != nil {
			return jsonx.Value{}, err
		}
	}
	started := 0
	results := 0
	for _, job := range jobs {
		if fileExists(h, nativeJoin(folder, job+".started.json")) {
			started++
		}
		if fileExists(h, nativeJoin(folder, job+".result.json")) {
			results++
		}
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "state", B: cockpitStr(impactScheduleState(h, folder))}, rt.Tuple2[string, jsonx.Value]{A: "scheduled", B: cockpitNum(len(jobs))}, rt.Tuple2[string, jsonx.Value]{A: "started", B: cockpitNum(started)}, rt.Tuple2[string, jsonx.Value]{A: "results", B: cockpitNum(results)}}), nil
}

func impactSchedule(h *Host, root string, args []string) (jsonx.Value, error) {
	if (len(args) == 1 || len(args) == 2) && ciIn([]string{"-h", "--help"}, args[len(args)-1]) {
		return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "usage", B: cockpitStr(impactScheduleUsage)}}), nil
	}
	if len(args) == 1 && ciIn([]string{"claim", "validate-limits", "plan-jobs"}, args[0]) {
		packet, err := controlPacket(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		if args[0] == "claim" {
			if err := impactClaim(h, root, packet); err != nil {
				return jsonx.Value{}, err
			}
			return jsonx.Value{}, nil
		}
		if args[0] == "validate-limits" {
			if _, err := impactValidateLimits(packet); err != nil {
				return jsonx.Value{}, err
			}
			return jsonx.Value{}, nil
		}
		v, _ := packet.Get("limits")
		timing, err := impactValidateLimits(v)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, _ := packet.Get("id")
		found := v2.AsString()
		if found == nil {
			return jsonx.Value{}, UsageError{Message: "missing schedule ID"}
		}
		id := *found
		now, _, err := impactScheduleTime(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		v3, _ := packet.Get("seed")
		v4, err := impactPlanJobs(timing, id, v3, now)
		if err != nil {
			return jsonx.Value{}, err
		}
		return v4, nil
	}
	if len(args) != 3 {
		return jsonx.Value{}, UsageError{Message: "expected " + impactScheduleUsage}
	}
	if args[1] != "--id" || !ciIn([]string{"status", "cancel"}, args[0]) || !impactValidID(args[2]) {
		return jsonx.Value{}, UsageError{Message: "expected <status|cancel> --id ID with a portable schedule identifier"}
	}
	v5, err := impactScheduleControl(h, root, args[0], args[2])
	if err != nil {
		return jsonx.Value{}, err
	}
	return v5, nil
}
