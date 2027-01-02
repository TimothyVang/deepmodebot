package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type CiStep struct {
	Name            string
	Run             string
	ContinueOnError bool
	AllowZeroTests  bool
}

type CiJob struct {
	ProofCommand   string
	Needs          []string
	Inputs         []string
	Steps          []CiStep
	TimeoutMinutes *int
	AllowSoftFail  bool
}

type CiWorkflow struct {
	Name          string
	Jobs          rt.Map[string, CiJob]
	AllowSoftFail bool
}

type CiOptions struct {
	Root                string
	Action              string
	Cached              bool
	AllowWorkflowChange bool
	Full                bool
	Rerun               bool
	JSON                bool
	Jobs                rt.Set[string]
	Parallelism         int
	MemoryMb            *int
	JobMemoryMb         int
	BuildWorktree       *string
	Load                []string
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *CiOptions) SetDefaults() {
	v.Root = "."
	v.Action = "run"
	v.Parallelism = math.MaxInt
	v.JobMemoryMb = 512
}

type CiResult struct {
	ID      string
	Status  string
	Seconds float64
	Hash    *string
	Tail    string
}

func ciLoadCache(h *Host, path string) rt.Map[string, string] {
	var out rt.Map[string, string]
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return out
	}
	if info.Kind != sys.KindFile {
		return out
	}
	v, _ := h.Fs.ReadText(path)
	for _, line := range rt.Split(v, "\n") {
		tokens := rt.SplitN(line, "=", 2)
		if len(tokens) == 2 {
			out.Insert(rt.Trim(tokens[0]), rt.Trim(tokens[1]))
		}
	}
	return out
}

func ciSaveCache(h *Host, path string, cache rt.Map[string, string]) {
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return
	}
	if cqSymlink(h, parent) || cqSymlink(h, path) {
		return
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return
	}
	keys := slices.Clone(cache.Keys())
	rt.Sort(keys)
	var raw strings.Builder
	for _, key := range keys {
		found := cache.Lookup(key)
		if found == nil {
			continue
		}
		value := *found
		raw.WriteString(key + "=" + value + "\n")
	}
	_ = h.Fs.WriteAtomic(path, []byte(raw.String()))
}

func ciJobDebug(job CiJob) string {
	var rows []string
	for _, step := range job.Steps {
		rows = append(rows, "Step { name: "+simDebug(step.Name)+", run: "+simDebug(step.Run)+", continue_on_error: "+strconv.FormatBool(step.ContinueOnError)+", allow_zero_tests: "+strconv.FormatBool(step.AllowZeroTests)+" }")
	}
	var timeout string
	if job.TimeoutMinutes != nil {
		timeout = ", timeout_minutes: " + strconv.Itoa(*job.TimeoutMinutes)
	} else {
		timeout = ""
	}
	return "Job { needs: " + simDebugList(job.Needs) + ", inputs: " + simDebugList(job.Inputs) + ", steps: [" + strings.Join(rows, ", ") + "], allow_soft_fail: " + strconv.FormatBool(job.AllowSoftFail) + timeout + " }"
}

func ciWorkflowDebug(wf CiWorkflow) string {
	ids := slices.Clone(wf.Jobs.Keys())
	rt.Sort(ids)
	var rows []string
	for _, id := range ids {
		found := wf.Jobs.Lookup(id)
		if found == nil {
			continue
		}
		job := *found
		rows = append(rows, simDebug(id)+": "+ciJobDebug(job))
	}
	return "Workflow { name: " + simDebug(wf.Name) + ", jobs: {" + strings.Join(rows, ", ") + "}, allow_soft_fail: " + strconv.FormatBool(wf.AllowSoftFail) + " }"
}
