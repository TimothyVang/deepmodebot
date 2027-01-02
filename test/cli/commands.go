package main

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func readPipe(child *sys.Child, data *[]byte, stderr bool, wait int) (bool, error) {
	var read rt.Result[int, error]
	if stderr {
		read = rt.Try(child.ReadStderrWithin(data, wait))
	} else {
		read = rt.Try(child.ReadStdoutWithin(data, wait))
	}
	if read.Err == nil {
		return read.Value == 0, nil
	}
	e := read.Err.(sys.IoError)
	if e.Kind != sys.TimedOut {
		return false, e
	}
	return false, nil
}

func compact(h *Host, exe string, input []byte) (Ran, error) {
	cmd := sys.NewCommand(exe)
	cmd.Args = []string{"compact"}
	v, err := captureInput(h, cmd, input, 10000000000)
	if err != nil {
		return Ran{}, err
	}
	return v, nil
}

func captureInput(h *Host, cmd sys.Command, input []byte, timeout int) (Ran, error) {
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Capture, OwnGroup: true, ResetSigpipe: true}
	deadline := h.Clock.Now() + timeout
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return Ran{}, err
	}
	out := []byte(nil)
	errValue := []byte(nil)
	done := false
	errorsDone := false
	if err := func() error {
		if err := child.WriteAll(input); err != nil {
			return err
		}
		child.CloseStdin()
		for !done || !errorsDone {
			if err := require(h.Clock.Now() < deadline, cmd.Args[0]+" timed out"); err != nil {
				return err
			}
			if !done {
				v, err := readPipe(child, &out, false, 25000000)
				if err != nil {
					return err
				}
				done = v
			}
			if !errorsDone {
				var v2 int
				if done {
					v2 = 25000000
				} else {
					v2 = 0
				}
				v3, err := readPipe(child, &errValue, true, v2)
				if err != nil {
					return err
				}
				errorsDone = v3
			}
		}
		now := h.Clock.Now()
		ok := now < deadline
		if ok {
			v, err := child.WaitWithin(deadline - now)
			if err != nil {
				return err
			}
			ok = v != nil
		}
		if err := require(ok, cmd.Args[0]+" timed out"); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		switch failure := err.(type) {
		case sys.IoError:
			child.Abort()
			return Ran{}, sys.IoError{Kind: failure.Kind, Path: failure.Path}
		case Failure:
			child.Abort()
			return Ran{}, Failure{Message: failure.Message}
		default:
			panic("unreachable")
		}
	}
	v, err := child.CloseExit()
	if err != nil {
		return Ran{}, err
	}
	if !v.Exited() {
		return Ran{}, Failure{Message: cmd.Args[0] + " terminated"}
	}
	return Ran{Status: v.Number, Out: rt.Lossy(out), Err: rt.Lossy(errValue)}, nil
}

const xSourceText string = "  [x] (practitioner-web | x | peer:no) X Post Verifier (FxTwitter API) — https://api.fxtwitter.com/\n"

const xSourceJSON string = `    {
      "id": "x",
      "name": "X Post Verifier (FxTwitter API)",
      "domain": "practitioner-web",
      "kind": "practitioner",
      "url": "https://api.fxtwitter.com/",
      "access": "native-rust",
      "adapter": "x",
      "peer_reviewed": "no",
      "university_filter": false,
      "auth_required": false,
      "topics": [
        "practitioner",
        "social",
        "x",
        "twitter",
        "verification"
      ],
      "notes": "Checks posts by link, not by keyword: pass https://x.com/<user>/status/<id> as the query to confirm the post exists, its real text, author and date."
    },
`

// The reference predates the X source, so its catalog gains exactly that record and its counts.
func catalogWithX(raw string) string {
	text := rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(rt.Replace(raw, "161/161 matched", "162/162 matched"), "0/161 matched", "0/162 matched"), "(34 live Rust adapters,", "(35 live Blood adapters,"), "\"total_catalog\": 161,", "\"total_catalog\": 162,"), "\"live_adapters\": 34,", "\"live_adapters\": 35,"), "\"matched\": 161,", "\"matched\": 162,"), "\"practitioner-web\": 10,", "\"practitioner-web\": 11,")
	row := "  [stackexchange] "
	record := "    {\n      \"id\": \"stackexchange\","
	return rt.Replace(rt.Replace(text, row, xSourceText+row), record, xSourceJSON+record)
}

