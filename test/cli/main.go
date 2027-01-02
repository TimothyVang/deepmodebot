package main

import (
	"encoding/hex"
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Pair struct {
	Candidate string
	Reference string
}

type Ran struct {
	Status byte
	Out    string
	Err    string
}

type Failure struct {
	Message string
}

func (e Failure) Error() string { return rt.Failure("Failure", e) }

func join(base, path string) string {
	return rt.JoinPathIn(rt.HostFlavor(), base, path)
}

func require(ok bool, what string) error {
	if !ok {
		return Failure{Message: what}
	}
	return nil
}

func parse(raw string) (jsonx.Value, error) {
	v, err := jsonx.Parse(raw)
	if err != nil {
		return jsonx.Value{}, Failure{Message: "expected JSON: " + raw}
	}
	return v, nil
}

func field(doc jsonx.Value, key string) (jsonx.Value, error) {
	v, ok := doc.Get(key)
	if !ok {
		return jsonx.Value{}, Failure{Message: "missing field " + key + " in " + doc.Encode()}
	}
	return v, nil
}

func execute(h *Host, cmd sys.Command) (Ran, error) {
	output, err := h.Process.Run(cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			output = failure.Output
		case sys.IoError:
			var why string
			if failure.Kind == sys.TimedOut {
				why = "timed out"
			} else {
				why = "could not start"
			}
			return Ran{}, Failure{Message: why + ": " + cmd.Program + " " + jsonx.Encode(cmd.Args)}
		}
	}
	if !output.Status.Exited() {
		return Ran{}, Failure{Message: "command exited without status"}
	}
	return Ran{Status: output.Status.Number, Out: output.Stdout, Err: output.Stderr}, nil
}

func run(h *Host, exe string, args []string) (Ran, error) {
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	cmd.TimeoutNs = 10000000000
	v, err := execute(h, cmd)
	if err != nil {
		return Ran{}, err
	}
	return v, nil
}

func success(result Ran) (string, error) {
	if err := require(result.Status == 0, "unexpected exit "+strconv.Itoa(int(result.Status))+": "+result.Err+" "+result.Out); err != nil {
		return "", err
	}
	return result.Out, nil
}

func same(label string, actual, expected Ran) error {
	if err := require(actual.Status == expected.Status, label+" exit "+strconv.Itoa(int(actual.Status))+", expected "+strconv.Itoa(int(expected.Status))+": "+actual.Err); err != nil {
		return err
	}
	if err := require(actual.Err == expected.Err, label+" stderr mismatch: "+actual.Err+" vs "+expected.Err); err != nil {
		return err
	}
	if err := require(actual.Out == expected.Out, label+" stdout mismatch: "+actual.Out+" vs "+expected.Out); err != nil {
		return err
	}
	return nil
}

func fixture(h *Host, base, leaf string) (string, error) {
	root := join(base, leaf)
	if err := h.Fs.CreateDir(root); err != nil {
		return "", err
	}
	return root, nil
}

func stageWorker(h *Host, program, path string) error {
	if _, err := stageReviewer(h, program, path); err != nil {
		return err
	}
	if sys.Target() != sys.Windows {
		v, err := run(h, "/bin/chmod", []string{"700", path})
		if err != nil {
			return err
		}
		if _, err := success(v); err != nil {
			return err
		}
	}
	return nil
}

