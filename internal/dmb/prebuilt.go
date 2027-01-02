package dmb

import (
	"slices"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var releaseTargets []string = []string{"win32-x64", "linux-x64", "darwin-arm64"}

func prebuiltName(target string) string {
	if target == "win32-x64" {
		return "dmb.exe"
	}
	if slices.Contains(releaseTargets, target) {
		return "dmb"
	}
	return "dmb" + sys.ExeSuffix
}

func prebuiltVersion(h *Host, root string) (string, error) {
	invalid := UsageError{Message: "expected package.json with a version in the current directory"}
	raw, err := h.Fs.ReadText(nativeJoin(root, "package.json"))
	if err != nil {
		return "", invalid
	}
	pkg, err := jsonx.Parse(raw)
	if err != nil {
		return "", invalid
	}
	found := hookString(pkg, "version")
	if found == nil {
		return "", invalid
	}
	version := *found
	if rt.Trim(version) == "" {
		return "", invalid
	}
	return version, nil
}

// Foreign binaries are checked as bytes only. The target-specific build job
// runs the executable before uploading it for release assembly.
func prebuiltMarker(h *Host, source, target string) error {
	if !installPlain(h, source) || !fileExists(h, source) {
		return UsageError{Message: "missing or linked artifact " + source}
	}
	data, err := h.Fs.Read(source)
	if err != nil {
		return UsageError{Message: "cannot read " + source}
	}
	if rt.FindBytes(data, 0, len(data), []byte(runtimeMarker)) == len(data) {
		return UsageError{Message: "missing Go runtime marker for " + target}
	}
	return nil
}

func prebuiltProbe(h *Host, source string, flag, expected string) error {
	mismatch := UsageError{Message: "prebuilt binary " + flag + " mismatch"}
	cmd := sys.NewCommand(source)
	cmd.Args = []string{"--" + flag}
	cmd.TimeoutNs = 5000000000
	output, err := h.Process.Run(cmd)
	if err != nil {
		return mismatch
	}
	if rt.Trim(output.Stdout) != expected {
		return mismatch
	}
	return nil
}

func prebuiltStage(h *Host, root string, input, version string, local bool) error {
	var targets []string
	if local {
		targets = []string{installStageTarget(h)}
	} else {
		targets = slices.Clone(releaseTargets)
	}
	if slices.Contains(targets, "") {
		return UsageError{Message: "unsupported local platform"}
	}
	manifest := nativeJoin(root, "prebuilt/manifest.json")
	if !installPlain(h, manifest) {
		return UsageError{Message: "refusing linked prebuilt manifest"}
	}
	var sources rt.Map[string, string]
	for _, target := range targets {
		var source string
		if local {
			source = input
		} else {
			source = nativeJoin(input, target+"/"+prebuiltName(target))
		}
		if err := prebuiltMarker(h, source, target); err != nil {
			return err
		}
		if local {
			if err := prebuiltProbe(h, source, "runtime", runtimeMarker); err != nil {
				return err
			}
			if err := prebuiltProbe(h, source, "version", version); err != nil {
				return err
			}
		}
		sources.Insert(target, source)
	}
	var hashes rt.Map[string, jsonx.Value]
	for _, target2 := range targets {
		dir := nativeJoin(root, "prebuilt/"+target2)
		dest := nativeJoin(dir, prebuiltName(target2))
		if !installPlain(h, dest) {
			return UsageError{Message: "refusing linked prebuilt destination " + dest}
		}
		if err := h.Fs.MakeDirAll(dir); err != nil {
			return UsageError{Message: "cannot create " + dir}
		}
		source, ok := sources.Get(target2)
		if !ok {
			return UsageError{Message: "missing artifact for " + target2}
		}
		if err := installCopyBinaryFile(h, source, dest); err != nil {
			return err
		}
		v, err := installExecutableFingerprint(h, dest)
		if err != nil {
			return err
		}
		hashes.Insert(target2, cockpitStr(v))
	}
	metadata := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "version", B: cockpitStr(version)}, rt.Tuple2[string, jsonx.Value]{A: "runtime", B: cockpitStr(runtimeName)}, rt.Tuple2[string, jsonx.Value]{A: "sha256", B: rulesObj(hashes)}})
	if err := h.Fs.WriteAtomic(manifest, []byte(prettyJSON(orderedJSON(metadata))+"\n")); err != nil {
		return UsageError{Message: "cannot publish " + manifest}
	}
	return nil
}

