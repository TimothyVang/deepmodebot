package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const brandMark string = "brand/.whitelabel-build"

const brandMarkText string = "Built by dmb whitelabel. A rebuild into this folder replaces everything in it except .git.\n"

type BrandResult struct {
	Mode         string   `json:"mode,required"`
	Src          string   `json:"src,required"`
	Out          string   `json:"out,required"`
	FilesPlanned int      `json:"files_planned,required"`
	RenamedPaths int      `json:"renamed_paths,required"`
	Leftovers    []string `json:"leftovers"`
}

type BrandOptions struct {
	Src   *string
	Out   *string
	Brand *string
	Check bool
	Dry   bool
	Media bool
	JSON  bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *BrandOptions) SetDefaults() {
	v.Media = true
}

func brandOptions(args []string) *BrandOptions {
	opts := BrandOptions{Media: true}
	i := 0
	for i < len(args) {
		flag := args[i]
		i++
		switch flag {
		case "-h", "--help":
			return nil
		case "--brand", "--out", "--src":
			if i == len(args) {
				continue
			}
			if flag == "--brand" {
				opts.Brand = new(args[i])
			} else if flag == "--out" {
				opts.Out = new(args[i])
			} else {
				opts.Src = new(args[i])
			}
			i++
		case "--dry-run":
			opts.Dry = true
		case "--check":
			opts.Check = true
		case "--apply":
			opts.Check = false
			opts.Dry = false
		case "--no-media", "--no-check":
			opts.Media = false
		case "--json":
			opts.JSON = true
		default:
		}
	}
	return new(opts)
}

func brandPrepare(h *Host, out, root string) error {
	scratch := nativeJoin(root, ".scratch")
	v, err := inside(h, root, out)
	if err != nil {
		v = true
	}
	ok3 := v
	if !ok3 {
		v2, err := inside(h, out, root)
		if err != nil {
			v2 = true
		}
		ok2 := v2
		if ok2 {
			ok := cqSymlink(h, scratch)
			if !ok {
				v3, _ := inside(h, out, scratch)
				ok = !v3
			}
			ok2 = ok
		}
		ok3 = ok2
	}
	if ok3 {
		return DbError{Message: "--out " + out + ": pick a folder outside the source repo (or under its .scratch/)"}
	}
	return brandPrepareOut(h, out)
}

func brandPrepareOut(h *Host, out string) error {
	mark := nativeJoin(out, brandMark)
	v4, _ := h.Fs.Exists(out)
	if v4 {
		entries, err := h.Fs.List(out)
		if err != nil {
			failure := err.(sys.IoError)
			return DbError{Message: "cannot read " + out + ": " + gateMapError(failure.Kind)}
		}
		ok4 := !cqSymlink(h, nativeJoin(out, "brand")) && !cqSymlink(h, mark)
		if ok4 {
			v5, _ := h.Fs.ReadText(mark)
			ok4 = rt.Replace(v5, "\r\n", "\n") == brandMarkText
		}
		owned := ok4
		for _, entry := range entries {
			if entry.Name == ".git" {
				continue
			}
			if !owned {
				return DbError{Message: "--out " + out + ": not empty and not an earlier build (no " + brandMark + "); pick an empty folder"}
			}
			path := nativeJoin(out, entry.Name)
			if err := brandRemoveEntry(h, path); err != nil {
				failure := err.(sys.IoError)
				return DbError{Message: "cannot remove " + path + ": " + gateMapError(failure.Kind)}
			}
		}
	}
	if err := setupWrite(h, mark, brandMarkText); err != nil {
		return err
	}
	return nil
}

func brandRemoveEntry(h *Host, path string) error {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return err
	}
	if info.Kind == sys.KindDir {
		return h.Fs.RemoveTree(path)
	}
	return h.Fs.Remove(path)
}

