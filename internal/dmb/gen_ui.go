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

type GenSurface struct {
	Valid          bool   `json:"valid"`
	Protocol       string `json:"protocol"`
	Version        string `json:"version"`
	SurfaceID      string `json:"surface_id,required"`
	Slug           string `json:"slug,required"`
	ComponentCount int64  `json:"component_count,required"`
	A2uiPath       string `json:"a2ui_path,required"`
	HTMLPath       string `json:"html_path,required"`
	HTMLUri        string `json:"html_uri,required"`
	OpenedBrowser  bool   `json:"opened_browser,required"`
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *GenSurface) SetDefaults() {
	v.Valid = true
	v.Protocol = "A2UI"
	v.Version = "1.0"
}

func genUri(path string) string {
	raw := rt.Replace(path, "\\", "/")
	var v string
	if strings.HasPrefix(raw, "//") {
		v = "file:"
	} else if strings.HasPrefix(raw, "/") {
		v = "file://"
	} else {
		v = "file:///"
	}
	var uri strings.Builder
	uri.WriteString(v)
	digits := "0123456789ABCDEF"
	for i := range len(raw) {
		n := int(raw[i])
		if n <= 32 || n >= 127 || n == 34 || n == 35 || n == 37 || n == 60 || n == 62 || n == 63 || n == 96 || n == 123 || n == 125 {
			a := n / 16
			b := n % 16
			uri.WriteString("%" + digits[a:a+1] + digits[b:b+1])
		} else {
			uri.WriteString(raw[i : i+1])
		}
	}
	return uri.String()
}

func genOpen(h *Host, path, uri string) bool {
	win := sys.Target() == sys.Windows
	var v string
	if win {
		v = "rundll32.exe"
	} else if sys.Target() == sys.MacOS {
		v = "open"
	} else {
		v = "xdg-open"
	}
	cmd := sys.NewCommand(v)
	if win {
		cmd.Args = []string{"url.dll,FileProtocolHandler", path}
	} else {
		cmd.Args = []string{uri}
	}
	output, err := h.Process.Run(cmd)
	if err != nil {
		return false
	}
	return output.Status == sys.ExitCode(0)
}

func genHTML(template string, title, json string) (string, error) {
	safe := rt.Replace(rt.Replace(rt.Replace(rt.Replace(title, "&", "&amp;"), "<", "&lt;"), ">", "&gt;"), "\"", "&quot;")
	data := rt.Replace(rt.Replace(rt.Replace(json, "<", "\\u003c"), "\u2028", "\\u2028"), "\u2029", "\\u2029")
	parts := rt.Split(template, "__A2UI_JSON__")
	if len(parts) != 2 {
		return "", DbError{Message: "invalid A2UI HTML template"}
	}
	head := rt.Replace(parts[0], "__PAGE_TITLE__", safe)
	return head + data + parts[1], nil
}

func genCheck(h *Host, path, root string) error {
	if cqSymlink(h, path) {
		return DbError{Message: "refusing symlink path: " + path}
	}
	v, _ := inside(h, path, root)
	if !v {
		return DbError{Message: "path " + path + " escapes project root " + root}
	}
	return nil
}

// Only prune generated pairs. Keep unrelated files and linked directories intact.
func genPrune(h *Host, base, active string) {
	var dirs []WsGoalFile
	v, _ := h.Fs.List(base)
	for _, entry := range v {
		if entry.Kind != sys.KindDir {
			continue
		}
		path := nativeJoin(base, entry.Name)
		ok := path == active || cqSymlink(h, path)
		if !ok {
			v2, _ := inside(h, path, base)
			ok = !v2
		}
		if ok {
			continue
		}
		entries, err := h.Fs.List(path)
		if err != nil {
			continue
		}
		if len(entries) != 2 || !fileExists(h, nativeJoin(path, "surface.a2ui.json")) || !fileExists(h, nativeJoin(path, "index.html")) {
			continue
		}
		meta, err := h.Fs.Stat(path)
		if err != nil {
			continue
		}
		dirs = append(dirs, WsGoalFile{Path: path, Modified: meta.Modified.Ns})
	}
	if len(dirs) < 8 {
		return
	}
	slices.SortStableFunc(dirs, wsGoalOrder)
	for i := range len(dirs) - 7 {
		path := dirs[i].Path
		if !cqSymlink(h, path) {
			v2, _ := inside(h, path, base)
			if v2 {
				_ = h.Fs.RemoveTree(path)
			}
		}
	}
}

