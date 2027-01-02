package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

var motionExts []string = []string{"ts", "tsx", "js", "jsx", "mjs", "cjs", "css", "scss", "py"}

const motionUsage string = "Usage: dmb gate motion [init|scan] [PATH] [--root DIR] [--files PATH...] [--fail-on-p1] [--overwrite] [--json]"

// Preserve positions in block comments and ignore comment markers in strings and URLs.
func gateCopyString(b byte, out *[]byte, escaped *bool, quote *byte) {
	*out = append(*out, b)
	if *escaped {
		*escaped = false
	} else if b == 92 {
		*escaped = true
	} else if b == *quote || b == 10 && *quote != 96 {
		*quote = 0
	}
}

func gateStripLine(text string, i *int, padLine bool, out *[]byte) {
	for *i < len(text) && text[*i] != 10 {
		if padLine {
			*out = append(*out, 32)
		}
		*i++
	}
}

func gateOpensString(text string, i int, b byte) bool {
	return b == 34 || b == 96 || b == 39 && (i == 0 || !rt.IsASCIIAlnum(text[i-1]))
}

func gateCSource(text string, stripLine, padLine bool) string {
	out := []byte(nil)
	block := false
	var quote byte
	escaped := false
	i := 0
	for i < len(text) {
		b := text[i]
		var next byte
		if i+1 < len(text) {
			next = text[i+1]
		} else {
			next = 0
		}
		if block {
			if b == 42 && next == 47 {
				block = false
				out = append(out, 32)
				i++
			}
			v := gateCBlank(b)
			out = append(out, v)
		} else if quote != 0 {
			gateCopyString(b, &out, &escaped, &quote)
		} else if b == 47 && next == 42 {
			block = true
			out = append(out, 32)
			out = append(out, 32)
			i++
		} else {
			if stripLine && b == 47 && next == 47 && (i == 0 || text[i-1] != 58) {
				gateStripLine(text, &i, padLine, &out)
				continue
			}
			if gateOpensString(text, i, b) {
				quote = b
			}
			out = append(out, b)
		}
		i++
	}
	v, _ := rt.Text(out)
	return v
}

func gateCBlank(b byte) byte {
	var v byte
	if b == 10 {
		v = 10
	} else {
		v = 32
	}
	return v
}

func motionRegular(h *Host, path string) bool {
	meta, err := h.Fs.Stat(path)
	if err != nil {
		return false
	}
	return meta.Kind == sys.KindFile
}

func motionHasStoryboard(h *Host, root string) bool {
	for _, rel := range []string{"STORYBOARD.md", "docs/STORYBOARD.md", ".deepmodebot/storyboard.md", "MOTION_SPEC.md", "docs/MOTION_SPEC.md", ".deepmodebot/motion-spec.md"} {
		if motionRegular(h, nativeJoin(root, rel)) {
			return true
		}
	}
	return false
}

func motionRemotion(text string) bool {
	return strings.Contains(text, "from 'remotion'") || strings.Contains(text, "from \"remotion\"") || strings.Contains(text, "@remotion/") || strings.Contains(text, "useCurrentFrame(")
}

func motionExcluded(low string) bool {
	return strings.Contains(low, "/tests/") || strings.Contains(low, "/__tests__/") || strings.Contains(low, "/fixtures/") || strings.HasPrefix(low, "tests/") || strings.HasPrefix(low, "evals/") || strings.HasPrefix(low, "plugins/deepmodebot/")
}

func motionIsGraphics(rel, text string) bool {
	low := rt.AsciiLower(rt.Replace(rel, "\\", "/"))
	if motionExcluded(low) || strings.HasSuffix(low, ".py") {
		return false
	}
	return motionRemotion(text) || strings.Contains(text, "@react-three/rapier") || strings.Contains(text, "@react-three/postprocessing") || strings.Contains(text, "p5.brush") || strings.Contains(text, "pixelfx") || strings.Contains(text, "hyperframes") || strings.Contains(text, "boilSeed(") || strings.Contains(text, "beatF(") || strings.HasPrefix(low, "remotion/") || strings.Contains(low, "/remotion/") || strings.HasPrefix(low, "compositions/") || strings.Contains(low, "/compositions/")
}

