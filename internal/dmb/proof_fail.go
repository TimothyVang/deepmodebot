package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type ProofFailArgs struct {
	Root    string
	Slug    string
	Script  *string
	Clean   *string
	Mutate  *string
	Arg     *string
	Covered []string
	JSON    bool
}

func proofFailArgs(args []string) (ProofFailArgs, error) {
	flags := []string{"--root", "--slug", "--script", "--cmd", "--mutate-cmd", "--mutate-arg"}
	var options rt.Map[string, string]
	var covered []string
	json := false
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			json = true
			continue
		}
		if flag == "--covered" {
			for i < len(args) && !strings.HasPrefix(args[i], "--") {
				covered = append(covered, args[i])
				i++
			}
			continue
		}
		if !slices.Contains(flags, flag) {
			return ProofFailArgs{}, DbError{Message: "able-to-fail: unknown arg " + jsonx.Encode(flag)}
		}
		if i == len(args) {
			return ProofFailArgs{}, DbError{Message: "missing value for " + flag}
		}
		options.Insert(flag, args[i])
		i++
	}
	if options.Lookup("--root") == nil || options.Lookup("--slug") == nil {
		return ProofFailArgs{}, DbError{Message: "able-to-fail requires --root and --slug"}
	}
	v, _ := options.Get("--root")
	v2, _ := options.Get("--slug")
	v3, v4 := options.Get("--script")
	v7 := rt.TryOK(v3, v4, rt.NotFound{}).Option()
	v5, v6 := options.Get("--cmd")
	v10 := rt.TryOK(v5, v6, rt.NotFound{}).Option()
	v8, v9 := options.Get("--mutate-cmd")
	v13 := rt.TryOK(v8, v9, rt.NotFound{}).Option()
	v11, v12 := options.Get("--mutate-arg")
	return ProofFailArgs{
		Root:    v,
		Slug:    v2,
		Script:  v7,
		Clean:   v10,
		Mutate:  v13,
		Arg:     rt.TryOK(v11, v12, rt.NotFound{}).Option(),
		Covered: covered,
		JSON:    json,
	}, nil
}

func proofGitOutput(h *Host, root string, args []string) (bool, string) {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"--no-optional-locks", "-c", "core.quotePath=false", "-C", root}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			output = failure.Output
		case sys.IoError:
			return false, ""
		}
	}
	return output.Status == sys.ExitCode(0), output.Stdout
}

func proofGitRoot(h *Host, root string) bool {
	v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
	if v {
		return true
	}
	ok, dir := proofGitOutput(h, root, []string{"rev-parse", "--show-toplevel"})
	ok2 := ok
	if ok2 {
		v2, err := normCompareKey(h, rt.Trim(dir))
		if err != nil {
			v2 = rt.Trim(dir)
		}
		v3, err := normCompareKey(h, root)
		if err != nil {
			v3 = root
		}
		ok2 = v2 == v3
	}
	return ok2
}

func proofTreeFiles(h *Host, root string, git bool) []string {
	if !git {
		files := gateWalkFiles(h, root, []string{"py", "ts", "tsx", "js", "jsx", "mjs", "cjs", "rs", "go", "java", "cs", "rb", "php", "c", "cc", "cpp", "h", "hpp", "lua", "luau", "lean", "v", "thy", "tla", "smt2", "tex", "json", "yaml", "yml", "toml", "sql", "ini", "cfg", "md"})
		return slices.Clone(files[0:min(len(files), 200)])
	}
	var files []string
	_, listing := proofGitOutput(h, root, []string{"ls-files", "--others", "--exclude-standard"})
	for _, line := range rt.Split(listing, "\n") {
		rel := rt.Replace(rt.Trim(line), "\\", "/")
		if !(rel == "") && !strings.HasPrefix(rel, ".scratch/") && !strings.HasPrefix(rel, ".worktrees/") && !strings.HasPrefix(rel, "__pycache__/") {
			files = append(files, rel)
		}
	}
	rt.Sort(files)
	return files
}