func compareCommand(h *Host, pair Pair, label string, args []string) error {
	expected, err := run(h, pair.Reference, args)
	if err != nil {
		return err
	}
	v, _ := rt.At(args, 1)
	if v == "sources" {
		expected.Out = catalogWithX(expected.Out)
	}
	v2, err := run(h, pair.Candidate, args)
	if err != nil {
		return err
	}
	if err := same(label, v2, expected); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: " + label + "\n")); err != nil {
		return err
	}
	return nil
}

func compareLog(h *Host, pair Pair, label string, input []byte) error {
	expected, err := compact(h, pair.Reference, input)
	if err != nil {
		return err
	}
	v, err := compact(h, pair.Candidate, input)
	if err != nil {
		return err
	}
	if err := same(label, v, expected); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: " + label + "\n")); err != nil {
		return err
	}
	return nil
}

func commands(h *Host, pair Pair) error {
	if err := compareCommand(h, pair, "route usage", []string{"net", "route", "--help"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "route missing query", []string{"research", "route", "--query", "  "}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "route fallback", []string{"research", "route", "-query=trust", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "route plurals", []string{"net", "route", "--query", " Open-source Rust libraries ", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "route weak terms", []string{"net", "route", "--query", "registry version install", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "route multiple domains", []string{"research", "route", "--query", "RFC9110 cargo node python github education government policy", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "route text", []string{"research", "route", "--query", "learning outcomes and public policies"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog usage", []string{"net", "sources", "--help"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog text", []string{"research", "sources"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog JSON", []string{"net", "sources", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog university limit", []string{"research", "sources", "--university-only", "-domain=UNIVERSITY-REPO", "--limit", "3", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog filters", []string{"net", "sources", "--query", "review  Open", "--live-only", "--peer-reviewed-only", "-json=F"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog unknown option", []string{"net", "sources", "--missing"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog missing value", []string{"net", "sources", "--query", "--json"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog invalid limit", []string{"research", "sources", "--limit=-2"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "catalog invalid boolean", []string{"net", "sources", "-json=maybe"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "doctor missing root", []string{"verify-control", "doctor", "--root"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "doctor duplicate root", []string{"verify-control", "doctor", "--root", ".", "--root", "."}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "watch usage", []string{"watch-pr", "--help"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "reject invalid repo", []string{"watch-pr", "42", "-R", "-a/b", "--head", strings.Repeat("a", 40)}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "reject invalid pin", []string{"watch-pr", "42", "-R", "a/b", "--head", strings.Repeat("x", 40)}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "short version", []string{"-V"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "long version", []string{"--version"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "compact usage", []string{"compact", "--help"}); err != nil {
		return err
	}
	if err := compareCommand(h, pair, "compact invalid option", []string{"compact", "--unknown"}); err != nil {
		return err
	}
	if err := compareLog(h, pair, "empty log", []byte("")); err != nil {
		return err
	}
	if err := compareLog(h, pair, "duplicates", []byte(`a
b
ERROR
b
c`)); err != nil {
		return err
	}
	unicode := strings.Repeat("🩸", 10000)
	unicode += "\nfail\r\n"
	if err := compareLog(h, pair, "unicode", []byte(unicode)); err != nil {
		return err
	}
	invalid := []byte(nil)
	invalid = append(invalid, 255)
	if err := compareLog(h, pair, "bad UTF-8", invalid); err != nil {
		return err
	}
	var failures []string
	for i := range 40 {
		failures = append(failures, "PANIC "+strconv.Itoa(i))
	}
	panics := strings.Join(failures, "\n")
	if err := compareLog(h, pair, "many failures", []byte(panics)); err != nil {
		return err
	}
	long := strings.Repeat(" x\n", 50000)
	long += "end"
	if err := compareLog(h, pair, "multiple chunks", []byte(long)); err != nil {
		return err
	}
	return nil
}