func prebuiltPlan(version, raw string) (string, error) {
	// Only emit one line per GitHub Actions output, even for a modified manifest.
	allowed := compileRule("^[0-9]+[.][0-9]+[.][0-9]+(-[0-9A-Za-z-]+([.][0-9A-Za-z-]+)*)?([+][0-9A-Za-z-]+([.][0-9A-Za-z-]+)*)?$")
	if rt.Trim(version) != version || findRule(allowed, version, 0) == nil {
		return "", UsageError{Message: "invalid package version for release"}
	}
	invalid := UsageError{Message: "expected npm versions as a JSON array of strings"}
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	if !v.IsList() {
		return "", invalid
	}
	items := v.Items()
	publish := true
	for i := range len(items) {
		found := items[i].AsString()
		if found == nil {
			return "", invalid
		}
		entry := *found
		if entry == version {
			publish = false
		}
	}
	return "version=" + version + "\npublish=" + strconv.FormatBool(publish), nil
}

func prebuiltOutput(h *Host, root string, args []string) (string, error) {
	if args[0] == "cache" {
		v, err := cacheSource(h, args[1])
		if err != nil {
			return "", err
		}
		return v, nil
	}
	if args[0] == "pack" {
		v, err := packArchive(h, root, args)
		if err != nil {
			return "", err
		}
		return v, nil
	}
	version, err := prebuiltVersion(h, root)
	if err != nil {
		return "", err
	}
	if rt.Equal(args, []string{"version"}) {
		return version, nil
	}
	raw, err := h.Fs.ReadText(args[1])
	if err != nil {
		return "", UsageError{Message: "cannot read npm versions file"}
	}
	v2, err := prebuiltPlan(version, raw)
	if err != nil {
		return "", err
	}
	return v2, nil
}

func prebuiltRun(h *Host, root string, args []string) error {
	if rt.Equal(args, []string{"verify"}) {
		version, err := prebuiltVersion(h, root)
		if err != nil {
			return err
		}
		for _, target := range releaseTargets {
			v, err := installPrebuilt(h, root, version, target)
			if err != nil {
				return err
			}
			if v == nil {
				return UsageError{Message: "missing manifest or prebuilt runtime mismatch"}
			}
		}
		return nil
	}
	if len(args) != 2 || !ciIn([]string{"stage", "stage-local"}, args[0]) || args[1] == "" {
		return UsageError{Message: "usage: dmb prebuilt stage <artifact-directory> | stage-local <executable> | verify | version | release-plan <versions.json> | pack NEW_DIR [--staged] | cache TARGET_DIR"}
	}
	v2 := wsAbsolute(h, args[1])
	v, err := prebuiltVersion(h, root)
	if err != nil {
		return err
	}
	if err := prebuiltStage(h, root, v2, v, args[0] == "stage-local"); err != nil {
		return err
	}
	return nil
}

func prebuiltCLI(h *Host, args []string) byte {
	v, _ := rt.At(args, 0)
	if v == "pack" || rt.Equal(args, []string{"version"}) || len(args) == 2 && ciIn([]string{"release-plan", "cache"}, args[0]) && !(args[1] == "") {
		output, err := prebuiltOutput(h, wsAbsolute(h, "."), args)
		if err != nil {
			failure := err.(UsageError)
			h.Stdio.Eprintln("deepmodebot: " + failure.Message)
			return 1
		}
		if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
			return 1
		}
		return 0
	}
	if err := prebuiltRun(h, wsAbsolute(h, "."), args); err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("deepmodebot: " + failure.Message)
		return 1
	}
	return 0
}