func compare(h *Host, pair Pair, program string) error {
	if err := require(pair.Candidate != pair.Reference, "comparison needs distinct executables"); err != nil {
		return err
	}
	v, err := h.Fs.ReadText("package.json")
	if err != nil {
		return Failure{Message: "missing package.json"}
	}
	pkg, err := parse(v)
	if err != nil {
		return err
	}
	v2, err := field(pkg, "version")
	if err != nil {
		return err
	}
	version := rt.Or(v2.AsString(), "")
	for _, exe := range []string{pair.Reference, pair.Candidate} {
		v3, err := run(h, exe, []string{"version"})
		if err != nil {
			return err
		}
		if err := require(rt.Trim(v3.Out) == version, "release mismatch: "+exe); err != nil {
			return err
		}
	}
	if err := h.Stdio.Write([]byte("ok: compare the same release\n")); err != nil {
		return err
	}
	if err := commands(h, pair); err != nil {
		return err
	}
	if err := doctors(h, pair); err != nil {
		return err
	}
	nonce, err := h.Random.Bytes(12)
	if err != nil {
		return Failure{Message: "could not generate a temporary directory name"}
	}
	v3, err := h.Fs.Resolve(".")
	if err != nil {
		return err
	}
	scratch := join(v3, ".scratch")
	if err := h.Fs.MakeDirAll(scratch); err != nil {
		return err
	}
	base, err := fixture(h, scratch, "parity-"+hex.EncodeToString(nonce))
	if err != nil {
		return err
	}
	defer func() {
		_ = h.Fs.RemoveTree(base)
	}()
	v4, err := fixture(h, base, "install")
	if err != nil {
		return err
	}
	if err := installSuite(h, pair, v4, program); err != nil {
		return err
	}
	v5, err := fixture(h, base, "git-hook")
	if err != nil {
		return err
	}
	if err := gitHookSuite(h, pair, v5); err != nil {
		return err
	}
	v6, err := fixture(h, base, "lifecycle")
	if err != nil {
		return err
	}
	if err := lifecycleSuite(h, pair, v6); err != nil {
		return err
	}
	v7, err := fixture(h, base, "loop-plan")
	if err != nil {
		return err
	}
	if err := loopPlanSuite(h, pair, v7); err != nil {
		return err
	}
	v8, err := fixture(h, base, "loop-check")
	if err != nil {
		return err
	}
	if err := loopCheckSuite(h, pair, v8, program); err != nil {
		return err
	}
	v9, err := fixture(h, base, "loop-run")
	if err != nil {
		return err
	}
	if err := loopRunSuite(h, pair, v9, program); err != nil {
		return err
	}
	v10, err := fixture(h, base, "render")
	if err != nil {
		return err
	}
	if err := renderSuite(h, pair, v10); err != nil {
		return err
	}
	v11, err := fixture(h, base, "scanners")
	if err != nil {
		return err
	}
	if err := scannerSuite(h, pair, v11); err != nil {
		return err
	}
	v12, err := fixture(h, base, "pr-threads")
	if err != nil {
		return err
	}
	if err := threadSuite(h, pair, v12, program); err != nil {
		return err
	}
	v13, err := fixture(h, base, "quality")
	if err != nil {
		return err
	}
	if err := qualitySuite(h, pair, v13); err != nil {
		return err
	}
	if err := instructionsSuite(h, pair, base); err != nil {
		return err
	}
	v14, err := fixture(h, base, "media")
	if err != nil {
		return err
	}
	if err := mediaSuite(h, pair, v14); err != nil {
		return err
	}
	v15, err := fixture(h, base, "research")
	if err != nil {
		return err
	}
	if err := researchSuite(h, pair, v15); err != nil {
		return err
	}
	v16, err := fixture(h, base, "trending-net")
	if err != nil {
		return err
	}
	if err := trendingSuite(h, pair, v16); err != nil {
		return err
	}
	v17, err := fixture(h, base, "direct")
	if err != nil {
		return err
	}
	if err := directSuite(h, pair, v17); err != nil {
		return err
	}
	v18, err := fixture(h, base, "maintenance")
	if err != nil {
		return err
	}
	if err := maintenanceSuite(h, pair, v18); err != nil {
		return err
	}
	v19, err := fixture(h, base, "repo-ops")
	if err != nil {
		return err
	}
	if err := repoOpsSuite(h, pair, v19, program); err != nil {
		return err
	}
	v20, err := fixture(h, base, "github-app")
	if err != nil {
		return err
	}
	if err := githubAppSuite(h, pair, v20, program); err != nil {
		return err
	}
	v21, err := fixture(h, base, "omp")
	if err != nil {
		return err
	}
	if err := ompSuite(h, pair, v21, program); err != nil {
		return err
	}
	v22, err := fixture(h, base, "health")
	if err != nil {
		return err
	}
	if err := healthSuite(h, pair, v22, program); err != nil {
		return err
	}
	v23, err := fixture(h, base, "recovery")
	if err != nil {
		return err
	}
	if err := recoverySuite(h, pair, v23); err != nil {
		return err
	}
	v24, err := fixture(h, base, "startup")
	if err != nil {
		return err
	}
	if err := startupSuite(h, pair, v24); err != nil {
		return err
	}
	v25, err := fixture(h, base, "journal")
	if err != nil {
		return err
	}
	if err := journalSuite(h, pair, v25); err != nil {
		return err
	}
	v26, err := fixture(h, base, "control")
	if err != nil {
		return err
	}
	if err := controlSuite(h, pair, v26); err != nil {
		return err
	}
	v27, err := fixture(h, base, "spec")
	if err != nil {
		return err
	}
	if err := specSuite(h, pair, v27); err != nil {
		return err
	}
	// blood run can expose a transient /proc/self/fd path. Give proof commands
	// a stable executable outside the tracked tree for the life of this run.
	worker := join(base, "proof-worker"+sys.ExeSuffix)
	if err := stageWorker(h, program, worker); err != nil {
		return err
	}
	v28, err := fixture(h, base, "workflow")
	if err != nil {
		return err
	}
	if err := workflowSuite(h, pair, v28, worker); err != nil {
		return err
	}
	v29, err := fixture(h, base, "pr-agent")
	if err != nil {
		return err
	}
	if err := prAgent(h, pair, v29, program); err != nil {
		return err
	}
	v30, err := fixture(h, base, "review")
	if err != nil {
		return err
	}
	if err := reviewContext(h, pair, v30); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: GitHub review context follows committed imports and whole-file limits\n")); err != nil {
		return err
	}
	v31, err := fixture(h, base, "net")
	if err != nil {
		return err
	}
	if err := net(h, pair, v31); err != nil {
		return err
	}
	v32, err := fixture(h, base, "providers")
	if err != nil {
		return err
	}
	if err := providers(h, pair, v32); err != nil {
		return err
	}
	if err := stores(h, pair, base); err != nil {
		return err
	}
	v33, err := fixture(h, base, "agy")
	if err != nil {
		return err
	}
	if err := agy(h, pair, v33); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: check-agy reports plugin and hook validity, config errors and MCP shadowing\n")); err != nil {
		return err
	}
	return nil
}