func motionCSS(line string) bool {
	low := rt.AsciiLower(line)
	for _, token := range []string{"@keyframes", "transitionproperty", "transition-all", "transition-transform", "transition-opacity", "transition-colors", "animate-bounce", "animate-pulse", "animate-spin", "animate-ping"} {
		if strings.Contains(low, token) {
			return true
		}
	}
	pos, ok := rt.Find(low, "transition")
	if !ok {
		return false
	}
	tail := rt.Trim(low[pos+10 : len(low)])
	if !strings.HasPrefix(tail, ":") {
		return false
	}
	val := rt.Trim(tail[1:len(tail)])
	return !strings.HasPrefix(val, "none") && !strings.HasPrefix(val, "'none'") && !strings.HasPrefix(val, "\"none\"")
}

func motionDelta(line string) bool {
	pos, ok := rt.Find(line, "useFrame(")
	if !ok {
		return false
	}
	rest := line[pos+9 : len(line)]
	if strings.Contains(rest, "fixedStep") || strings.Contains(rest, "baked") {
		return false
	}
	end, ok2 := rt.Find(rest, "=>")
	if !ok2 {
		return false
	}
	comma, ok3 := rt.Find(rest[:end], ",")
	if !ok3 {
		return false
	}
	second := rt.Trim(rest[comma+1 : end])
	for i := range len(second) {
		b := second[i]
		if b != 40 && b != 41 {
			return b != 95
		}
	}
	return false
}

func motionLine(rel string, number int, line string, remotion bool, rows *[]SlopFinding) {
	if strings.Contains(line, "Math.random(") {
		*rows = append(*rows, SlopFinding{
			Severity: "P0",
			Rule:     "motion-nondeterministic-random",
			File:     rel,
			Line:     number,
			Message:  "Unseeded Math.random() breaks deterministic parallel frame rendering.",
			Fix:      "Use seeded PRNG, Remotion random(seed), hash(i), or boilSeed(key) per skill://motion-graphics.",
		})
	}
	if strings.Contains(line, "Date.now(") || strings.Contains(line, "performance.now(") || strings.Contains(line, "new Date(") {
		*rows = append(*rows, SlopFinding{
			Severity: "P0",
			Rule:     "motion-wall-clock-time",
			File:     rel,
			Line:     number,
			Message:  "Wall-clock time (Date.now/performance.now/new Date) breaks pure f(t) video rendering.",
			Fix:      "Derive every transform, seed, and transition purely from frame / t (useCurrentFrame or seek(t)).",
		})
	}
	if strings.Contains(line, "setInterval(") || strings.Contains(line, "setTimeout(") || strings.Contains(line, "requestAnimationFrame(") {
		*rows = append(*rows, SlopFinding{
			Severity: "P1",
			Rule:     "motion-timer-or-raf-loop",
			File:     rel,
			Line:     number,
			Message:  "Timer or requestAnimationFrame accumulation diverges during headless frame seeking.",
			Fix:      "Replace timers/rAF with pure frame-indexed math f(frame) per skill://motion-graphics.",
		})
	}
	if remotion && motionCSS(line) {
		*rows = append(*rows, SlopFinding{
			Severity: "P1",
			Rule:     "motion-css-transition-in-remotion",
			File:     rel,
			Line:     number,
			Message:  "CSS transitions, @keyframes, or Tailwind animate-* do not advance reliably during Remotion renders.",
			Fix:      "Drive styles with interpolate() or spring() from useCurrentFrame() per skill://motion-graphics.",
		})
	}
	if motionDelta(line) {
		*rows = append(*rows, SlopFinding{
			Severity: "P1",
			Rule:     "motion-unbaked-physics-delta",
			File:     rel,
			Line:     number,
			Message:  "useFrame(_, delta) mutation in a video composition causes frame divergence across render workers.",
			Fix:      "Pre-bake Rapier/3D transforms to keyframes or step deterministically at fixed 1/fps per frame.",
		})
	}
}

func motionScanFile(rel, text string) (bool, []SlopFinding) {
	low := rt.AsciiLower(rt.Replace(rel, "\\", "/"))
	if motionExcluded(low) {
		return false, []SlopFinding{}
	}
	if strings.HasSuffix(low, ".py") {
		if !motionCraftIsManimScene(text) && !encodeMentionsFfmpeg(text) {
			return false, []SlopFinding{}
		}
		source := craftPythonSource(text)
		rows := motionCraftScanEncode(rel, source)
		scene := motionCraftIsManimScene(source)
		if scene {
			slopCollect(&rows, motionCraftScanPython(rel, source))
		}
		return scene, rows
	}
	candidate := motionIsGraphics(rel, text)
	if !candidate && !encodeMentionsFfmpeg(text) {
		return false, []SlopFinding{}
	}
	cleaned := gateCSource(text, true, false)
	rows2 := motionCraftScanEncode(rel, cleaned)
	motion := candidate && motionIsGraphics(rel, cleaned)
	if motion {
		remotion := motionRemotion(cleaned)
		n := 0
		for _, line := range rt.Lines(cleaned) {
			n++
			motionLine(rel, n, line, remotion, &rows2)
		}
		slopCollect(&rows2, motionCraftScanComposition(rel, cleaned, remotion))
	}
	return motion, rows2
}

