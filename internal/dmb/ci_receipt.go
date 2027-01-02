package dmb

import (
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const ciReceipt string = ".scratch/dmb-ci-full.json"

func ciInvalidate(h *Host, root string) error {
	if cqSymlink(h, nativeJoin(root, ".scratch")) {
		return UsageError{Message: "cannot invalidate previous full CI receipt: symlinked scratch directory"}
	}
	if err := h.Fs.Remove(nativeJoin(root, ciReceipt)); err != nil {
		if failure, ok := err.(sys.IoError); ok && failure.Kind == sys.NotFound {
			return nil
		}
		if failure2, ok2 := err.(sys.IoError); ok2 {
			return UsageError{Message: "cannot invalidate previous full CI receipt: " + gateMapError(failure2.Kind)}
		}
	}
	return nil
}

func ciCollectTokens(part string, tokens *[]string) {
	redirect := false
	for _, word := range rt.Fields(part) {
		if redirect {
			redirect = false
			continue
		}
		if strings.HasSuffix(word, ">") {
			redirect = true
			continue
		}
		if strings.Contains(word, ">") {
			continue
		}
		start := 0
		end := len(word)
		for start < end && ciTrimQuote(word[start]) {
			start++
		}
		for end > start && ciTrimQuote(word[end-1]) {
			end--
		}
		if end > start {
			*tokens = append(*tokens, word[start:end])
		}
	}
}

func ciToolTokens(wf CiWorkflow) []string {
	var v string
	if sys.Target() == sys.Windows {
		v = "cmd"
	} else {
		v = "sh"
	}
	tokens := []string{v, "git"}
	for _, id := range wf.Jobs.Keys() {
		found := wf.Jobs.Lookup(id)
		if found == nil {
			continue
		}
		job := *found
		for _, step := range job.Steps {
			for _, part := range rt.Split(rt.Replace(rt.Replace(rt.Replace(step.Run, ";", "\n"), "&", "\n"), "|", "\n"), "\n") {
				ciCollectTokens(part, &tokens)
			}
		}
	}
	return tokens
}

func ciTrimQuote(b byte) bool {
	return b == 39 || b == 34 || b == 40 || b == 41
}

func ciReceiptTool(h *Host, root, token string, tools *rt.Map[string, string], cache *CiTools) error {
	if sys.Target() == sys.Windows && token == "blood" && ciIsFile(h, nativeJoin(root, "blood.cmd")) && !ciBloodTools(h, root, tools, cache) {
		return UsageError{Message: "cannot fingerprint Blood toolchain"}
	}
	found := ciResolveTool(h, root, token)
	if found == nil {
		return nil
	}
	path := *found
	if tools.Has(path) {
		return nil
	}
	found2 := ciFileIdentity(h, path)
	if found2 == nil {
		return UsageError{Message: "cannot fingerprint CI tool " + path}
	}
	hash := *found2
	tools.Insert(path, hash)
	return nil
}

func ciReceiptTools(h *Host, root string, wf CiWorkflow) (string, error) {
	var tools rt.Map[string, string]
	exe, err := studioExecutable(h)
	if err != nil {
		return "", UsageError{Message: "cannot fingerprint CI executable"}
	}
	found := ciFileIdentity(h, exe)
	if found == nil {
		return "", UsageError{Message: "cannot fingerprint CI executable"}
	}
	identity := *found
	tools.Insert(exe, identity)
	cache := CiTools{Paths: rt.Map[string, *string]{}, Identities: rt.Map[string, string]{}}
	for _, token := range ciToolTokens(wf) {
		if err := ciReceiptTool(h, root, token, &tools, &cache); err != nil {
			return "", err
		}
	}
	paths := slices.Clone(tools.Keys())
	rt.Sort(paths)
	var values []string
	for _, path := range paths {
		v2 := simDebug(path)
		v, _ := tools.Get(path)
		values = append(values, v2+": "+simDebug(v))
	}
	return "{" + strings.Join(values, ", ") + "}", nil
}

func ciFingerprint(h *Host, root string, wf CiWorkflow) (string, error) {
	found := ciSourceDigest(h, root)
	if found == nil {
		return "", UsageError{Message: "cannot snapshot CI source inputs (unreadable file or symlink)"}
	}
	source := *found
	data := rulesBytes("full-ci-v3\x00" + root + "\x00" + source + "\x00" + ciWorkflowDebug(wf) + "\x00")
	identity, err := ciBuildIdentity(h, root)
	if err != nil {
		return "", err
	}
	data = binary.LittleEndian.AppendUint64(data, uint64(len(identity)))
	data = append(data, []byte(identity)...)
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root, "rev-parse", "--is-inside-work-tree"}
	result, err := h.Process.Run(cmd)
	if err != nil {
		return "", UsageError{Message: "cannot inspect Git state: git failed to start"}
	}
	if result.Status == sys.ExitCode(0) && strings.HasPrefix(result.Stdout, "true") {
		data = append(data, []byte("git")...)
	} else {
		v, _ := h.Fs.Exists(nativeJoin(root, ".git"))
		if v {
			return "", UsageError{Message: "cannot inspect repository Git state"}
		}
		data = append(data, []byte("not-git")...)
	}
	v2, err := ciReceiptTools(h, root, wf)
	if err != nil {
		return "", err
	}
	data = append(data, []byte(v2)...)
	return hex.EncodeToString(rt.SHA256(data)), nil
}

func ciReceiptValid(record jsonx.Value, root, fingerprint string) bool {
	ok2 := record.IsObject() && record.Len() == 5 && boardRenderScore(record, "version") == 1
	if ok2 {
		v, _ := record.Get("success")
		ok2 = rt.Equal(v.AsBool(), new(true))
	}
	return ok2 && boardDisplay(record, "mode", "") == "full" && boardDisplay(record, "root", "") == root && !(fingerprint == "") && boardDisplay(record, "fingerprint", "") == fingerprint
}

func ciCurrent(h *Host, root string, wf CiWorkflow) bool {
	path := nativeJoin(root, ciReceipt)
	if cqSymlink(h, nativeJoin(root, ".scratch")) || cqSymlink(h, path) {
		return false
	}
	text, err := h.Fs.ReadText(path)
	if err != nil {
		return false
	}
	record, err := jsonx.Parse(text)
	if err != nil {
		return false
	}
	v, _ := ciFingerprint(h, root, wf)
	return ciReceiptValid(record, root, v)
}

func ciRecord(h *Host, root string, wf CiWorkflow, before string) error {
	after, err := ciFingerprint(h, root, wf)
	if err != nil {
		return err
	}
	if before != after {
		return UsageError{Message: "source, HEAD or CI inputs changed during full CI; rerun --full"}
	}
	json := `{"version":1,"root":` + jsonx.Encode(root) + `,"fingerprint":"` + after + `","mode":"full","success":true}`
	dir := nativeJoin(root, ".scratch")
	if cqSymlink(h, dir) {
		return UsageError{Message: "cannot persist full CI receipt: symlinked scratch directory"}
	}
	if err := h.Fs.MakeDirAll(dir); err != nil {
		return UsageError{Message: "cannot create CI scratch directory"}
	}
	if err := h.Fs.WriteAtomic(nativeJoin(root, ciReceipt), []byte(json)); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "cannot persist full CI receipt: " + gateMapError(failure.Kind)}
	}
	return nil
}
