package dmb

import (
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func cqSymlink(h *Host, path string) bool {
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return false
	}
	return info.Kind == sys.KindSymlink
}

func cqEnabled(h *Host, root string) bool {
	subject := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DEEPMODEBOT_CODE_QUALITY"), "")))
	switch subject {
	case "0", "off", "false":
		return false
	default:
	}
	path := nativeJoin(root, ".deepmodebot.json")
	if cqSymlink(h, path) || !fileExists(h, path) {
		return true
	}
	v, _ := h.Fs.ReadText(path)
	config, err := jsonx.Parse(v)
	if err != nil {
		config = jsonx.Value{}
	}
	v2, _ := config.Get("codeQuality")
	return !rt.Equal(v2.AsBool(), new(false))
}

func cqStateDir(h *Host, root string, create bool) (string, error) {
	if cqSymlink(h, root) {
		return "", DbError{Message: "refusing symlinked root: " + root}
	}
	scratch := nativeJoin(root, ".scratch")
	if cqSymlink(h, scratch) {
		return "", DbError{Message: "refusing symlinked .scratch dir: " + scratch}
	}
	dir := nativeJoin(scratch, "code-quality")
	if cqSymlink(h, dir) {
		return "", DbError{Message: "refusing symlinked code-quality dir: " + dir}
	}
	if create {
		if err := h.Fs.MakeDirAll(scratch); err != nil {
			failure := err.(sys.IoError)
			return "", DbError{Message: "mkdir .scratch: " + gateMapError(failure.Kind)}
		}
		ignore := nativeJoin(scratch, ".gitignore")
		if result := rt.Try(h.Fs.Open(ignore, sys.OpenCreateNew)); result.Err == nil {
			func() {
				defer func() {
					_ = h.Fs.Close(result.Value)
				}()
				_ = h.Fs.WriteAll(result.Value, []byte("*\n"))
			}()
		}
		if err := h.Fs.MakeDirAll(dir); err != nil {
			failure := err.(sys.IoError)
			return "", DbError{Message: "mkdir code-quality: " + gateMapError(failure.Kind)}
		}
	}
	return dir, nil
}

func cqIso(h *Host) string {
	return rt.FormatTime(rt.Timestamp{Ns: h.Clock.Wall().Ns / 1000000000 * 1000000000})
}

func cqUtf16Escape(out *string, unit uint32) {
	hexValue := "0123456789abcdef"
	*out += "\\u"
	var div uint32 = 4096
	for div > 0 {
		index := int(unit / div % 16)
		*out += hexValue[index : index+1]
		div /= 16
	}
}

func cqJSONAscii(text string) string {
	out := "\""
	for c := range rt.Chars(text) {
		switch c {
		case 34:
			out += "\\\""
		case 92:
			out += "\\\\"
		case 8:
			out += "\\b"
		case 12:
			out += "\\f"
		case 10:
			out += "\\n"
		case 13:
			out += "\\r"
		case 9:
			out += "\\t"
		default:
			if c >= 32 && c < 128 {
				out += string(rune(c))
			} else if c < 65536 {
				cqUtf16Escape(&out, c)
			} else {
				cqUtf16Escape(&out, 0xd800+(c-65536)/1024)
				cqUtf16Escape(&out, 0xdc00+(c-65536)%1024)
			}
		}
	}
	out += "\""
	return out
}

func cqReceiptDigest(tree, mode string, staged bool, base string, files []string) string {
	paths := slices.Clone(files)
	rt.Sort(paths)
	var encoded []string
	for _, path := range paths {
		encoded = append(encoded, cqJSONAscii(path))
	}
	var flag string
	if staged {
		flag = "1"
	} else {
		flag = "0"
	}
	payload := "dmb-cq-receipt-v1|" + tree + "|" + mode + "|" + flag + "|" + base + "|[" + strings.Join(encoded, ",") + "]"
	return hex.EncodeToString(rt.SHA256([]byte(payload)))
}

