package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type GhuOptions struct {
	Target string
	Prefix *string
	Source *string
	Dry    bool
	JSON   bool
}

func ghuOptions(rest []string) (GhuOptions, error) {
	opts := GhuOptions{}
	i := 0
	for i < len(rest) {
		flag := rest[i]
		i++
		if flag == "--dry-run" {
			opts.Dry = true
			continue
		}
		if flag == "--json" {
			opts.JSON = true
			continue
		}
		if i == len(rest) || !ciIn([]string{"--target", "--repo", "--source", "--prefix"}, flag) {
			return GhuOptions{}, UsageError{Message: "bot update: unknown argument " + simDebug(flag)}
		}
		if flag == "--prefix" {
			opts.Prefix = new(rest[i])
		} else if flag == "--source" {
			opts.Source = new(rest[i])
		} else {
			opts.Target = rest[i]
		}
		i++
	}
	return opts, nil
}

func ghuSource(h *Host, cache string, src *string) (GhuSource, error) {
	if src != nil {
		result, err := ghuGit(h, *src, []string{"rev-parse", "HEAD"}, false, false)
		if err != nil {
			return GhuSource{}, err
		}
		sha := rt.Trim(rt.Lossy(result.Stdout))
		if result.Status != sys.ExitCode(0) || !rvHexID(cockpitStr(sha), []int32{40}) {
			stderr := rt.Trim(rt.Lossy(result.Stderr))
			return GhuSource{}, UsageError{Message: "failed reading HEAD from --source " + *src + ": " + stderr}
		}
		return GhuSource{Path: *src, Sha: sha}, nil
	}
	mirror := nativeJoin(cache, "canonical.git")
	if ghuLinked(h, mirror) {
		return GhuSource{}, UsageError{Message: "linked canonical mirror; preserved"}
	}
	exists := wsIsDir(h, mirror)
	if !exists {
		if err := f2pMkdir(h, cache); err != nil {
			return GhuSource{}, err
		}
	}
	var dir string
	if exists {
		dir = mirror
	} else {
		dir = cache
	}
	var args []string
	if exists {
		args = []string{"fetch", "--no-tags", ghuCanonicalValue, "+refs/heads/main:refs/heads/main"}
	} else {
		args = []string{"clone", "--bare", "--single-branch", "--branch", "main", ghuCanonicalValue, "canonical.git"}
	}
	if _, err := ghuGit(h, dir, args, true, false); err != nil {
		failure := err.(UsageError)
		return GhuSource{}, UsageError{Message: "failed fetching canonical source: " + failure.Message}
	}
	sha, _ := ghuText(h, mirror, []string{"rev-parse", "refs/heads/main"})
	if !rvHexID(cockpitStr(sha), []int32{40}) {
		return GhuSource{}, UsageError{Message: "failed resolving canonical main SHA"}
	}
	return GhuSource{Path: mirror, Sha: sha}, nil
}

func ghuOutput(h *Host, data jsonx.Value) error {
	if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(data)) + "\n")); err != nil {
		return err
	}
	return nil
}

func ghbUpdate(h *Host, workDir string, rest []string) (byte, error) {
	opts, err := ghuOptions(rest)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	if opts.Target == "" {
		errValue := "bot update: specify --target <dir> (or --repo <dir>) [--prefix <subdir>] [--source <canonical-repo>] [--dry-run] [--json]"
		if opts.JSON {
			if err := ghuOutput(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(errValue)}, rt.Tuple2[string, jsonx.Value]{A: "canonical", B: cockpitStr(ghuCanonicalValue)}})); err != nil {
				return 0, err
			}
		} else {
			h.Stdio.Eprintln(errValue)
		}
		return 2, nil
	}
	source, err := ghuSource(h, workDir, opts.Source)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("bot update: " + failure.Message)
		return 1, nil
	}
	result, err := func() (GhuResult, error) {
		if opts.Prefix != nil {
			v, err := ghuCopy(h, opts.Target, *opts.Prefix, source, workDir, opts.Dry)
			if err != nil {
				return GhuResult{}, err
			}
			return v, nil
		}
		v2, err := ghuCheckout(h, opts.Target, source, opts.Dry)
		if err != nil {
			return GhuResult{}, err
		}
		return v2, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		if opts.JSON {
			if err := ghuOutput(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(false)}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(failure.Message)}, rt.Tuple2[string, jsonx.Value]{A: "target", B: cockpitStr(opts.Target)}})); err != nil {
				return 0, err
			}
		} else {
			h.Stdio.Eprintln("bot update: " + failure.Message)
		}
		return 1, nil
	}
	if opts.JSON {
		if err := ghuOutput(h, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "ok", B: jsonx.Bool(true)}, rt.Tuple2[string, jsonx.Value]{A: "action", B: cockpitStr(result.Action)}, rt.Tuple2[string, jsonx.Value]{A: "dry_run", B: jsonx.Bool(opts.Dry)}, rt.Tuple2[string, jsonx.Value]{A: "target", B: cockpitStr(opts.Target)}, rt.Tuple2[string, jsonx.Value]{A: "record", B: result.Record}})); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("bot update: " + result.Action + " (" + opts.Target + ")\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
