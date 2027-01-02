package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

var uiExts []string = []string{"html", "htm", "css", "scss", "jsx", "tsx", "vue", "svelte", "astro"}

type UiFinding struct {
	Severity string `json:"severity,required"`
	Rule     string `json:"rule,required"`
	File     string `json:"file,required"`
	Line     int    `json:"line,required"`
	Message  string `json:"message,required"`
}

const uiSnippet string = "(() => { const vw = window.innerWidth; const overflowX = Math.max(0, document.documentElement.scrollWidth - vw); const h1 = document.querySelector('h1'); const bodySize = parseFloat(getComputedStyle(document.body).fontSize) || 16; const h1Size = h1 ? parseFloat(getComputedStyle(h1).fontSize) : 0; return { viewport: `${vw}x${window.innerHeight}`, overflowX, bodySizePx: bodySize, h1SizePx: h1Size, h1ToBodyRatio: h1Size ? Number((h1Size / bodySize).toFixed(2)) : null }; })()"

func uiRead(h *Host, base, rel string) []UiFinding {
	text, err := h.Fs.ReadText(nativeJoin(base, rel))
	if err != nil {
		return []UiFinding{}
	}
	return uiScan(rel, text)
}

func uiReport(h *Host, args, files []string, rows []UiFinding) byte {
	p0 := 0
	p1 := 0
	p2 := 0
	for _, item := range rows {
		if item.Severity == "P0" {
			p0++
		}
		if item.Severity == "P1" {
			p1++
		}
		if item.Severity == "P2" {
			p2++
		}
	}
	ok := p0 == 0 && p1 == 0
	if slices.Contains(args, "--json") {
		rulesPrint(h, `{"engine":"rust-parallel","files":`+strconv.Itoa(len(files))+",\"ok\":"+strconv.FormatBool(ok)+`,"counts":{"P0":`+strconv.Itoa(p0)+",\"P1\":"+strconv.Itoa(p1)+",\"P2\":"+strconv.Itoa(p2)+"},\"findings\":"+jsonx.Encode(rows)+"}")
	} else {
		rulesPrint(h, "dmb-gate ui: scanned "+strconv.Itoa(len(files))+" files — P0:"+strconv.Itoa(p0)+" P1:"+strconv.Itoa(p1)+" P2:"+strconv.Itoa(p2))
		for _, row := range rows {
			rulesPrint(h, "  "+row.File+":"+strconv.Itoa(row.Line)+" ["+row.Severity+":"+row.Rule+"] "+row.Message)
		}
	}
	if ok {
		return 0
	}
	return 1
}

func uiArguments(h *Host, args []string, target *string) *byte {
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--warn-only" {
			h.Stdio.Eprintln("dmb-gate ui error: --warn-only is forbidden (UI gate fails closed on P0/P1).")
			return new(byte(2))
		}
		if arg == "--browser-snippet" {
			rulesPrint(h, uiSnippet)
			return new(byte(0))
		}
		if arg == "--root" {
			*target = args[i]
			i++
		} else if strings.HasPrefix(arg, "--root=") {
			*target = arg[7:len(arg)]
		} else if !strings.HasPrefix(arg, "-") {
			*target = arg
		}
	}
	return nil
}

func uiCLI(h *Host, args []string) (byte, error) {
	usage := "[PATH] [--root DIR] [--fail-on-p1] [--browser-snippet] [--json]"
	v, err := gateUsage(h, "ui", args, usage, []string{"--fail-on-p1", "--warn-only", "--browser-snippet", "--json"}, []string{"--root"})
	if err != nil {
		return 0, err
	}
	if v != nil {
		return *v, nil
	}
	target := "."
	if found := uiArguments(h, args, &target); found != nil {
		return *found, nil
	}
	root, err := realPath(h, target)
	if err != nil {
		root = target
	}
	single := motionRegular(h, root)
	var base string
	if single {
		v2, err := rt.ParentPathIn(rt.HostFlavor(), root)
		if err != nil {
			v2 = "."
		}
		base = v2
	} else {
		base = root
	}
	var files []string
	if single {
		files = []string{structureLeaf(rt.Replace(root, "\\", "/"))}
	} else {
		files = gateWalkFiles(h, root, uiExts)
	}
	groups := rt.ParMap(h.Tasks, files, func(rel string) []UiFinding { return uiRead(h, base, rel) })
	var rows []UiFinding
	for _, group := range groups {
		for _, item := range group {
			rows = append(rows, item)
		}
	}
	if wsIsDir(h, root) {
		for _, item := range uiCraftProject(h, root) {
			rows = append(rows, item)
		}
	}
	slices.SortStableFunc(rows, func(a UiFinding, b UiFinding) int {
		if a.File != b.File {
			if a.File < b.File {
				return -1
			}
			return 1
		}
		if a.Line < b.Line {
			return -1
		}
		if a.Line > b.Line {
			return 1
		}
		return 0
	})
	return uiReport(h, args, files, rows), nil
}
