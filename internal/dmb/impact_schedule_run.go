package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ScheduleWindow struct {
	Folder   string
	Deadline int
	Free     int
}

func scheduleFree(path string) (int, error) {
	if sys.Target() == sys.Windows {
		available := []int{0}
		if CiVolumesDiskFree(ciWide(path), &available, 0, 0) == 0 {
			return 0, UsageError{Message: "cannot inspect schedule volume"}
		}
		return available[0] / 1048576, nil
	}
	name, err := sys.CString(path)
	if err != nil {
		return 0, UsageError{Message: "invalid schedule directory"}
	}
	data := rt.Filled[int](32, 0)
	if CiVolumesStatvfs(name, &data) != 0 || data[1] == 0 {
		return 0, UsageError{Message: "cannot inspect schedule volume"}
	}
	// f_frsize and f_bavail (blocks available to this user). macOS packs 32-bit block counts.
	var blocks int
	if sys.Target() == sys.MacOS {
		blocks = data[3] % 4294967296
	} else {
		blocks = data[4]
	}
	if blocks > math.MaxInt/data[1] {
		return 0, UsageError{Message: "invalid schedule volume size"}
	}
	return blocks * data[1] / 1048576, nil
}

func scheduleWindow(h *Host, folder string, plan jsonx.Value) (ScheduleWindow, error) {
	end, err := impactLimit(plan, "deadline", 1)
	if err != nil {
		return ScheduleWindow{}, err
	}
	now := h.Clock.Wall().Ns
	if now < 0 || end > math.MaxInt/1000000000 || end*1000000000 <= int(now) {
		return ScheduleWindow{}, UsageError{Message: "wall deadline exceeded"}
	}
	remaining := end*1000000000 - int(now)
	if remaining > 604800000000000 {
		return ScheduleWindow{}, UsageError{Message: "schedule exceeds seven days"}
	}
	v2 := h.Clock.Now() + remaining
	v, err := impactLimit(plan, "min_free_mib", 1)
	if err != nil {
		return ScheduleWindow{}, err
	}
	return ScheduleWindow{Folder: folder, Deadline: v2, Free: v}, nil
}

func scheduleCheck(h *Host, window ScheduleWindow) error {
	if h.Clock.Now() >= window.Deadline {
		return UsageError{Message: "wall deadline exceeded"}
	}
	subject := rt.Try(h.Fs.Lstat(nativeJoin(window.Folder, "cancel")))
	if subject.Err != nil {
		errValue := subject.Err.(sys.IoError)

		if errValue.Kind != sys.NotFound {
			return UsageError{Message: "cannot check cancellation"}
		}
	} else {
		return UsageError{Message: "schedule cancelled"}
	}
	v, err := scheduleFree(window.Folder)
	if err != nil {
		return err
	}
	if v < window.Free {
		return UsageError{Message: "insufficient free storage"}
	}
	return nil
}

func scheduleMonitor(h *Host, child *sys.Child, window ScheduleWindow) error {
	for {
		if err := scheduleCheck(h, window); err != nil {
			return err
		}
		status, err := child.WaitWithin(200000000)
		if err != nil {
			return UsageError{Message: "cannot monitor experiment"}
		}
		if status != nil {
			break
		}
	}
	if err := scheduleCheck(h, window); err != nil {
		return err
	}
	return nil
}