func runAll(h *Host) byte {
	args := h.Env.Args()
	found := h.Env.Program()
	if found == nil {
		h.Stdio.Eprintln("missing runner path")
		return 2
	}
	bytesValue := *found
	program := rt.Lossy(bytesValue)
	name, _ := rt.FileNameIn(rt.HostFlavor(), program)
	if name == "crontab" {
		return installScheduler(h, args)
	}
	if name == "gh" || name == "gh"+sys.ExeSuffix {
		if h.Env.Var("DMB_PR_THREAD_FIXTURE") != nil {
			return threadGh(h, args)
		}
		if h.Env.Var("DMB_APP_FIXTURE") != nil {
			return appGh(h, args)
		}
		if h.Env.Var("DMB_REPO_OPS_FIXTURE") != nil {
			return repoGh(h, args)
		}
		return 64
	}
	if name == "omp"+sys.ExeSuffix {
		if h.Env.Var("DMB_LOCAL_LOOP_FIXTURE") != nil {
			return loopAgent(h, args)
		}
		return ompAgent(h, args)
	}
	if name == "health"+sys.ExeSuffix {
		return health(h, args)
	}
	if name == "pr-fixture"+sys.ExeSuffix {
		return fixtureReviewer(h, args)
	}
	if name == "loop-worker"+sys.ExeSuffix {
		return loopCheckWorker(h, args)
	}
	if !(len(args) == 0) && args[0] == "--proof-worker" {
		return proofWorker(h, args)
	}
	if len(args) != 2 {
		h.Stdio.Eprintln("usage: blood run parity.main -- CANDIDATE REFERENCE")
		return 2
	}
	candidate, err := h.Fs.Resolve(args[0])
	if err != nil {
		h.Stdio.Eprintln("invalid candidate path")
		return 2
	}
	reference, err := h.Fs.Resolve(args[1])
	if err != nil {
		h.Stdio.Eprintln("invalid reference path")
		return 2
	}
	pair := Pair{Candidate: candidate, Reference: reference}
	{
		h := h.Clone()
		h.Random = sys.LiveRandom()
		if err := compare(h, pair, program); err != nil {
			switch failure := err.(type) {
			case Failure:
				h.Stdio.Eprintln(failure.Message)
				return 1
			case sys.IoError:
				h.Stdio.Eprintln("I/O failure: " + failure.Path)
				return 1
			default:
				panic("unreachable")
			}
		}
	}
	return 0
}
