package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func routePosixProgram(h *Host, name string) *string {
	for _, dir := range rt.Split(rt.Or(h.Env.Var("PATH"), ""), ":") {
		if dir == "" {
			continue
		}
		candidate := nativeJoin(dir, name)
		stat, err := h.Fs.StatFollow(candidate)
		if err != nil {
			continue
		}
		if stat.Kind == sys.KindFile && stat.Mode&73 != 0 {
			return new(candidate)
		}
	}
	return nil
}

func routeExecutable(h *Host, name string) *string {
	if sys.Target() != sys.Windows {
		return routePosixProgram(h, name)
	}
	found := proofPathProgram(h, name)
	if found == nil {
		return nil
	}
	path := *found
	low := rt.AsciiLower(path)
	if strings.HasSuffix(low, ".bat") || strings.HasSuffix(low, ".cmd") {
		if name == "agy" {
			if found2 := h.Env.Var("LOCALAPPDATA"); found2 != nil {
				native := nativeJoin(*found2, "agy/bin/agy.exe")
				if fileExists(h, native) {
					return new(native)
				}
			}
		} else {
			sibling := path[:len(path)-4] + ".exe"
			if fileExists(h, sibling) {
				return new(sibling)
			}
		}
	}
	return new(path)
}

func routeArgv(name, exe string) ([]string, error) {
	switch name {
	case "agy":
		return []string{exe, "--sandbox", "--disable-slash-commands", "--input-format", "stream-json", "--output-format", "stream-json"}, nil
	case "claude":
		return []string{exe, "-p", "--tools", "", "--output-format", "json"}, nil
	case "codex":
		return []string{exe, "exec", "-s", "read-only", "--skip-git-repo-check", "-"}, nil
	default:
		return nil, DbError{Message: "unsupported harness " + jsonx.Encode(name)}
	}
}

func routeHarness(h *Host, choice string) (string, []string, error) {
	selected := rt.AsciiLower(rt.Trim(choice))
	if selected == "omp" {
		return "", nil, DbError{Message: "refusing 'omp' harness for LLM routing: omp model token spend is forbidden; use agy, claude, or codex"}
	}
	var candidates []string
	if selected == "auto" {
		candidates = []string{"agy", "claude", "codex"}
	} else {
		candidates = []string{selected}
	}
	for _, name := range candidates {
		found := routeExecutable(h, name)
		if found == nil {
			continue
		}
		exe := *found
		v, err := routeArgv(name, exe)
		if err != nil {
			return "", nil, err
		}
		return name, v, nil
	}
	return "", nil, DbError{Message: "no subscription LLM CLI found for harness=" + jsonx.Encode(choice) + " (checked: " + strings.Join(candidates, ", ") + ")"}
}

func routeEnvironment(h *Host) []string {
	var keys rt.Set[string]
	for _, key := range providerEnvNames() {
		keys.Insert(rt.AsciiLower(key))
	}
	var env []string
	for _, pair := range h.Env.Entries() {
		key2, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		low := rt.AsciiLower(key2)
		if childScrub(key2, true) || strings.HasSuffix(low, "_api_key") || keys.Has(low) {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key2+"="+value)
	}
	return env
}

func routeAgyInput(prompt string) string {
	return `{"event":"user","message":{"content":` + jsonx.Encode(prompt) + "}}\n"
}

func routeAgyReply(stdout string) (string, error) {
	var result *jsonx.Value
	for _, line := range rt.Split(stdout, "\n") {
		event, err := jsonx.Parse(line)
		if err != nil {
			continue
		}
		if boardDisplay(event, "event", "") == "result" {
			v, _ := event.Get("result")
			result = new(v)
		}
	}
	if result == nil {
		return "", DbError{Message: "agy ended without a result"}
	}
	if boardDisplay(*result, "status", "") == "SUCCESS" {
		v, _ := result.Get("response")
		if found := v.AsString(); found != nil {
			return *found, nil
		}
	}
	return "", DbError{Message: "agy failed: " + orderedJSON(*result)}
}