func brandTargets(h *Host, root, out string, rb Rebrand) (rt.Map[string, string], int, error) {
	var targets rt.Map[string, string]
	renamed := 0
	for _, rel := range repoCheckFiles(h, root) {
		if strings.HasPrefix(rel, "docs/images/pr-19-thread.gif") || strings.HasPrefix(rel, "docs/images/rebrand-") {
			continue
		}
		v, err := inside(h, nativeJoin(root, rel), out)
		if err != nil {
			v = true
		}
		if v {
			continue
		}
		var name string
		if strings.HasPrefix(rel, "docs/evidence/") {
			name = rel
		} else {
			name = rebrandPath(rb, rel)
		}
		if name != rel {
			renamed++
		}
		for _, part := range rt.Split(rt.Replace(name, "\\", "/"), "/") {
			if part == ".." || part == "." || part == "" || strings.Contains(part, ":") || rt.AsciiLower(part) == ".git" {
				return rt.Map[string, string]{}, 0, DbError{Message: "unsafe output path " + name}
			}
		}
		v2, v3 := targets.Get(name)
		if result := rt.TryOK(v2, v3, rt.NotFound{}); result.Err == nil {
			return rt.Map[string, string]{}, 0, DbError{Message: rel + " and " + result.Value + " both become " + name}
		}
		targets.Insert(name, rel)
	}
	return targets, renamed, nil
}

