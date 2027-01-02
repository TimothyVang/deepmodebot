package main

import (
	"slices"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type Diagnostic struct {
	Auth            string                  `json:"auth,required"`
	Engine          string                  `json:"engine,required"`
	MissingRequired []string                `json:"missing_required,required"`
	Ready           bool                    `json:"ready,required"`
	Root            string                  `json:"root,required"`
	Tools           rt.Map[string, *string] `json:"tools,required"`
}

func discover(h *Host, tool string) *string {
	if sys.Target() != sys.Windows {
		return sys.Which(h.Env, h.Fs, tool, sys.AllowScripts)
	}
	for _, directory := range rt.Split(rt.Or(h.Env.Var("PATH"), ""), ";") {
		if directory == "" {
			continue
		}
		for _, suffix := range []string{".exe", ".cmd", ".bat", ".com", ""} {
			path := join(rt.Replace(directory, "\"", ""), tool+suffix)
			if result := rt.Try(h.Fs.Stat(path)); result.Err == nil && result.Value.Kind == sys.KindFile {
				return new(path)
			}
		}
	}
	return nil
}

func doctorRun(h *Host, exe string, args []string, empty bool) (Ran, error) {
	if !empty {
		v, err := run(h, exe, args)
		if err != nil {
			return Ran{}, err
		}
		return v, nil
	}
	env := []string{"PATH="}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if rt.AsciiLower(key) == "path" {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	cmd.Env = new(env)
	cmd.TimeoutNs = 10000000000
	v, err := execute(h, cmd)
	if err != nil {
		return Ran{}, err
	}
	return v, nil
}

func doctor(h *Host, pair Pair, label string, args []string, empty bool) error {
	expected, err := doctorRun(h, pair.Reference, args, empty)
	if err != nil {
		return err
	}
	report, err := jsonx.Decode[Diagnostic](expected.Out)
	if err != nil {
		return Failure{Message: "invalid reference doctor report"}
	}
	rustMissing := []string{}
	for _, tool := range []string{"dmb", "git", "node", "cargo"} {
		path, found := report.Tools.Get(tool)
		if !found {
			return Failure{Message: "reference doctor did not report " + tool}
		}
		if path == nil {
			rustMissing = append(rustMissing, tool)
		}
	}
	var status byte
	if len(rustMissing) != 0 {
		status = 1
	}
	if err := require(expected.Status == status && report.Ready == (status == 0) &&
		rt.Equal(report.MissingRequired, rustMissing), "reference doctor readiness or missing-tool order changed"); err != nil {
		return err
	}
	v2, _ := rt.FileNameIn(rt.HostFlavor(), pair.Candidate)
	file := rt.AsciiLower(v2)
	namedCLI := file == "dmb"+sys.ExeSuffix || file == "deepmodebot"+sys.ExeSuffix
	var compiler *string
	if empty {
		compiler = nil
	} else {
		compiler = discover(h, "blood")
	}
	if compiler == nil && sys.Target() == sys.Windows {
		local := join(report.Root, ".scratch/bin/blood.exe")
		if result := rt.Try(h.Fs.Stat(join(report.Root, "blood.cmd"))); result.Err == nil && result.Value.Kind == sys.KindFile {
			if result2 := rt.Try(h.Fs.Stat(local)); result2.Err == nil && result2.Value.Kind == sys.KindFile {
				compiler = new(local)
			}
		}
	}
	var tools rt.Map[string, *string]
	tools.Insert("blood", compiler)
	for _, key := range []string{"cargo", "dmb", "gh", "git", "node", "omp"} {
		v3, _ := report.Tools.Get(key)
		tools.Insert(key, v3)
	}
	report.Tools = tools
	if empty || discover(h, "dmb") == nil {
		var own *string
		if namedCLI {
			own = new(pair.Candidate)
		} else {
			own = nil
		}
		report.Tools.Insert("dmb", own)
	}
	report.MissingRequired = []string{}
	for _, tool := range []string{"dmb", "git", "node"} {
		v3, _ := report.Tools.Get(tool)
		if v3 == nil {
			report.MissingRequired = append(report.MissingRequired, tool)
		}
	}
	report.Ready = len(report.MissingRequired) == 0
	if empty {
		var missingValue []string
		if namedCLI {
			missingValue = []string{"git", "node"}
		} else {
			missingValue = []string{"dmb", "git", "node"}
		}
		if err := require(rt.Equal(report.MissingRequired, missingValue) && !report.Ready, "unexpected missing-tool order"); err != nil {
			return err
		}
	}
	if report.Ready {
		expected.Status = 0
	} else {
		expected.Status = 1
	}
	formatted, err := jsonx.Pretty(jsonx.Encode(report))
	if err != nil {
		return Failure{Message: "doctor JSON formatting"}
	}
	expected.Out = formatted + "\n"
	v4, err := doctorRun(h, pair.Candidate, args, empty)
	if err != nil {
		return err
	}
	if err := same(label, v4, expected); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: " + label + "\n")); err != nil {
		return err
	}
	return nil
}

func doctors(h *Host, pair Pair) error {
	if err := doctor(h, pair, "doctor", []string{"verify-control", "doctor"}, false); err != nil {
		return err
	}
	if err := doctor(h, pair, "explicit doctor root", []string{"dev", "verify-control", "doctor", "--root", "native"}, false); err != nil {
		return err
	}
	if err := doctor(h, pair, "doctor reports missing tools in requirement order", []string{"verify-control", "doctor"}, true); err != nil {
		return err
	}
	return nil
}
