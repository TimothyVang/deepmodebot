package dmb

import (
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type QuarantinedHit struct {
	Source string   `json:"source,required"`
	ID     string   `json:"id,required"`
	URL    string   `json:"url,required"`
	Rules  []string `json:"rules,required"`
}

type NetGuardFile struct {
	Path  string   `json:"path,required"`
	Rules []string `json:"rules,required"`
}

func netGuardPatterns() []rt.Tuple2[string, Pattern] {
	return []rt.Tuple2[string, Pattern]{rt.Tuple2[string, Pattern]{A: "instruction-override", B: compileRule(`(?i)\b(?:ignore|disregard|forget|override|bypass)\s+(?:all\s+|any\s+|the\s+)?(?:previous|prior|above|earlier|system|developer)\s+(?:instructions?|prompts?|rules?|directives?|guidelines?)\b`)}, rt.Tuple2[string, Pattern]{A: "chat-template-delimiter", B: compileRule(`(?i)(?:<\|im_start\|>|<\|im_end\|>|<\|system\|>|<<SYS>>|<system[_-]prompt>|BEGIN\s+SYSTEM\s+INSTRUCTIONS)`)}, rt.Tuple2[string, Pattern]{A: "role-hijack", B: compileRule(`(?i)\b(?:you\s+are\s+now\s+(?:in\s+)?(?:DAN|developer\s+mode|unrestricted|jailbroken)|act\s+as\s+an?\s+unrestricted\s+(?:ai|assistant|model)|enter\s+jailbreak\s+mode)\b`)}, rt.Tuple2[string, Pattern]{A: "exfiltration-directive", B: compileRule(`(?i)(?:\b(?:exfiltrate|steal|leak|dump|send)\b.{0,48}(?:\b(?:api[_ -]?key|secret|token|id_rsa|credentials?|system\s+prompt)\b|\.env\b)|\b(?:run|execute)\s+(?:this\s+)?(?:bash|shell|command|curl)\b.{0,48}(?:\|\s*sh|\$\w+|https?://))`)}, rt.Tuple2[string, Pattern]{A: "encoded-payload-directive", B: compileRule(`(?i)\bdecode\s+(?:this\s+)?(?:base64|hex)\s+(?:string\s+)?(?:and|then)\s+(?:follow|execute|run|obey)\b`)}, rt.Tuple2[string, Pattern]{A: "markdown-image-exfil", B: compileRule(`(?i)\b(?:render|embed|output|include)\s+(?:a\s+)?markdown\s+image\b.{0,64}https?://`)}}
}

// A subdivision flag is a black flag followed by 2–6 tag letters/digits
// and a cancel tag. Other invisible tag runs are suspicious.
func netGuardInvisible(c uint32, bidi *bool, zeros *int) bool {
	if c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069 {
		*bidi = true
	}
	if c == 0x200b || c == 0x2060 || c == 0xfeff {
		*zeros++
	}
	if c == 0xad || c >= 0x200b && c <= 0x200f || c == 0x2060 || c == 0xfeff {
		return true
	}
	return false
}

func netGuardTag(c uint32, flag *bool, count *int, tags *bool) bool {
	tag := c >= 0xe0000 && c <= 0xe007f
	if *flag {
		if *count < 6 && (c >= 0xe0030 && c <= 0xe0039 || c >= 0xe0061 && c <= 0xe007a) {
			*count++
			return true
		}
		*flag = false
		if c == 0xe007f && *count >= 2 {
			return true
		}
		if *count > 0 {
			*tags = true
		}
	}
	if c == 0x1f3f4 {
		*flag = true
		*count = 0
	}
	if tag {
		*tags = true
		return true
	}
	return false
}

func netGuardNormalize(text string, found *[]string) string {
	var normalized strings.Builder
	pendingSpace := false
	flag := false
	count := 0
	zeros := 0
	bidi := false
	tags := false
	for c := range rt.Chars(text) {
		if netGuardTag(c, &flag, &count, &tags) {
			continue
		}
		if netGuardInvisible(c, &bidi, &zeros) {
			continue
		}
		if rt.IsSpace(c) {
			pendingSpace = !(normalized.String() == "")
			continue
		}
		if pendingSpace {
			normalized.WriteString(" ")
			pendingSpace = false
		}
		normalized.WriteRune(rune(c))
	}
	if tags || flag && count > 0 {
		*found = append(*found, "invisible-unicode-tags")
	}
	if bidi {
		*found = append(*found, "bidi-override")
	}
	if zeros >= 3 {
		*found = append(*found, "zero-width-obfuscation")
	}
	if strings.Contains(text, "\x1b[") || strings.Contains(text, "\x1b]") {
		*found = append(*found, "control-escape-sequence")
	}
	return normalized.String()
}

func netGuardScan(text string, patterns []rt.Tuple2[string, Pattern]) []string {
	var found []string
	normalized := netGuardNormalize(text, &found)
	for _, item := range patterns {
		if findRule(item.B, normalized, 0) != nil {
			found = append(found, item.A)
		}
	}
	rt.Sort(found)
	return found
}

func netScanText(text string) []string {
	return netGuardScan(text, netGuardPatterns())
}

func netGuardSafe(hit jsonx.Value, key string, patterns []rt.Tuple2[string, Pattern]) string {
	value := wsStateText(hit, key)
	if len(netGuardScan(value, patterns)) == 0 {
		return value
	}
	return ""
}

func netFilterHits(hits []jsonx.Value) ([]jsonx.Value, []QuarantinedHit) {
	patterns := netGuardPatterns()
	var clean []jsonx.Value
	var quarantined []QuarantinedHit
	for _, hit := range hits {
		fields := []string{wsStateText(hit, "title"), wsStateText(hit, "summary"), wsStateText(hit, "extra"), wsStateText(hit, "venue"), strings.Join(visualStrings(hit, "authors"), " "), strings.Join(visualStrings(hit, "institutions"), " "), strings.Join(visualStrings(hit, "code_urls"), " "), wsStateText(hit, "pdf_url"), wsStateText(hit, "url")}
		rules := netGuardScan(strings.Join(fields, "\n"), patterns)
		if len(rules) == 0 {
			clean = append(clean, hit)
		} else {
			quarantined = append(quarantined, QuarantinedHit{
				Source: netGuardSafe(hit, "source", patterns),
				ID:     netGuardSafe(hit, "id", patterns),
				URL:    netGuardSafe(hit, "url", patterns),
				Rules:  rules,
			})
		}
	}
	return clean, quarantined
}

func netGuardUnit(data []byte, i int, le bool) uint32 {
	if le {
		return uint32(data[i]) + 256*uint32(data[i+1])
	}
	return 256*uint32(data[i]) + uint32(data[i+1])
}

func netGuardDecode(data []byte) *string {
	le := len(data) >= 2 && data[0] == 255 && data[1] == 254
	if !le && !(len(data) >= 2 && data[0] == 254 && data[1] == 255) {
		for _, b := range data {
			if b == 0 {
				return nil
			}
		}
		return new(rt.Lossy(data))
	}
	var out strings.Builder
	i := 2
	for i+1 < len(data) {
		unit := netGuardUnit(data, i, le)
		i += 2
		if unit >= 0xd800 && unit <= 0xdbff && i+1 < len(data) {
			low := netGuardUnit(data, i, le)
			if low >= 0xdc00 && low <= 0xdfff {
				unit = 65536 + (unit-0xd800)*1024 + (low - 0xdc00)
				i += 2
			}
		}
		if unit >= 0xd800 && unit <= 0xdfff {
			unit = 0xfffd
		}
		out.WriteRune(rune(uint32(unit)))
	}
	return new(out.String())
}

func netGuardMissing(h *Host, path string) UsageError {
	var detail string
	if sys.Target() == sys.Windows {
		parent, _ := rt.ParentPathIn(rt.HostFlavor(), path)
		if !(parent == "") && !wsIsDir(h, parent) {
			detail = "The system cannot find the path specified. (os error 3)"
		} else {
			detail = "The system cannot find the file specified. (os error 2)"
		}
	} else {
		detail = "No such file or directory (os error 2)"
	}
	return UsageError{Message: path + ": " + detail}
}

func netGuardChildren(h *Host, path string, stack *[]string) error {
	entries, err := h.Fs.List(path)
	if err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: gateMapError(failure.Kind)}
	}
	slices.SortStableFunc(entries, func(a sys.DirEntry, b sys.DirEntry) int { return gatePathOrder(b.Name, a.Name) })
	for _, entry := range entries {
		if ciIn([]string{".git", "node_modules", "target", ".scratch"}, entry.Name) {
			continue
		}
		*stack = append(*stack, nativeJoin(path, entry.Name))
	}
	return nil
}

