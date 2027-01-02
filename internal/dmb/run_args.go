package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const maxPromptBytes int = 1048576

type RunCliOpts struct {
	Harness        string
	Model          string
	SandboxTier    string
	Repo           string
	Thread         string
	ContinueLatest bool
	Route          bool
	ForceGates     bool
	MaxAttempts    int32
	ExtraArgs      []string
	PromptFile     string
	Stream         bool
	AsJSON         bool
	DryRun         bool
	Prompt         string
	Help           bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RunCliOpts) SetDefaults() {
	v.Harness = "auto"
	v.Stream = true
}

func runHelp() string {
	return strings.Join([]string{"Usage: deepmode [run] [options] [--] <prompt>", "", "Run a guarded, durable Deepmode turn backed by dmb-studio + subscription harnesses.", "", "Options:", "--harness <id>        Harness: auto|agy|claude|codex|omp|direct (default: auto)", "--model <id>          Optional model override", "--sandbox <tier>      Sandbox: worktree|none|local|docker|ssh (default: config/worktree)", "--repo <dir>          Repository root directory (default: current directory)", "--thread <id|prefix>  Continue an existing durable thread by ID or unique prefix", "--continue, -c        Continue the most recent thread for this repository", "--route               Attach deterministic autoroute skill/signal context (0 LLM calls)", "--force-gates         Force code verification gates even when git diff is clean", "--max-attempts <N>    Max gate-retry attempts (1..=20)", "--extra-arg <arg>     Extra argument forwarded to harness (repeatable)", "--prompt-file <path>  Read prompt from file, or `-` for stdin", "--stream / --no-stream Stream live tool/gate updates to stderr (default: on)", "--json                Emit structured JSON summary to stdout", "--dry-run             Resolve plan, harness, sandbox, and route without running", "-h, --help            Show this help", ""}, "\n")
}

func readRunFile(h *Host, path string) ([]byte, error) {
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			var detail string
			if sys.Target() == sys.Windows {
				detail = "The system cannot find the file specified. (os error 2)"
			} else {
				detail = "No such file or directory (os error 2)"
			}
			return nil, UsageError{Message: "open file: " + detail}
		}
		if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.Denied {
			var detail string
			if sys.Target() == sys.Windows {
				detail = "Access is denied. (os error 5)"
			} else {
				detail = "Permission denied (os error 13)"
			}
			return nil, UsageError{Message: "open file: " + detail}
		}
		if _, ok := err.(sys.IoError); ok {
			return nil, UsageError{Message: "open file: cannot open " + path}
		}
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	info, err := h.Fs.StatFd(fd)
	if err != nil {
		return nil, UsageError{Message: "stat file: cannot inspect " + path}
	}
	if info.Kind != sys.KindFile {
		return nil, UsageError{Message: "target path is not a regular file"}
	}
	tooLarge := "file exceeds " + strconv.Itoa(maxPromptBytes) + " byte limit"
	if info.Len > maxPromptBytes {
		return nil, UsageError{Message: tooLarge}
	}
	bytesValue := make([]byte, 0, info.Len)
	for {
		n, err := h.Fs.ReadSomeMax(fd, &bytesValue, maxPromptBytes+1-len(bytesValue))
		if err != nil {
			return nil, UsageError{Message: "read file: cannot read " + path}
		}
		if len(bytesValue) > maxPromptBytes {
			return nil, UsageError{Message: tooLarge}
		}
		if n == 0 {
			break
		}
	}
	return bytesValue, nil
}

// Blood reports an invalid byte offset. Rust reports the start and length of
// the malformed sequence, distinguishing a truncated final scalar.
func promptUTF8Error(data []byte) string {
	i := 0
	for i < len(data) {
		width, err := rt.UTF8Step(data, i)
		if err != nil {
			break
		}
		i += width
	}
	if i == len(data) {
		return "invalid UTF-8"
	}
	b := data[i]
	var width int
	if b >= 194 && b <= 223 {
		width = 2
	} else if b >= 224 && b <= 239 {
		width = 3
	} else if b >= 240 && b <= 244 {
		width = 4
	} else {
		width = 1
	}
	n := 1
	for n < width {
		if i+n >= len(data) {
			return "incomplete utf-8 byte sequence from index " + strconv.Itoa(i)
		}
		next := data[i+n]
		if next < 128 || next > 191 {
			break
		}
		if n == 1 && (b == 224 && next < 160 || b == 237 && next >= 160 || b == 240 && next < 144 || b == 244 && next >= 144) {
			break
		}
		n++
	}
	return "invalid utf-8 sequence of " + strconv.Itoa(n) + " bytes from index " + strconv.Itoa(i)
}

func readPromptSource(h *Host, path string) (string, error) {
	var bytesValue []byte
	if path == "-" {
		v, err := h.Stdio.ReadAll(maxPromptBytes)
		if err != nil {
			if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.Invalid {
				return "", UsageError{Message: "stdin prompt exceeds " + strconv.Itoa(maxPromptBytes) + " byte limit"}
			}
			if _, ok := err.(sys.IoError); ok {
				return "", UsageError{Message: "read stdin prompt: input error"}
			}
		}
		bytesValue = v
	} else {
		v, err := readRunFile(h, path)
		if err != nil {
			return "", err
		}
		bytesValue = v
	}
	v2, err := rt.Text(bytesValue)
	if err != nil {
		var source string
		if path == "-" {
			source = "stdin prompt"
		} else {
			source = "prompt file"
		}
		return "", UsageError{Message: source + " is not valid UTF-8: " + promptUTF8Error(bytesValue)}
	}
	return v2, nil
}