func cqAckDigest(key string, metrics CqDiffMetricValues, reason string) string {
	body := "{\"cognitive\":" + strconv.Itoa(metrics.Cognitive) + ",\"cyclomatic\":" + strconv.Itoa(metrics.Cyclomatic) + ",\"exits\":" + strconv.Itoa(metrics.Exits) + ",\"nesting\":" + strconv.Itoa(metrics.Nesting) + ",\"npath\":" + strconv.Itoa(metrics.Npath) + "}"
	return hex.EncodeToString(rt.SHA256([]byte("dmb-cq-ack-v1|" + key + "|" + body + "|" + reason)))
}

func cqWriteReceipt(h *Host, root string, diff CqDiffReport, mode string, staged bool, tree string) (CqReceipt, error) {
	paths := slices.Clone(diff.FilesCompared)
	rt.Sort(paths)
	base := rt.Or(diff.Base, "")
	digest := cqReceiptDigest(tree, mode, staged, base, paths)
	data := CqReceipt{
		Version:                 1,
		Mode:                    mode,
		Staged:                  staged,
		Base:                    base,
		FilesCompared:           paths,
		CodeTreeSha:             tree,
		HasFunctionDelta:        diff.HasFunctionDelta,
		BlockingWorseCount:      len(diff.BlockingWorse),
		BlockingOutliersCount:   len(diff.BlockingOutliers),
		NewTrivialWrappersCount: len(diff.NewTrivialWrappers),
		ObservedUtc:             cqIso(h),
		ReceiptSha256:           digest,
	}
	v, err := cqStateDir(h, root, true)
	if err != nil {
		return CqReceipt{}, err
	}
	path := nativeJoin(v, "receipt.json")
	if cqSymlink(h, path) {
		return CqReceipt{}, DbError{Message: "refusing symlinked receipt: " + path}
	}
	serialized := prettyJSON(jsonx.Encode(data))
	if err := boardReplace(h, path, serialized+"\n", 384); err != nil {
		failure := err.(sys.IoError)
		return CqReceipt{}, DbError{Message: "write receipt: " + gateMapError(failure.Kind)}
	}
	return data, nil
}

func cqRecord(h *Host, root string, diff CqDiffReport, mode string, staged bool) (*CqReceipt, error) {
	resolved, err := realPath(h, root)
	if err != nil {
		resolved = root
	}
	if len(diff.FilesCompared) == 0 || !cqIsGit(h, resolved) {
		return nil, nil
	}
	tree := cqTreeSha(h, resolved, diff.Base, diff.FilesCompared, staged)
	v, err := cqWriteReceipt(h, resolved, diff, mode, staged, tree)
	if err != nil {
		return nil, err
	}
	return new(v), nil
}

func cqLoadReceipt(h *Host, root string) (*CqReceipt, bool) {
	dir, err := cqStateDir(h, root, false)
	if err != nil {
		return nil, true
	}
	path := nativeJoin(dir, "receipt.json")
	if cqSymlink(h, path) {
		return nil, true
	}
	if !fileExists(h, path) {
		return nil, false
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return nil, true
	}
	data, err := jsonx.Decode[CqReceipt](raw)
	if err != nil {
		return nil, true
	}
	if data.ReceiptSha256 != cqReceiptDigest(data.CodeTreeSha, data.Mode, data.Staged, data.Base, data.FilesCompared) {
		return nil, true
	}
	return new(data), false
}

func cqValidateReason(reason string) (string, error) {
	clean := strings.Join(rt.Fields(reason), " ")
	if utf8.RuneCountInString(clean) < 15 {
		return "", DbError{Message: "ack --reason must explain the concrete engineering tradeoff (at least 15 characters)."}
	}
	vague := compileRule("(?i)^(?:ok|okay|fine|good|lgtm|wip|todo|fixme|skip|ignore|ignored|approved|accepted|needed|required|necessary|complex|complicated|hard|tricky|legacy|existing|refactor later|looks good|will fix|wontfix|n/?a|none|done|same|temp|temporary)[\\s.!?,;:-]*$")
	if findRule(vague, clean, 0) != nil {
		return "", DbError{Message: "vague boilerplate ack --reason rejected (" + jsonx.Encode(clean) + "); state the concrete invariant or tradeoff."}
	}
	var words rt.Set[string]
	i := 0
	for i < len(clean) {
		if !rewardWord(clean[i]) {
			i++
			continue
		}
		start := i
		for i < len(clean) && rewardWord(clean[i]) {
			i++
		}
		words.Insert(rt.AsciiLower(clean[start:i]))
		if words.Len() >= 3 {
			return clean, nil
		}
	}
	return "", DbError{Message: "ack --reason must contain a concrete tradeoff explanation (at least 3 distinct words)."}
}

