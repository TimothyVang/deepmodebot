package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Every step sends the whole conversation again, so what a worker starts with is paid for at each one.
const workLean string = "--offline --no-title --auto-approve --wait-async --no-skills --no-rules --no-lsp --no-extensions --no-tools --tools"

const workPrompt string = "You are a careful software engineer who works alone in a Git worktree. Every step sends the whole conversation again: do several things in one step, read only the lines you need and keep the output of commands short."

const workReview string = "You review one change before it is merged without any person looking at it. Look for what is really wrong: wrong results, lost data, security holes, races, broken callers, weakened tests, and parts of the job that are missing. Check a suspicion in the code before you report it, several places in one step. Leave out style, taste and what might matter one day. Write one line per finding: path:line, what goes wrong, and when. Write nothing about what is right. End with a line that says only VERDICT: PASS or, if there is a finding, VERDICT: CHANGES"

// Makes omp sum up its conversation early.
const workSettings string = "compaction:\n  enabled: true\n  thresholdTokens: 60000\n"

// How a worker is started: any command, or omp with a model and nothing a job does not need.
type Worker struct {
	Name  string
	Model bool
}

// Text used so far. What was sent again counts each time.
type WorkUse struct {
	Tokens int
	Steps  int
}

// A path that the shell takes as it is.
func workQuoted(path string) string {
	if sys.Target() == sys.Windows {
		return "\"" + path + "\""
	}
	return "'" + rt.Replace(path, "'", "'\\''") + "'"
}

func workerModel(name string) (Worker, error) {
	good := !strings.HasPrefix(name, "-") && strings.Contains(name, "/")
	for i := range len(name) {
		c := name[i]
		plain := c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122
		// Besides letters and digits: / : . _ - @
		if !plain && c != 47 && c != 58 && c != 46 && c != 95 && c != 45 && c != 64 {
			good = false
		}
	}
	if !good {
		return Worker{}, UsageError{Message: name + " is not a PROVIDER/MODEL"}
	}
	return Worker{Name: name, Model: true}, nil
}

// From the option that names it, `--model` or `--agent`.
func workerGiven(flag, value string) (Worker, error) {
	if flag == "--model" {
		v, err := workerModel(value)
		if err != nil {
			return Worker{}, err
		}
		return v, nil
	}
	if rt.Trim(value) == "" {
		return Worker{}, UsageError{Message: "--agent needs a command"}
	}
	return Worker{Name: value, Model: false}, nil
}

// The command line. `sessions` is where omp writes down what this try uses.
func workerCommand(h *Host, worker Worker, review bool, logs, sessions string) (string, error) {
	if !worker.Model {
		return worker.Name, nil
	}
	if err := h.Fs.MakeDirAll(sessions); err != nil {
		return "", err
	}
	settings := nativeJoin(logs, "omp.yml")
	if err := h.Fs.WriteAtomic(settings, []byte(workSettings)); err != nil {
		return "", err
	}
	var tools string
	if review {
		tools = "read,grep"
	} else {
		tools = "read,bash,edit,write,grep"
	}
	var prompt string
	if review {
		prompt = workReview
	} else {
		prompt = workPrompt
	}
	return "omp -p " + workLean + " " + tools + " --model " + worker.Name + " --config " + workQuoted(settings) + " --session-dir " + workQuoted(sessions) + " --system-prompt \"" + prompt + "\"", nil
}

// The place of the worker for a job that failed this often. The first one is meant to be the
// cheapest. Those in `resting` could not work just now and are passed over, unless all rest.
func workerChoose(count, failed int, resting []int) int {
	var able []int
	for at := range count {
		if !slices.Contains(resting, at) {
			able = append(able, at)
		}
	}
	if len(able) == 0 {
		return 0
	}
	return able[min(failed, len(able)-1)]
}

func workUsedLine(line string) *int {
	if !strings.Contains(line, "\"usage\"") {
		return nil
	}
	entry, err := jsonx.Decode[jsonx.Value](line)
	if err != nil {
		return nil
	}
	v, ok := entry.Get("message")
	if !ok {
		return nil
	}
	spent, ok2 := v.Get("usage")
	if !ok2 {
		return nil
	}
	sum := 0
	for _, kind := range []string{"input", "cacheRead", "cacheWrite", "output"} {
		v2, _ := spent.Get(kind)
		sum += rt.Or(v2.AsInt(), 0)
	}
	return new(sum)
}

// How far one append-only session log was read, and what the complete lines up to there used.
type WorkTranscript struct {
	At    int
	Spent WorkUse
}

// What the sessions of one try have used. It reads only what was added since the last time.
type WorkMeter struct {
	Files rt.Map[string, WorkTranscript]
}

func workMeter() WorkMeter {
	return WorkMeter{Files: rt.Map[string, WorkTranscript]{}}
}

func workAdd(sum *WorkUse, more WorkUse) {
	sum.Tokens += more.Tokens
	sum.Steps += more.Steps
}

func workLines(bytesValue []byte) WorkUse {
	sum := WorkUse{Tokens: 0, Steps: 0}
	for _, line := range rt.Split(rt.Lossy(bytesValue), "\n") {
		if found := workUsedLine(line); found != nil {
			workAdd(&sum, WorkUse{Tokens: *found, Steps: 1})
		}
	}
	return sum
}

func workTranscript(h *Host, seen *WorkTranscript, path string) (WorkUse, error) {
	v, err := h.Fs.Stat(path)
	if err != nil {
		return WorkUse{}, err
	}
	size := v.Len
	if size < seen.At {
		*seen = WorkTranscript{At: 0, Spent: WorkUse{Tokens: 0, Steps: 0}}
	}
	if size == seen.At {
		return seen.Spent, nil
	}
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return WorkUse{}, err
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	added := []byte(nil)
	for seen.At+len(added) < size {
		v2, err := h.Fs.ReadAt(fd, seen.At+len(added), size-seen.At-len(added), &added)
		if err != nil {
			return WorkUse{}, err
		}
		if v2 == 0 {
			break
		}
	}
	// A writer can be halfway through a line, so only complete lines are kept.
	whole := len(added)
	for whole > 0 && added[whole-1] != 10 {
		whole--
	}
	workAdd(&seen.Spent, workLines(added[:whole]))
	seen.At += whole
	sum := seen.Spent
	workAdd(&sum, workLines(added[whole:len(added)]))
	return sum, nil
}

func workUsed(h *Host, meter *WorkMeter, sessions string) WorkUse {
	sum := WorkUse{Tokens: 0, Steps: 0}
	entries, err := h.Fs.List(sessions)
	if err != nil {
		return sum
	}
	for _, entry := range entries {
		path := nativeJoin(sessions, entry.Name)
		if entry.Kind == sys.KindDir {
			workAdd(&sum, workUsed(h, meter, path))
		} else if strings.HasSuffix(entry.Name, ".jsonl") {
			seen, ok := meter.Files.Get(path)
			if !ok {
				seen = WorkTranscript{At: 0, Spent: WorkUse{Tokens: 0, Steps: 0}}
			}
			v, err := workTranscript(h, &seen, path)
			if err != nil {
				v = seen.Spent
			}
			workAdd(&sum, v)
			meter.Files.Insert(path, seen)
		}
	}
	return sum
}