func runAttempts(raw string) (int32, error) {
	n, err := rt.ParseInt(raw, int32(math.MaxInt32))
	if err != nil {
		return 0, UsageError{Message: "invalid --max-attempts value \"" + raw + "\" (expected 1..=20)"}
	}
	if n < 1 || n > 20 {
		return 0, UsageError{Message: "--max-attempts must be between 1 and 20 (got " + strconv.Itoa(int(n)) + ")"}
	}
	return n, nil
}

func validateRunOpts(opts RunCliOpts) error {
	harnesses := []string{"agy", "claude", "codex", "omp", "direct"}
	tiers := []string{"none", "worktree", "local", "docker", "ssh"}
	if opts.Harness != "auto" && !slices.Contains(harnesses, opts.Harness) {
		valid := strings.Join(harnesses, ", ")
		return UsageError{Message: "unsupported --harness \"" + opts.Harness + "\" (expected auto or one of: " + valid + ")"}
	}
	if !(opts.SandboxTier == "") && !slices.Contains(tiers, opts.SandboxTier) {
		valid := strings.Join(tiers, ", ")
		return UsageError{Message: "unsupported --sandbox \"" + opts.SandboxTier + "\" (expected one of: " + valid + ")"}
	}
	if !(opts.Thread == "") && opts.ContinueLatest {
		return UsageError{Message: "cannot combine --thread with --continue"}
	}
	return nil
}

func runValue(opts *RunCliOpts, canonical string, args []string, raw string, eq int, i *int) error {
	var value string
	if eq < len(raw) {
		value = raw[eq+1 : len(raw)]
	} else {
		if *i == len(args) {
			return UsageError{Message: "flag " + canonical + " requires a value"}
		}
		*i++
		value = args[*i-1]
	}
	switch canonical {
	case "--harness":
		opts.Harness = rt.AsciiLower(trimMemory(value, math.MaxInt))
	case "--sandbox":
		opts.SandboxTier = rt.AsciiLower(trimMemory(value, math.MaxInt))
	case "--model":
		opts.Model = value
	case "--repo":
		opts.Repo = value
	case "--thread":
		opts.Thread = value
	case "--prompt-file":
		opts.PromptFile = value
	case "--extra-arg":
		opts.ExtraArgs = append(opts.ExtraArgs, value)
	default:
		v, err := runAttempts(value)
		if err != nil {
			return err
		}
		opts.MaxAttempts = v
	}
	return nil
}

func parseRunArgs(h *Host, args []string) (RunCliOpts, error) {
	opts := RunCliOpts{Harness: "auto", Stream: true}
	var positional []string
	passthrough := false
	i := 0
	for i < len(args) {
		raw := args[i]
		i++
		if passthrough || !strings.HasPrefix(raw, "-") {
			positional = append(positional, raw)
			continue
		}
		if raw == "--" {
			passthrough = true
			continue
		}
		if raw == "--help" || raw == "-h" {
			opts.Help = true
			return opts, nil
		}
		eq, ok := rt.Find(raw, "=")
		if !ok {
			eq = len(raw)
		}
		flag := raw[:eq]
		var canonical string
		switch flag {
		case "-harness":
			canonical = "--harness"
		case "-model":
			canonical = "--model"
		case "-sandbox":
			canonical = "--sandbox"
		case "-repo", "--root":
			canonical = "--repo"
		default:
			canonical = flag
		}
		switch canonical {
		case "--continue", "-c":
			opts.ContinueLatest = true
		case "--route", "--no-route":
			opts.Route = canonical == "--route"
		case "--force-gates":
			opts.ForceGates = true
		case "--stream", "--no-stream":
			opts.Stream = canonical == "--stream"
		case "--json", "-json":
			opts.AsJSON = true
		case "--dry-run":
			opts.DryRun = true
		case "--harness", "--model", "--sandbox", "--repo", "--thread", "--prompt-file", "--extra-arg", "--max-attempts":
			if err := runValue(&opts, canonical, args, raw, eq, &i); err != nil {
				return RunCliOpts{}, err
			}
		default:
			return RunCliOpts{}, UsageError{Message: "unknown flag \"" + raw + "\""}
		}
	}
	if err := validateRunOpts(opts); err != nil {
		return RunCliOpts{}, err
	}
	prompt := trimMemory(strings.Join(positional, " "), math.MaxInt)
	if !(opts.PromptFile == "") {
		v, err := readPromptSource(h, opts.PromptFile)
		if err != nil {
			return RunCliOpts{}, err
		}
		file := trimMemory(v, math.MaxInt)
		if prompt == "" {
			prompt = file
		} else {
			prompt = file + "\n\n" + prompt
		}
	}
	if prompt == "" {
		return RunCliOpts{}, UsageError{Message: "prompt is required (pass a prompt or --prompt-file)"}
	}
	opts.Prompt = prompt
	return opts, nil
}