func proofTreeDigest(h *Host, root string) string {
	git := proofGitRoot(h, root)
	var frames strings.Builder
	if git {
		_, head := proofGitOutput(h, root, []string{"rev-parse", "HEAD"})
		frames.WriteString("HEAD:" + rt.Trim(head) + "\n")
		_, status := proofGitOutput(h, root, []string{"status", "--porcelain=v1", "-uno"})
		var lines []string
		for _, line := range rt.Split(status, "\n") {
			norm := rt.Replace(rt.Replace(line, "\r", ""), "\\", "/")
			if norm == "" || strings.Contains(norm, "/.scratch/") || strings.HasSuffix(norm, " .scratch") || strings.Contains(norm, ".worktrees/") {
				continue
			}
			lines = append(lines, norm)
		}
		rt.Sort(lines)
		for _, line2 := range lines {
			frames.WriteString(line2 + "\n")
		}
		_, diff := proofGitOutput(h, root, []string{"diff", "--relative", "HEAD"})
		frames.WriteString(diff)
	}
	var tag string
	if git {
		tag = "U"
	} else {
		tag = "NG"
	}
	for _, rel := range proofTreeFiles(h, root, git) {
		path := nativeJoin(root, rel)
		info, err := h.Fs.Lstat(path)
		if err != nil {
			continue
		}
		if info.Kind != sys.KindFile {
			continue
		}
		data, err := h.Fs.Read(path)
		if err != nil {
			continue
		}
		frames.WriteString(tag + ":" + rel + ":" + hex.EncodeToString(rt.SHA256(data)) + "\n")
	}
	return firstChars(hex.EncodeToString(rt.SHA256([]byte(frames.String()))), 24)
}

func proofSyncSha(h *Host, root string) string {
	if proofGitRoot(h, root) {
		ok, head := proofGitOutput(h, root, []string{"rev-parse", "--short", "HEAD"})
		if ok && !(rt.Trim(head) == "") {
			return rt.Trim(head)
		}
	}
	return proofTreeDigest(h, root)
}

func proofPathProgram(h *Host, program string) *string {
	var names []string
	v, _ := rt.Extension(program)
	if !(v == "") {
		names = []string{""}
	} else {
		names = []string{".exe", ".cmd", ".bat", ".com", ""}
	}
	path := rt.Or(h.Env.Var("PATH"), "")
	for _, dir := range rt.Split(path, ";") {
		if dir == "" {
			continue
		}
		for _, ext := range names {
			file := nativeJoin(rt.Replace(dir, "\"", ""), program+ext)
			if fileExists(h, file) {
				return new(file)
			}
		}
	}
	return nil
}

func proofSh(h *Host) *string {
	if sys.Target() != sys.Windows {
		return new("sh")
	}
	for _, exe := range []string{`C:\Program Files\Git\bin\bash.exe`, `C:\Program Files\Git\usr\bin\bash.exe`, `C:\Program Files (x86)\Git\bin\bash.exe`} {
		if fileExists(h, exe) {
			return new(exe)
		}
	}
	found := proofPathProgram(h, "bash")
	if found == nil {
		return nil
	}
	exe2 := *found
	norm := rt.AsciiLower(exe2)
	if strings.Contains(norm, "system32") || strings.Contains(norm, "windowsapps") {
		return nil
	}
	return new(exe2)
}