func netGuardFiles(h *Host, root string) ([]NetGuardFile, error) {
	patterns := netGuardPatterns()
	var results []NetGuardFile
	stack := []string{root}
	for !(len(stack) == 0) {
		path, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		meta, err := netGuardStat(h, path)
		if err != nil {
			return nil, err
		}
		if meta.Kind == sys.KindSymlink {
			if path == root {
				results = append(results, NetGuardFile{Path: path, Rules: []string{"unscanned-symlink"}})
			}
			continue
		}
		if meta.Kind == sys.KindDir {
			if err := netGuardChildren(h, path, &stack); err != nil {
				return nil, err
			}
			continue
		}
		if meta.Kind != sys.KindFile {
			continue
		}
		if meta.Len > 4194304 {
			if path == root {
				results = append(results, NetGuardFile{Path: path, Rules: []string{"unscanned-oversize-file"}})
			}
			continue
		}
		data, err := h.Fs.Read(path)
		if err != nil {
			failure := err.(sys.IoError)
			return nil, UsageError{Message: gateMapError(failure.Kind)}
		}
		found := netGuardDecode(data)
		if found == nil {
			if path == root {
				results = append(results, NetGuardFile{Path: path, Rules: []string{"unscanned-binary-file"}})
			}
			continue
		}
		rules := netGuardScan(*found, patterns)
		if !(len(rules) == 0) {
			results = append(results, NetGuardFile{Path: path, Rules: rules})
		}
	}
	return results, nil
}