func genWrite(h *Host, root, slug string, spec jsonx.Value, open bool) (GenSurface, error) {
	clean := a2uiSlug(slug)
	scratch := nativeJoin(root, ".scratch")
	base := nativeJoin(scratch, "gen-ui")
	dir := nativeJoin(base, clean)
	for _, path := range []string{scratch, base, dir} {
		if err := genCheck(h, path, root); err != nil {
			return GenSurface{}, err
		}
	}
	id := "deepmodebot-" + clean + "-surface"
	bundle := a2uiCompile(h, spec, id)
	check := a2uiValidate(bundle)
	if !mcpBool(check, "valid") {
		v, _ := check.Get("errors")
		errorsValue := orderedJSON(v)
		return GenSurface{}, DbError{Message: "generated A2UI bundle failed validation: " + errorsValue}
	}
	a2ui := nativeJoin(dir, "surface.a2ui.json")
	html := nativeJoin(dir, "index.html")
	if err := genCheck(h, a2ui, dir); err != nil {
		return GenSurface{}, err
	}
	if err := genCheck(h, html, dir); err != nil {
		return GenSurface{}, err
	}
	json := prettyJSON(orderedJSON(bundle))
	title := boardDisplay(spec, "title", "")
	if title == "" {
		title = "Deepmodebot Visual Cockpit"
	}
	template, err := packageAsset(h, "native/data/gen_ui_template.html")
	if err != nil {
		return GenSurface{}, err
	}
	page, err := genHTML(template, title, json)
	if err != nil {
		return GenSurface{}, err
	}
	if err := setupWrite(h, a2ui, json+"\n"); err != nil {
		return GenSurface{}, err
	}
	if err := setupWrite(h, html, page); err != nil {
		return GenSurface{}, err
	}
	genPrune(h, base, dir)
	uri := genUri(html)
	opened := open && genOpen(h, html, uri)
	return GenSurface{
		SurfaceID:      id,
		Slug:           clean,
		ComponentCount: boardRenderScore(check, "component_count"),
		A2uiPath:       a2ui,
		HTMLPath:       html,
		HTMLUri:        uri,
		OpenedBrowser:  opened,
		Valid:          true,
		Protocol:       "A2UI",
		Version:        "1.0",
	}, nil
}

type GenOptions struct {
	Cmd   string
	Root  *string
	Slug  *string
	File  *string
	Base  *string
	Limit int
	Open  bool
	JSON  bool
	Stdin bool
}

func genRequired(opts GenOptions, cmd string, validate bool) error {
	if validate && opts.File == nil {
		return DbError{Message: "gen-ui " + cmd + " requires --file"}
	}
	if cmd == "render" && (opts.Root == nil || opts.Slug == nil) {
		return DbError{Message: "gen-ui render requires --root and --slug"}
	}
	if !validate && opts.Root == nil {
		return DbError{Message: "gen-ui " + cmd + " requires --root"}
	}
	return nil
}

func genCheckFlag(cmd, flag string, validate, grill bool) error {
	if !(!validate && ciIn([]string{"--root", "--slug"}, flag) || (validate || cmd == "render") && flag == "--file" || grill && ciIn([]string{"--spec-file", "--base"}, flag) || cmd == "from-suggest" && flag == "--limit") {
		return DbError{Message: "gen-ui " + cmd + ": unknown arg " + simDebug(flag)}
	}
	return nil
}

func genOptions(args []string) (GenOptions, error) {
	first, ok := rt.At(args, 0)
	if !ok {
		return GenOptions{}, DbError{Message: "usage: " + genHelp + " ..."}
	}
	var cmd string
	if first == "validate" {
		cmd = "validate-a2ui"
	} else {
		cmd = first
	}
	validate := cmd == "validate-a2ui"
	grill := cmd == "from-grill"
	if !validate && !grill && cmd != "render" && cmd != "from-suggest" {
		return GenOptions{}, DbError{Message: "gen-ui: unknown subcommand " + simDebug(cmd)}
	}
	opts := GenOptions{Cmd: cmd}
	i := 1
	for i < len(args) {
		flag := args[i]
		i++
		if flag == "--json" {
			opts.JSON = true
			continue
		}
		if !validate && flag == "--open" {
			opts.Open = true
			continue
		}
		if grill && flag == "--spec-stdin" || cmd == "render" && flag == "--stdin" {
			opts.Stdin = true
			continue
		}
		if validate && !strings.HasPrefix(flag, "--") && opts.File == nil {
			opts.File = new(flag)
			continue
		}
		if err := genCheckFlag(cmd, flag, validate, grill); err != nil {
			return GenOptions{}, err
		}
		value, ok2 := rt.At(args, i)
		if !ok2 {
			return GenOptions{}, DbError{Message: "missing value for " + flag}
		}
		i++
		switch flag {
		case "--root":
			opts.Root = new(value)
		case "--slug":
			opts.Slug = new(value)
		case "--base":
			opts.Base = new(value)
		case "--limit":
			v, err := rt.ParseCount(value)
			if err != nil {
				return GenOptions{}, DbError{Message: "invalid --limit"}
			}
			opts.Limit = v
		default:
			opts.File = new(value)
		}
	}
	if err := genRequired(opts, cmd, validate); err != nil {
		return GenOptions{}, err
	}
	return opts, nil
}