func scheduleExecute(h *Host, root string, window ScheduleWindow, id, approval string, allow bool, job jsonx.Value) (jsonx.Value, error) {
	due, err := impactLimit(job, "due", 0)
	if err != nil {
		return jsonx.Value{}, err
	}
	name := boardDisplay(job, "id", "")
	for {
		if err := scheduleCheck(h, window); err != nil {
			return jsonx.Value{}, err
		}
		now, _, err := impactScheduleTime(h)
		if err != nil {
			return jsonx.Value{}, err
		}
		if now >= due {
			break
		}
		h.Clock.Sleep(time.Duration(200) * time.Millisecond)
	}
	_, started, err := impactScheduleTime(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := impactPublishMarker(h, window.Folder, name+".started.json", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "started", B: dlReal(started)}, rt.Tuple2[string, jsonx.Value]{A: "plan", B: cockpitStr(approval)}}), ""); err != nil {
		return jsonx.Value{}, err
	}
	exe, err := h.Process.SelfPath()
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot locate experiment worker"}
	}
	cmd := sys.NewCommand(exe)
	cmd.Cwd = root
	cmd.Args = []string{"verify-control", "impact-schedule-worker", "--root", root, id, name, approval}
	if allow {
		cmd.Args = append(cmd.Args, "--allow-model-runs")
	}
	options := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Discard, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "cannot start experiment"}
	}
	if result := rt.TryUnit(scheduleMonitor(h, child, window)); result.Err != nil {
		errValue := result.Err.(UsageError)
		child.Abort()
		return jsonx.Value{}, errValue
	}
	result2 := rt.Try(child.CloseExit())
	if result2.Err != nil {
		return jsonx.Value{}, UsageError{Message: "experiment failed; remaining dispatch stopped"}
	}
	if !result2.Value.Exited() {
		return jsonx.Value{}, UsageError{Message: "experiment failed; remaining dispatch stopped"}
	}
	if result2.Value.Number != 0 {
		return jsonx.Value{}, UsageError{Message: "experiment failed; remaining dispatch stopped"}
	}
	result3, err := scheduleResult(h, window.Folder, name+".result.json")
	if err != nil {
		return jsonx.Value{}, err
	}
	_, ended, err := impactScheduleTime(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "ended", B: dlReal(ended)}, rt.Tuple2[string, jsonx.Value]{A: "result_sha256", B: cockpitStr(reviewScoreDigest(result3))}}), nil
}

func scheduleLaunch(h *Host, root string, args []string) (jsonx.Value, error) {
	var rest []string
	for _, arg := range args {
		if arg == "--authorize" {
			return jsonx.Value{}, UsageError{Message: "unexpected --authorize"}
		}
		if arg != "--allow-model-runs" {
			rest = append(rest, arg)
		}
	}
	allow := slices.Contains(args, "--allow-model-runs")
	flags, err := impactStoreFlags("run", rest, []string{"id", "approve"}, []string{})
	if err != nil {
		return jsonx.Value{}, err
	}
	id, _ := flags.Get("id")
	if !impactValidID(id) {
		return jsonx.Value{}, UsageError{Message: "invalid schedule ID"}
	}
	folder, data, err := impactSchedulePlan(h, root, id)
	if err != nil {
		return jsonx.Value{}, err
	}
	plan, err := impactScheduleJSON(data)
	if err != nil {
		return jsonx.Value{}, err
	}
	approval, _ := flags.Get("approve")
	if boardDisplay(plan, "id", "") != id || reviewScoreDigest(plan) != approval {
		return jsonx.Value{}, UsageError{Message: "approval is not bound to this schedule"}
	}
	window, err := scheduleWindow(h, folder, plan)
	if err != nil {
		return jsonx.Value{}, err
	}
	if err := scheduleCheck(h, window); err != nil {
		return jsonx.Value{}, err
	}
	jobs := rulesRows(plan, "jobs")
	if len(jobs) == 0 || len(jobs) > 100 {
		return jsonx.Value{}, UsageError{Message: "invalid schedule size"}
	}
	if err := impactClaim(h, root, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "approval", B: cockpitStr(approval)}, rt.Tuple2[string, jsonx.Value]{A: "snapshot", B: cockpitStr(hex.EncodeToString(rt.SHA256(data)))}, rt.Tuple2[string, jsonx.Value]{A: "allow_model_runs", B: jsonx.Bool(allow)}})); err != nil {
		return jsonx.Value{}, err
	}
	var completed []jsonx.Value
	for _, job := range jobs {
		item, err := scheduleExecute(h, root, window, id, approval, allow, job)
		if err != nil {
			failure := err.(UsageError)
			stopped := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "reason", B: cockpitStr("ValueError")}, rt.Tuple2[string, jsonx.Value]{A: "completed", B: tourRows(completed)}})
			if err := impactPublishMarker(h, folder, "stopped.json", stopped, ""); err != nil {
				return jsonx.Value{}, err
			}
			return jsonx.Value{}, UsageError{Message: failure.Message}
		}
		completed = append(completed, item)
	}
	result := tourRows(completed)
	if err := impactPublishMarker(h, folder, "completed.json", result, ""); err != nil {
		return jsonx.Value{}, err
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "id", B: cockpitStr(id)}, rt.Tuple2[string, jsonx.Value]{A: "completed", B: result}}), nil
}