func cqAckNumber(obj jsonx.Value, key string) int {
	v, _ := obj.Get(key)
	return rt.Or(v.AsInt(), 0)
}

func cqReadAck(key string, obj jsonx.Value) *CqAckEntry {
	v, _ := obj.Get("fn_key")
	if !rt.Equal(v.AsString(), new(key)) {
		return nil
	}
	values, ok2 := obj.Get("metrics")
	if !ok2 {
		return nil
	}
	if !values.IsObject() {
		return nil
	}
	metrics := CqDiffMetricValues{
		Cognitive:  cqAckNumber(values, "cognitive"),
		Cyclomatic: cqAckNumber(values, "cyclomatic"),
		Nesting:    cqAckNumber(values, "nesting"),
		Npath:      cqAckNumber(values, "npath"),
		Exits:      cqAckNumber(values, "exits"),
	}
	v2, _ := obj.Get("reason")
	reason := rt.Or(v2.AsString(), "")
	if _, err := cqValidateReason(reason); err != nil {
		return nil
	}
	v3, _ := obj.Get("ack_sha256")
	digest := rt.Or(v3.AsString(), "")
	if digest != cqAckDigest(key, metrics, reason) {
		return nil
	}
	v4, _ := obj.Get("file")
	v6 := rt.Or(v4.AsString(), "")
	v5, _ := obj.Get("name")
	v8 := rt.Or(v5.AsString(), "")
	v9 := cqAckNumber(obj, "line")
	v7, _ := obj.Get("acked_utc")
	return new(CqAckEntry{
		FnKey:     key,
		File:      v6,
		Name:      v8,
		Line:      v9,
		Metrics:   metrics,
		Reason:    reason,
		AckedUtc:  rt.Or(v7.AsString(), ""),
		AckSha256: digest,
	})
}

func cqAcks(h *Host, root string) (rt.Map[string, CqAckEntry], bool) {
	var empty rt.Map[string, CqAckEntry]
	dir, err := cqStateDir(h, root, false)
	if err != nil {
		return empty, true
	}
	path := nativeJoin(dir, "acks.json")
	if cqSymlink(h, path) {
		return empty, true
	}
	if !fileExists(h, path) {
		return empty, false
	}
	raw, err := h.Fs.ReadText(path)
	if err != nil {
		return empty, true
	}
	data, err := jsonx.Parse(raw)
	if err != nil {
		return empty, true
	}
	v, _ := data.Get("acks")
	if !v.IsObject() {
		return empty, true
	}
	keys := v.Keys()
	values := v.Items()
	var valid rt.Map[string, CqAckEntry]
	for i := range len(keys) {
		found := cqReadAck(keys[i], values[i])
		if found == nil {
			return empty, true
		}
		valid.Insert(keys[i], *found)
	}
	return valid, false
}

func cqScanReceipt(h *Host, root string, report CqScanReport, paths []string) {
	if !cqIsGit(h, root) {
		return
	}
	dirty := rt.Or(boardGit(h, root, []string{"status", "--porcelain"}), "")
	if rt.Trim(dirty) == "" {
		return
	}
	diff := cqDiff(h, root, nil, false, []string{}, false)
	if len(diff.FilesCompared) == 0 {
		return
	}
	if !(len(paths) == 0) {
		var scanned rt.Set[string]
		for _, file := range report.Files {
			scanned.Insert(file.File)
		}
		for _, path := range diff.FilesCompared {
			if !scanned.Has(path) {
				return
			}
		}
	}
	_, _ = cqRecord(h, root, diff, "scan", false)
}