func genInput(h *Host, opts GenOptions) (jsonx.Value, error) {
	grill := opts.Cmd == "from-grill"
	stdin := opts.File == nil || grill && opts.Stdin
	raw := ""
	if stdin {
		bytesValue, err := h.Stdio.ReadAll(math.MaxInt)
		if err != nil {
			return jsonx.Value{}, DbError{Message: "failed to read stdin"}
		}
		v, err := rt.Text(bytesValue)
		if err != nil {
			return jsonx.Value{}, DbError{Message: "failed to read stdin: stream did not contain valid UTF-8"}
		}
		raw = v
	} else {
		path := rt.Or(opts.File, "")
		v, err := devRead(h, path)
		if err != nil {
			failure := err.(DbError)
			if opts.Cmd == "render" {
				return jsonx.Value{}, DbError{Message: "failed to read " + failure.Message}
			}
			why := rt.Replace(failure.Message, path+": ", "")
			if grill {
				return jsonx.Value{}, DbError{Message: "invalid spec file: " + why}
			}
			return jsonx.Value{}, DbError{Message: why}
		}
		raw = v
	}
	v2, err := jsonx.Parse(raw)
	if err != nil {
		bad := err.(jsonx.Bad)
		var label string
		if grill {
			if stdin {
				label = "spec stdin"
			} else {
				label = "spec file"
			}
		} else if opts.Cmd == "render" {
			label = "JSON spec"
		} else {
			label = "JSON"
		}
		return jsonx.Value{}, DbError{Message: "invalid " + label + ": " + guardJSONError(raw, bad)}
	}
	return v2, nil
}

func genBuild(h *Host, opts GenOptions) (GenSurface, error) {
	path := rt.Or(opts.Root, ".")
	if opts.Cmd == "from-suggest" {
		report, err := suggestPrompts(h, path, opts.Limit)
		if err != nil {
			return GenSurface{}, err
		}
		v, err := jsonx.Parse(jsonx.Encode(report))
		if err != nil {
			v = jsonx.Value{}
		}
		spec := a2uiSuggestSpec(v)
		v2, err := genWrite(h, report.Root, rt.Or(opts.Slug, "suggest"), spec, opts.Open)
		if err != nil {
			return GenSurface{}, err
		}
		return v2, nil
	}
	var custom *jsonx.Value
	if opts.Cmd == "render" || opts.File != nil || opts.Stdin {
		v, err := genInput(h, opts)
		if err != nil {
			return GenSurface{}, err
		}
		custom = new(v)
	}
	root, err := quotaRoot(h, path)
	if err != nil {
		failure := err.(UsageError)
		return GenSurface{}, DbError{Message: failure.Message}
	}
	var spec jsonx.Value
	if opts.Cmd == "render" {
		found := custom
		if found == nil {
			found = new(jsonx.Value{})
		}
		spec = *found
	} else {
		v2, err := a2uiGrillSpec(h, root, opts.Base, custom)
		if err != nil {
			return GenSurface{}, err
		}
		spec = v2
	}
	v3, err := genWrite(h, root, rt.Or(opts.Slug, "grill"), spec, opts.Open)
	if err != nil {
		return GenSurface{}, err
	}
	return v3, nil
}

const genHelp string = "gen-ui <from-suggest|from-grill|render|validate-a2ui>"

func genCLI(h *Host, args []string) (byte, error) {
	v2 := []string{"help", "-h", "--help"}
	v, _ := rt.At(args, 0)
	if ciIn(v2, v) {
		if err := h.Stdio.Write([]byte(genHelp + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	opts, err := genOptions(args)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln(failure.Message)
		return 2, nil
	}
	if opts.Cmd == "validate-a2ui" {
		bundle, err := genInput(h, opts)
		if err != nil {
			failure := err.(DbError)
			h.Stdio.Eprintln("gen-ui validate-a2ui: " + failure.Message)
			return 2, nil
		}
		report := a2uiValidate(bundle)
		ok2 := mcpBool(report, "valid")
		if opts.JSON {
			if err := h.Stdio.Write([]byte(prettyJSON(orderedJSON(report)) + "\n")); err != nil {
				return 0, err
			}
		} else if ok2 {
			id := boardDisplay(report, "surface_id", "")
			n := boardRenderScore(report, "component_count")
			if err := h.Stdio.Write([]byte("OK (" + strconv.FormatInt(n, 10) + " components on " + id + ")\n")); err != nil {
				return 0, err
			}
		} else {
			for _, errorValue := range visualStrings(report, "errors") {
				h.Stdio.Eprintln("ERROR: " + errorValue)
			}
		}
		if ok2 {
			return 0, nil
		}
		return 2, nil
	}
	surface, err := genBuild(h, opts)
	if err != nil {
		failure := err.(DbError)
		h.Stdio.Eprintln("gen-ui " + opts.Cmd + ": " + failure.Message)
		return 2, nil
	}
	var out string
	if opts.JSON {
		v3, err := jsonx.Parse(jsonx.Encode(surface))
		if err != nil {
			v3 = jsonx.Value{}
		}
		out = prettyJSON(orderedJSON(v3))
	} else {
		out = "A2UI 1.0 surface: " + surface.A2uiPath + "\nInteractive HTML: " + surface.HTMLPath
	}
	if err := h.Stdio.Write([]byte(out + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