func routeCommandOutput(name string, code *int32, stdout, stderr string) (string, error) {
	if code != nil && *code == 0 {
		return stdout, nil
	}
	var status string
	if code != nil {
		status = "Some(" + strconv.Itoa(int(*code)) + ")"
	} else {
		status = "None"
	}
	var shown string
	if rt.Trim(stderr) == "" {
		shown = rt.Trim(stdout)
	} else {
		shown = rt.Trim(stderr)
	}
	return "", DbError{Message: name + " exited " + status + ": " + firstChars(shown, 300)}
}

// A loop agent can leave a server holding both output pipes. Once the direct
// child exits, drain buffered output for at most the same two seconds as Rust.
func pipeBudget(h *Host, child *sys.Child, deadline int, exited **int, bounded bool) (int, error) {
	now := h.Clock.Now()
	if bounded && *exited == nil {
		v, err := child.TryWait()
		if err != nil {
			return 0, err
		}
		if v != nil {
			*exited = new(now)
		}
	}
	if found := *exited; found != nil {
		elapsed := now - *found
		return 2000000000 - min(elapsed, 2000000000), nil
	}
	if now >= deadline {
		return 0, sys.IoError{Kind: sys.TimedOut, Path: ""}
	}
	return deadline - now, nil
}

func routeReadPipe(child *sys.Child, chunk, dest *[]byte, wait int, errorsValue bool, limit int) (bool, error) {
	*chunk = (*chunk)[:0]
	count, err := func() (int, error) {
		if errorsValue {
			v, err := child.ReadStderrWithin(chunk, wait)
			if err != nil {
				return 0, err
			}
			return v, nil
		}
		v, err := child.ReadStdoutWithin(chunk, wait)
		if err != nil {
			return 0, err
		}
		return v, nil
	}()
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.TimedOut {
			return false, nil
		}
		return false, err
	}
	if count == 0 {
		return true, nil
	}
	if len(*dest) > limit || len(*chunk) > limit-len(*dest) {
		return false, sys.IoError{Kind: sys.Denied, Path: "pipe output limit"}
	}
	*dest = append(*dest, *chunk...)
	return false, nil
}

func routeWritePipe(child *sys.Child, input []byte) (int, error) {
	v, err := child.WriteSome(input)
	if err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.WouldBlock {
			v = 0
		} else if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.BrokenPipe {
			v = len(input)
		} else {
			return 0, err
		}
	}
	return v, nil
}

func routeFeed(h *Host, child *sys.Child, input []byte, offset *int, closed *bool, exited *int) error {
	if exited != nil {
		*offset = len(input)
	}
	if *offset < len(input) {
		v, err := routeWritePipe(child, input[*offset:len(input)])
		if err != nil {
			return err
		}
		*offset += v
	}
	if !*closed && *offset == len(input) {
		child.CloseStdin()
		*closed = true
	}
	return nil
}

func routePump(h *Host, child *sys.Child, prompt string, deadline int, stdout, stderr *[]byte, bounded bool, streamLimit int) error {
	input := []byte(prompt)
	offset := 0
	closed := false
	stdoutDone := false
	stderrDone := false
	chunk := []byte(nil)
	var exited *int
	for {
		remaining, err := pipeBudget(h, child, deadline, &exited, bounded)
		if err != nil {
			return err
		}
		if remaining == 0 {
			return nil
		}
		var v int
		if closed && exited == nil {
			v = 100000000
		} else {
			v = 1000000
		}
		wait := min(remaining, v)
		if err := routeFeed(h, child, input, &offset, &closed, exited); err != nil {
			return err
		}
		if stdoutDone && stderrDone {
			v2, err := child.WaitWithin(wait)
			if err != nil {
				return err
			}
			if v2 != nil {
				return nil
			}
			continue
		}
		if !stdoutDone {
			v3, err := routeReadPipe(child, &chunk, stdout, wait, false, streamLimit)
			if err != nil {
				return err
			}
			stdoutDone = v3
		}
		if !stderrDone {
			var v4 int
			if stdoutDone {
				v4 = wait
			} else {
				v4 = 0
			}
			v5, err := routeReadPipe(child, &chunk, stderr, v4, true, streamLimit)
			if err != nil {
				return err
			}
			stderrDone = v5
		}
	}
}