type MotionArgs struct {
	Init      bool
	Root      string
	Files     []string
	Target    string
	Strict    bool
	Overwrite bool
	JSON      bool
	Help      bool
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MotionArgs) SetDefaults() {
	v.Root = "."
}

func motionValue(arg string) bool {
	return !(arg == "") && !strings.HasPrefix(arg, "-")
}

func motionArgs(args []string) (MotionArgs, error) {
	first, _ := rt.At(args, 0)
	cfg := MotionArgs{Init: first == "init", Root: "."}
	var i int
	if cfg.Init || first == "scan" {
		i = 1
	} else {
		i = 0
	}
	for i < len(args) {
		arg := args[i]
		i++
		switch arg {
		case "--help", "-h":
			cfg.Help = true
		case "--overwrite":
			cfg.Overwrite = true
		case "--json":
			cfg.JSON = true
		case "--fail-on-p1":
			cfg.Strict = true
		case "--root":
			if i >= len(args) || !motionValue(args[i]) {
				return MotionArgs{}, UsageError{Message: "expected a value after --root"}
			}
			cfg.Root = args[i]
			i++
		case "--files":
			start := i
			for i < len(args) && motionValue(args[i]) {
				cfg.Files = append(cfg.Files, args[i])
				i++
			}
			if i == start {
				return MotionArgs{}, UsageError{Message: "expected at least one path after --files"}
			}
		default:
			if !(cfg.Target == "") || !motionValue(arg) {
				return MotionArgs{}, UsageError{Message: "unexpected argument " + arg}
			}
			cfg.Target = arg
		}
	}
	return cfg, nil
}