func brandWriteBytes(h *Host, path string, data []byte) error {
	if err := func() error {
		if result := rt.Try(rt.ParentPathIn(rt.HostFlavor(), path)); result.Err == nil {
			if err := h.Fs.MakeDirAll(result.Value); err != nil {
				return err
			}
		}
		if err := h.Fs.WriteAtomic(path, data); err != nil {
			return err
		}
		return nil
	}(); err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: "write failed for " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func brandCopy(h *Host, rb Rebrand, result BrandResult, targets rt.Map[string, string]) error {
	names := slices.Clone(targets.Keys())
	slices.SortStableFunc(names, gatePathOrder)
	for _, name := range names {
		rel, ok := targets.Get(name)
		if !ok {
			continue
		}
		data, err := devBytes(h, nativeJoin(result.Src, rel))
		if err != nil {
			return err
		}
		dest := nativeJoin(result.Out, name)
		if !brandLegal(rel) && !strings.HasPrefix(rel, "docs/evidence/") && !slices.Contains(data, 0) {
			if result2 := rt.Try(rt.Text(data)); result2.Err == nil {
				if err := setupWrite(h, dest, rebrandFile(rb, rel, result2.Value)); err != nil {
					return err
				}
				continue
			}
		}
		if err := brandWriteBytes(h, dest, data); err != nil {
			return err
		}
	}
	return nil
}

func brandPublish(h *Host, result BrandResult, rb Rebrand, file string, targets rt.Map[string, string], media bool) error {
	v2 := rt.HostFlavor()
	v, err := boardReal(h, file)
	if err != nil {
		return err
	}
	dir, err := rt.ParentPathIn(v2, v)
	if err != nil {
		dir = "."
	}
	dst := rb.Dst
	logo, err := devBytes(h, nativeJoin(dir, dst.Logo))
	if err != nil {
		return err
	}
	icon, err := devBytes(h, nativeJoin(dir, dst.Favicon))
	if err != nil {
		return err
	}
	out := result.Out
	if err := brandPrepare(h, out, result.Src); err != nil {
		return err
	}
	if err := brandCopy(h, rb, result, targets); err != nil {
		return err
	}
	if err := brandCredits(h, rb.Src, dst, result.Src, out); err != nil {
		return err
	}
	dst.Logo = "logo.svg"
	dst.Favicon = "favicon.svg"
	v3, err := jsonx.Parse(jsonx.Encode(dst))
	if err != nil {
		v3 = jsonx.Value{}
	}
	spec := orderedJSON(v3)
	if err := setupWrite(h, nativeJoin(out, "brand/brand.json"), prettyJSON(spec)+"\n"); err != nil {
		return err
	}
	if err := brandWriteBytes(h, nativeJoin(out, "brand/logo.svg"), logo); err != nil {
		return err
	}
	if err := brandWriteBytes(h, nativeJoin(out, "brand/favicon.svg"), icon); err != nil {
		return err
	}
	if err := brandManifests(h, out, dst); err != nil {
		return err
	}
	if err := brandCheckLd(h, out); err != nil {
		return err
	}
	if wsIsDir(h, nativeJoin(out, "docs")) {
		// Partial source trees may omit the optional documentation inputs.
		if fileExists(h, nativeJoin(out, "README.md")) {
			if _, _, _, err := llmsBuild(h, out, dst, true); err != nil {
			}
		}
		if media {
			if _, err := brandMedia(h, dst, out, false); err != nil {
				return err
			}
		}
	}
	return nil
}

func brandBuild(h *Host, opts BrandOptions, root string) (BrandResult, error) {
	if opts.Out == nil || opts.Brand == nil {
		return BrandResult{}, DbError{Message: "--brand FILE and --out DIR are required"}
	}
	src, err := brandSpec(h, nativeJoin(root, "brand/brand.json"))
	if err != nil {
		return BrandResult{}, err
	}
	file := rt.Or(opts.Brand, "")
	dst, err := brandSpec(h, file)
	if err != nil {
		return BrandResult{}, err
	}
	if err := brandValidateDst(src, dst); err != nil {
		return BrandResult{}, err
	}
	rb := rebrandNew(src, dst)
	raw := rt.Or(opts.Out, "")
	out, err := boardReal(h, raw)
	if err != nil {
		return BrandResult{}, err
	}
	targets, renamed, err := brandTargets(h, root, out, rb)
	if err != nil {
		return BrandResult{}, err
	}
	var v string
	if opts.Dry {
		v = "dry-run"
	} else {
		v = "apply"
	}
	result := BrandResult{Mode: v, Src: root, Out: out, FilesPlanned: targets.Len(), RenamedPaths: renamed}
	if !opts.Dry {
		if raw == "" || cqSymlink(h, raw) {
			return BrandResult{}, DbError{Message: "refusing output " + raw}
		}
		if err := brandPublish(h, result, rb, file, targets, opts.Media); err != nil {
			return BrandResult{}, err
		}
		result.Leftovers = brandLeftovers(h, out, src)
	}
	return result, nil
}

func whitelabelCLI(h *Host, args []string) (byte, error) {
	found := brandOptions(args)
	if found == nil {
		if err := h.Stdio.Write([]byte("Usage: dmb whitelabel --brand FILE --out DIR [--src DIR] [--dry-run | --check | --apply] [--no-media] [--json]\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts := *found
	root := devRoot(h, opts.Src)
	if opts.Check {
		target := rt.Or(opts.Out, root)
		src, err := brandSpec(h, nativeJoin(root, "brand/brand.json"))
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("whitelabel --check: " + failure.Message)
			return 2, nil
		}
		left := brandLeftovers(h, target, src)
		ok := len(left) == 0
		var body string
		if opts.JSON {
			body = prettyJSON("{\"leftovers\":" + jsonx.Encode(left) + ",\"ok\":" + strconv.FormatBool(ok) + "}")
		} else if ok {
			body = "OK: 0 leftovers in " + target
		} else {
			body = strings.Join(left, "\n")
		}
		if err := h.Stdio.Write([]byte(body + "\n")); err != nil {
			return 0, err
		}
		if ok {
			return 0, nil
		}
		return 1, nil
	}
	res, err := brandBuild(h, opts, root)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("whitelabel: " + failure.Message)
		return 2, nil
	}
	if opts.JSON {
		if err := h.Stdio.Write([]byte(prettyJSON(jsonx.Encode(res)) + "\n")); err != nil {
			return 0, err
		}
	} else if len(res.Leftovers) == 0 {
		if err := h.Stdio.Write([]byte("OK (" + res.Mode + "): " + res.Out + " (" + strconv.Itoa(res.FilesPlanned) + " files, " + strconv.Itoa(res.RenamedPaths) + " renamed paths, 0 leftovers)\n")); err != nil {
			return 0, err
		}
	} else {
		body2 := strings.Join(res.Leftovers, "\n")
		if err := h.Stdio.Write([]byte(body2 + "\n")); err != nil {
			return 0, err
		}
		h.Stdio.Eprintln("FAILED: " + strconv.Itoa(len(res.Leftovers)) + " leftover(s) of the source brand")
	}
	if len(res.Leftovers) == 0 {
		return 0, nil
	}
	return 1, nil
}