func routeSubscription(h *Host, prompt, harness string, root *string, timeoutSeconds float64) (string, error) {
	name, argv, err := routeHarness(h, harness)
	if err != nil {
		return "", err
	}
	var input string
	if name == "agy" {
		input = routeAgyInput(prompt)
	} else {
		input = prompt
	}
	cmd, err := ompCommand(h, argv[0], slices.Clone(argv[1:len(argv)]))
	if err != nil {
		failure := err.(UsageError)
		return "", DbError{Message: failure.Message}
	}
	if root != nil {
		cmd.Cwd = *root
	}
	cmd.Env = new(routeEnvironment(h))
	options := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, options)
	if err != nil {
		return "", DbError{Message: "Failed to spawn " + name + ": " + argv[0]}
	}
	deadline := h.Clock.Now() + int(math.Round(timeoutSeconds*1000.0))*1000000
	stdout := []byte(nil)
	stderr := []byte(nil)
	var code *int32
	pump := rt.TryUnit(routePump(h, child, input, deadline, &stdout, &stderr, false, math.MaxInt))
	if pump.Err != nil {
		errValue := pump.Err.(sys.IoError)

		child.Abort()
		if errValue.Kind != sys.TimedOut {
			return "", DbError{Message: name + " I/O failed: " + gateMapError(errValue.Kind)}
		}
	} else {
		exit := rt.Try(child.CloseExit())
		if exit.Err == nil && exit.Value.Exited() {
			code = new(int32(exit.Value.Number))
		}
	}
	output, err := routeCommandOutput(name, code, rt.Lossy(stdout), rt.Lossy(stderr))
	if err != nil {
		return "", err
	}
	if name == "agy" {
		v, err := routeAgyReply(output)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	return output, nil
}

type RouteRunnerArgs struct {
	UseStdin bool
	Prompt   string
	Root     *string
	Harness  string
	AsJSON   bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *RouteRunnerArgs) SetDefaults() {
	v.Harness = "auto"
}

func routeRunnerParse(args []string) (RouteRunnerArgs, error) {
	opts := RouteRunnerArgs{Harness: "auto"}
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		switch arg {
		case "--stdin":
			opts.UseStdin = true
		case "--json":
			opts.AsJSON = true
		case "--prompt", "--root", "--harness":
			if i >= len(args) {
				return RouteRunnerArgs{}, DbError{Message: "missing value for " + arg}
			}
			if arg == "--prompt" {
				opts.Prompt = args[i]
			} else if arg == "--root" {
				opts.Root = new(args[i])
			} else {
				opts.Harness = args[i]
			}
			i++
		default:
			return RouteRunnerArgs{}, DbError{Message: "autoroute route: unknown arg " + jsonx.Encode(arg)}
		}
	}
	return opts, nil
}

type RunnerRound struct {
	Round        int         `json:"round,required"`
	Decision     jsonx.Value `json:"decision,required"`
	Verification jsonx.Value `json:"verification,required"`
}