func proofCommand(h *Host, root string, argv []string) (sys.Command, error) {
	exe := argv[0]
	args := slices.Clone(argv[1:len(argv)])
	if sys.Target() == sys.Windows {
		if !strings.Contains(exe, "/") && !strings.Contains(exe, "\\") {
			exe = rt.Or(proofPathProgram(h, exe), exe)
		}
		if !rt.IsAbsolute(exe) && fileExists(h, nativeJoin(root, exe)) {
			exe = nativeJoin(root, exe)
		}
		v, _ := rt.Extension(exe)
		ext := rt.AsciiLower(v)
		if ext == "cmd" || ext == "bat" {
			v2, err := ompCommand(h, exe, args)
			if err != nil {
				failure := err.(UsageError)
				var v3 string
				if strings.Contains(failure.Message, "omp") {
					v3 = "refusing .cmd/.bat execution with newline or NUL in argument"
				} else {
					v3 = failure.Message
				}
				return sys.Command{}, DbError{Message: v3}
			}
			return v2, nil
		}
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = args
	return cmd, nil
}

type ProofRun struct {
	Code int32
	Text string
}

func proofCombined(out, errValue string) string {
	if errValue == "" {
		return out
	}
	if out == "" {
		return errValue
	}
	return rt.TrimEnd(out) + "\n" + rt.TrimEnd(errValue)
}

func proofRun(h *Host, root string, argv []string) (ProofRun, error) {
	cmd, err := proofCommand(h, root, argv)
	if err != nil {
		return ProofRun{}, err
	}
	cmd.Cwd = root
	cmd.TimeoutNs = 120000000000
	output, err := h.Process.Run(cmd)
	if err != nil {
		if failure, ok := err.(sys.Nonzero); ok {
			output = failure.Output
		} else {
			if failure2, ok2 := err.(sys.IoError); ok2 && failure2.Kind == sys.TimedOut {
				return ProofRun{Code: 124, Text: ""}, nil
			}
			if failure3, ok3 := err.(sys.IoError); ok3 {
				return ProofRun{}, DbError{Message: "failed to spawn " + argv[0] + ": " + gateMapError(failure3.Kind)}
			}
		}
	}
	var code int32
	if output.Status.Exited() {
		code = int32(output.Status.Number)
	} else {
		code = 1
	}
	return ProofRun{Code: code, Text: proofCombined(output.Stdout, output.Stderr)}, nil
}

func proofTryCmd(h *Host, root, command string) (ProofRun, error) {
	if !strings.Contains(command, "&&") && !strings.Contains(command, "|") && !strings.Contains(command, ";") {
		if found := boardShlex(command); found != nil && !(len(*found) == 0) {
			if result := rt.Try(proofRun(h, root, *found)); result.Err == nil {
				return result.Value, nil
			}
		}
	}
	if found := proofSh(h); found != nil {
		v, err := proofRun(h, root, []string{*found, "-c", command})
		if err != nil {
			return ProofRun{}, err
		}
		return v, nil
	}
	v2, err := proofRun(h, root, []string{"cmd", "/C", command})
	if err != nil {
		return ProofRun{}, err
	}
	return v2, nil
}

func proofPair(h *Host, root string, opts ProofFailArgs) (ProofRun, ProofRun, error) {
	if opts.Script != nil {
		var raw string
		if rt.IsAbsolute(*opts.Script) {
			raw = *opts.Script
		} else {
			raw = nativeJoin(root, *opts.Script)
		}
		path, err := proofContained(h, raw, root)
		if err != nil {
			return ProofRun{}, ProofRun{}, err
		}
		var argv []string
		v, _ := rt.Extension(path)
		if rt.AsciiLower(v) == "sh" {
			found := proofSh(h)
			if found == nil {
				return ProofRun{}, ProofRun{}, DbError{Message: "no bash/sh executable found on Windows to run .sh script"}
			}
			shell := *found
			argv = append(argv, shell)
		}
		argv = append(argv, path)
		clean, err := proofRun(h, root, argv)
		if err != nil {
			return ProofRun{}, ProofRun{}, err
		}
		argv = append(argv, "--mutate")
		if opts.Arg != nil {
			argv = append(argv, *opts.Arg)
		}
		v2, err := proofRun(h, root, argv)
		if err != nil {
			return ProofRun{}, ProofRun{}, err
		}
		return clean, v2, nil
	}
	if opts.Clean != nil && opts.Mutate != nil {
		v, err := proofTryCmd(h, root, *opts.Clean)
		if err != nil {
			return ProofRun{}, ProofRun{}, err
		}
		v2, err := proofTryCmd(h, root, *opts.Mutate)
		if err != nil {
			return ProofRun{}, ProofRun{}, err
		}
		return v, v2, nil
	}
	return ProofRun{}, ProofRun{}, DbError{Message: "provide either --script <executable> or both --cmd and --mutate-cmd"}
}

type ProofReceipt struct {
	AbleToFailProven    bool     `json:"able_to_fail_proven,required"`
	CleanExit           int32    `json:"clean_exit,required"`
	CleanOutputExcerpt  string   `json:"clean_output_excerpt,required"`
	CoveredFiles        []string `json:"covered_files,required"`
	Errors              []string `json:"errors,required"`
	MutateExit          int32    `json:"mutate_exit,required"`
	MutateOutputExcerpt string   `json:"mutate_output_excerpt,required"`
	Slug                string   `json:"slug,required"`
	SyncSha             string   `json:"sync_sha,required"`
	Timestamp           string   `json:"timestamp,required"`
}

func proofUsageError(text string) bool {
	pattern := compileRule("(?i)\\b(?:unrecognized arguments|expected one argument|invalid choice)\\b")
	if findRule(pattern, text, 0) != nil {
		return true
	}
	for _, line := range rt.Split(text, "\n") {
		if strings.HasPrefix(rt.AsciiLower(line), "usage:") {
			return true
		}
	}
	return false
}

func proofReceipt(opts ProofFailArgs, clean, changed ProofRun, syncSha, timestamp string) ProofReceipt {
	var errorsValue []string
	if clean.Code != 0 {
		errorsValue = append(errorsValue, "clean verification command failed with exit "+strconv.Itoa(int(clean.Code)))
	}
	if changed.Code == 0 {
		errorsValue = append(errorsValue, "VACUOUS_CHECK: mutated command exited 0 (check is not proven able to fail)")
	}
	if changed.Code == 2 && proofUsageError(changed.Text) {
		errorsValue = append(errorsValue, "CLI_USAGE_ERROR: mutated command exited 2 with an argument-parser usage error rather than a real invariant failure")
	}
	covered := slices.Clone(opts.Covered)
	if len(covered) == 0 && opts.Script != nil {
		covered = append(covered, *opts.Script)
	}
	return ProofReceipt{
		AbleToFailProven:    len(errorsValue) == 0,
		CleanExit:           clean.Code,
		CleanOutputExcerpt:  firstChars(clean.Text, 800),
		CoveredFiles:        covered,
		Errors:              errorsValue,
		MutateExit:          changed.Code,
		MutateOutputExcerpt: firstChars(changed.Text, 800),
		Slug:                opts.Slug,
		SyncSha:             syncSha,
		Timestamp:           timestamp,
	}
}

func proofAttempt(h *Host, opts ProofFailArgs) (ProofReceipt, string, error) {
	root, err := proofRoot(h, opts.Root)
	if err != nil {
		return ProofReceipt{}, "", err
	}
	if !gapSlug(opts.Slug) {
		return ProofReceipt{}, "", DbError{Message: "invalid slug " + jsonx.Encode(opts.Slug) + ": use lowercase kebab-case"}
	}
	clean, changed, err := proofPair(h, root, opts)
	if err != nil {
		return ProofReceipt{}, "", err
	}
	receipt := proofReceipt(opts, clean, changed, proofSyncSha(h, root), cqIso(h))
	dir, err := proofContained(h, nativeJoin(root, ".scratch/formal-verification"), root)
	if err != nil {
		return ProofReceipt{}, "", err
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		failure := err.(sys.IoError)
		return ProofReceipt{}, "", DbError{Message: gateMapError(failure.Kind)}
	}
	path := nativeJoin(dir, opts.Slug+"-receipt.json")
	if err := proofWrite(h, path, root, prettyJSON(jsonx.Encode(receipt))+"\n"); err != nil {
		return ProofReceipt{}, "", err
	}
	return receipt, path, nil
}

func proofFailOutput(report ProofReceipt, path string, json bool) string {
	if !json {
		return "able-to-fail: proven=" + strconv.FormatBool(report.AbleToFailProven) + " clean=" + strconv.Itoa(int(report.CleanExit)) + " mutate=" + strconv.Itoa(int(report.MutateExit)) + " receipt=" + jsonx.Encode(path)
	}
	v, err := jsonx.Parse(jsonx.Encode(report))
	if err != nil {
		v = jsonx.Value{}
	}
	fields := decisionFields(v)
	fields.Insert("receipt_path", jsonx.String(path))
	v2, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return prettyJSON(simJSON(v2))
}

func proofFailCLI(h *Host, args []string) (byte, error) {
	opts, err := proofFailArgs(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	report, path, err := proofAttempt(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("able-to-fail: " + failure.Message)
		return 2, nil
	}
	if err := h.Stdio.Write([]byte(proofFailOutput(report, path, opts.JSON) + "\n")); err != nil {
		return 0, err
	}
	if report.AbleToFailProven {
		return 0, nil
	}
	return 1, nil
}