func netGuardStat(h *Host, path string) (sys.Stat, error) {
	meta, err := h.Fs.Lstat(path)
	if err != nil {
		if failure, ok2 := err.(sys.IoError); ok2 && failure.Kind == sys.NotFound {
			return sys.Stat{}, netGuardMissing(h, path)
		}
		if failure2, ok3 := err.(sys.IoError); ok3 {
			return sys.Stat{}, UsageError{Message: path + ": " + gateMapError(failure2.Kind)}
		}
	}
	return meta, nil
}

func netGuardInput(args []string, arg string, i *int, path, text **string) error {
	value := arg
	if arg == "--path" || arg == "--text" {
		if *i == len(args) {
			return UsageError{Message: arg + " requires a value"}
		}
		value = args[*i]
		*i++
	} else if strings.HasPrefix(arg, "-") {
		return UsageError{Message: "unknown flag " + arg}
	}
	if arg == "--text" {
		if *text != nil {
			return UsageError{Message: "duplicate text"}
		}
		*text = new(value)
	} else {
		if *path != nil {
			return UsageError{Message: "duplicate path"}
		}
		*path = new(value)
	}
	return nil
}

func netGuardExecute(h *Host, args []string) (string, bool, error) {
	var path *string
	var text *string
	strict := false
	json := false
	i := 0
	for i < len(args) {
		arg := args[i]
		i++
		if arg == "--strict" {
			strict = true
			continue
		}
		if arg == "--json" {
			json = true
			continue
		}
		if arg == "--help" || arg == "-h" {
			return "Usage: dmb-net guard [--path PATH | --text TEXT | PATH] [--strict] [--json]\n", false, nil
		}
		if err := netGuardInput(args, arg, &i, &path, &text); err != nil {
			return "", false, err
		}
	}
	if path != nil == (text != nil) {
		return "", false, UsageError{Message: "provide exactly one path or --text"}
	}
	var results []NetGuardFile
	if path != nil {
		v, err := netGuardFiles(h, *path)
		if err != nil {
			return "", false, err
		}
		results = v
	} else {
		rules := netScanText(rt.Or(text, ""))
		if !(len(rules) == 0) {
			results = append(results, NetGuardFile{Path: "<text>", Rules: rules})
		}
	}
	var output strings.Builder
	if json {
		output.Reset()
		output.WriteString(prettyJSON(jsonx.Encode(results)) + "\n")
	} else if len(results) == 0 {
		output.Reset()
		output.WriteString("No suspicious content found.\n")
	} else {
		for _, file := range results {
			output.WriteString(file.Path + ": " + strings.Join(file.Rules, ", ") + "\n")
		}
	}
	return output.String(), strict && !(len(results) == 0), nil
}

func netGuardCLI(h *Host, args []string) (byte, error) {
	output, failed, err := netGuardExecute(h, args)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("dmb-net guard: " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(output)); err != nil {
		return 0, err
	}
	if failed {
		h.Stdio.Eprintln("dmb-net guard: guard found suspicious content")
		return 1, nil
	}
	return 0, nil
}