func routeRunnerResult(rounds []RunnerRound) jsonx.Value {
	var verification jsonx.Value = rounds[len(rounds)-1].Verification
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"status", "locked_plan", "violations"} {
		if key != "violations" || len(rounds) == 2 {
			v, _ := verification.Get(key)
			fields.Insert(key, v)
		}
	}
	v, err := jsonx.Parse("\"llm-semantic\"")
	if err != nil {
		v = jsonx.Value{}
	}
	fields.Insert("routing_engine", v)
	v2, err := jsonx.Parse(jsonx.Encode(len(rounds)))
	if err != nil {
		v2 = jsonx.Value{}
	}
	fields.Insert("rounds_used", v2)
	v3, err := jsonx.Parse(jsonx.Encode(rounds))
	if err != nil {
		v3 = jsonx.Value{}
	}
	fields.Insert("rounds", v3)
	v4, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v4 = jsonx.Value{}
	}
	return v4
}

func routeRunnerExecute(h *Host, opts RouteRunnerArgs) (jsonx.Value, error) {
	packet, err := routePacket(h, opts.Prompt, opts.Root)
	if err != nil {
		return jsonx.Value{}, err
	}
	v, _ := packet.Get("repo_facts")
	v2, _ := v.Get("root")
	safeRoot := v2.AsString()
	cleaned := boardDisplay(packet, "prompt", "")
	request := boardDisplay(packet, "llm_router_prompt", "")
	var rounds []RunnerRound
	for round := 1; round < 3; round++ {
		raw, err := routeSubscription(h, request, opts.Harness, opts.Root, 90.0)
		if err != nil {
			return jsonx.Value{}, err
		}
		decision, err := routeExtract(raw)
		if err != nil {
			return jsonx.Value{}, err
		}
		if round == 2 && decision.IsObject() {
			fields := decisionFields(decision)
			v3, err := jsonx.Parse("true")
			if err != nil {
				v3 = jsonx.Value{}
			}
			fields.Insert("critic_reviewed", v3)
			v4, err := jsonx.Parse(jsonx.Encode(fields))
			if err != nil {
				v4 = jsonx.Value{}
			}
			decision = v4
		}
		check, err := routeVerify(h, decision, cleaned, safeRoot, round, true)
		if err != nil {
			return jsonx.Value{}, err
		}
		request = boardDisplay(check, "critic_prompt", "")
		approved := boardDisplay(check, "status", "") == "APPROVED"
		rounds = append(rounds, RunnerRound{Round: round, Decision: decision, Verification: check})
		if approved {
			break
		}
	}
	return routeRunnerResult(rounds), nil
}

func routeRunnerText(res jsonx.Value) string {
	plan, _ := res.Get("locked_plan")
	v, _ := plan.Get("primary_mode")
	mode := jsonx.Encode(v)
	v2, _ := plan.Get("route_file")
	file := jsonx.Encode(v2)
	v3, _ := plan.Get("size")
	size := jsonx.Encode(v3)
	return "autoroute (llm-semantic, rounds=" + strconv.FormatInt(boardRenderScore(res, "rounds_used"), 10) + "): " + boardDisplay(res, "status", "") + " mode=" + mode + " file=" + file + " size=" + size
}

func routeRunnerCLI(h *Host, args []string) (byte, error) {
	opts, err := routeRunnerParse(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	if opts.UseStdin {
		raw, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			failure := err.(sys.IoError)
			h.Stdio.Eprintln("failed to read stdin: " + gateMapError(failure.Kind))
			return 2, nil
		}
		v, err := rt.Text(raw)
		if err != nil {
			h.Stdio.Eprintln("failed to read stdin: stream did not contain valid UTF-8")
			return 2, nil
		}
		opts.Prompt = v
	}
	res, err := routeRunnerExecute(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("autoroute route: " + failure.Message)
		return 2, nil
	}
	var text string
	if opts.AsJSON {
		text = prettyJSON(orderedJSON(res))
	} else {
		text = routeRunnerText(res)
	}
	if err := h.Stdio.Write([]byte(text + "\n")); err != nil {
		return 0, err
	}
	if boardDisplay(res, "status", "") == "APPROVED" {
		return 0, nil
	}
	return 2, nil
}