func motionInit(h *Host, cfg MotionArgs) (byte, error) {
	// PathBuf appends the host separator without rewriting the displayed root.
	root := cfg.Root
	var path string
	if sys.Target() == sys.Windows {
		var sep string
		if strings.HasSuffix(root, "/") || strings.HasSuffix(root, "\\") {
			sep = ""
		} else {
			sep = "\\"
		}
		path = root + sep + "STORYBOARD.md"
	} else {
		path = nativeJoin(root, "STORYBOARD.md")
	}
	exists := !cfg.Overwrite && motionRegular(h, path)
	if !exists {
		template := nativeJoin(ompPluginRoot(h), "skills/motion-graphics/assets/templates/STORYBOARD.md")
		if err := func() error {
			body, err := h.Fs.Read(template)
			if err != nil {
				return err
			}
			if err := h.Fs.WriteAtomic(path, body); err != nil {
				return err
			}
			return nil
		}(); err != nil {
			failure := err.(sys.IoError)
			var message string
			if failure.Kind == sys.NotFound {
				if sys.Target() == sys.Windows {
					message = "The system cannot find the path specified. (os error 3)"
				} else {
					message = "No such file or directory (os error 2)"
				}
			} else {
				message = gateMapError(failure.Kind)
			}
			h.Stdio.Eprintln("dmb-gate motion init error: " + message)
			return 1, nil
		}
	}
	if cfg.JSON {
		var status string
		if exists {
			status = "exists"
		} else {
			status = "created"
		}
		if err := h.Stdio.Write([]byte(`{"ok":true,"status":"` + status + `","path":` + jsonx.Encode(path) + "}\n")); err != nil {
			return 0, err
		}
	} else if exists {
		if err := h.Stdio.Write([]byte("dmb-gate motion init [OK]: STORYBOARD.md already exists (pass --overwrite to replace)\n")); err != nil {
			return 0, err
		}
	} else if err := h.Stdio.Write([]byte("dmb-gate motion init [OK]: created " + path + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}

func motionTargets(h *Host, cfg MotionArgs) []string {
	var paths []string
	if !(len(cfg.Files) == 0) {
		for _, item := range cfg.Files {
			path := nativeJoin(cfg.Root, item)
			if motionRegular(h, path) {
				paths = append(paths, path)
			}
		}
		return paths
	}
	var base string
	if cfg.Target == "" {
		base = cfg.Root
	} else {
		base = nativeJoin(cfg.Root, cfg.Target)
	}
	if motionRegular(h, base) {
		return []string{base}
	}
	for _, rel := range gateWalkFiles(h, base, motionExts) {
		paths = append(paths, nativeJoin(base, rel))
	}
	return paths
}

func motionRead(h *Host, root, path string) (bool, []SlopFinding) {
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return false, []SlopFinding{}
	}
	found := fenceRelative(root, path)
	if found == nil {
		found = new(rt.Replace(path, "\\", "/"))
	}
	rel := *found
	return motionScanFile(rel, text)
}

func motionScan(h *Host, cfg MotionArgs) (byte, error) {
	paths := motionTargets(h, cfg)
	groups := rt.ParMap2(h.Tasks, paths, func(path string) (bool, []SlopFinding) { return motionRead(h, cfg.Root, path) })
	n := 0
	var rows []SlopFinding
	for _, group := range groups {
		motion, found := group.A, group.B
		if motion {
			n++
		}
		slopCollect(&rows, found)
	}
	story := motionHasStoryboard(h, cfg.Root)
	if n > 0 && !story {
		rows = append(rows, SlopFinding{
			Severity: "P2",
			Rule:     "motion-missing-storyboard",
			File:     "STORYBOARD.md",
			Line:     1,
			Message:  "Motion-graphics compositions present without STORYBOARD.md or MOTION_SPEC.md.",
			Fix:      "Run `dmb gate motion init` and lock logline, palette, Banned list, BPM, and shot reads per skill://motion-graphics.",
		})
	}
	counts := gateCounts(rows)
	var blocked bool
	found := false
	for _, row := range rows {
		if row.Severity == "P0" || row.Severity == "P1" && (cfg.Strict || motionCraftRule(row.Rule)) {
			blocked = true
			found = true
			break
		}
	}
	if !found {
		blocked = false
	}
	if cfg.JSON {
		var items []RewardRow
		for _, f := range rows {
			items = append(items, RewardRow{Severity: f.Severity, Rule: f.Rule, File: f.File, Line: f.Line, Message: f.Message, Fix: f.Fix})
		}
		if err := h.Stdio.Write([]byte("{\"ok\":" + strconv.FormatBool(!blocked) + ",\"motion_files\":" + strconv.Itoa(n) + ",\"storyboard_present\":" + strconv.FormatBool(story) + ",\"p0\":" + strconv.Itoa(counts.P0) + ",\"p1\":" + strconv.Itoa(counts.P1) + ",\"p2\":" + strconv.Itoa(counts.P2) + ",\"findings\":" + jsonx.Encode(items) + "}\n")); err != nil {
			return 0, err
		}
	} else {
		var status string
		if blocked {
			status = "BLOCKED"
		} else {
			status = "OK"
		}
		if err := h.Stdio.Write([]byte("dmb-gate motion [" + status + "]: " + strconv.Itoa(n) + " motion file(s), storyboard=" + strconv.FormatBool(story) + " — P0:" + strconv.Itoa(counts.P0) + " P1:" + strconv.Itoa(counts.P1) + " P2:" + strconv.Itoa(counts.P2) + "\n")); err != nil {
			return 0, err
		}
		for _, f := range rows {
			if err := h.Stdio.Write([]byte("  " + f.File + ":" + strconv.Itoa(f.Line) + " [" + f.Severity + ":" + f.Rule + "] " + f.Message + " -> " + f.Fix + "\n")); err != nil {
				return 0, err
			}
		}
	}
	if blocked {
		return 1, nil
	}
	return 0, nil
}

func motionCLI(h *Host, args []string) (byte, error) {
	cfg, err := func() (MotionArgs, error) {
		v, err := motionArgs(args)
		if err != nil {
			return MotionArgs{}, err
		}
		return v, nil
	}()
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-gate motion: " + failure.Message + "\n" + motionUsage)
		return 2, nil
	}
	if cfg.Help {
		if err := h.Stdio.Write([]byte(motionUsage + "\n")); err != nil {
			return 0, err
		}
		return 0, nil
	}
	if !slices.Contains(args, "--root") {
		v2, err := realPath(h, ".")
		if err != nil {
			v2 = "."
		}
		cfg.Root = v2
	}
	if cfg.Init {
		v3, err := motionInit(h, cfg)
		if err != nil {
			return 0, err
		}
		return v3, nil
	}
	v4, err := motionScan(h, cfg)
	if err != nil {
		return 0, err
	}
	return v4, nil
}
