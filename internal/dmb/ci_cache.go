package dmb

import (
	"encoding/binary"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func ciFrame(data *[]byte, value string) {
	*data = binary.LittleEndian.AppendUint64(*data, uint64(len(value)))
	*data = append(*data, []byte(value)...)
}

func ciFileIdentity(h *Host, path string) *string {
	if sys.Target() == sys.Windows {
		if found := ciAppAlias(h, path); found != nil {
			digest := boardDigest(h, found.A)
			if len(digest) != 64 {
				return nil
			}
			return new(strconv.Itoa(int(ciReadonly(path))) + ":" + found.B + ":" + digest)
		}
	}
	stat, err := h.Fs.StatFollow(path)
	if err != nil {
		return nil
	}
	if stat.Kind != sys.KindFile {
		return nil
	}
	// Shells and other tools on PATH can be links. Hash the same target as stat_follow_os.
	digest := fileContentDigest(h, path)
	if len(digest) != 64 {
		return nil
	}
	var mode uint16
	if sys.Target() == sys.Windows {
		mode = ciReadonly(path)
	} else {
		mode = stat.Mode
	}
	return new(strconv.Itoa(int(mode)) + ":" + digest)
}

func ciIsFile(h *Host, path string) bool {
	stat, err := h.Fs.StatFollow(path)
	if err != nil {
		return ciAppAlias(h, path) != nil
	}
	return stat.Kind == sys.KindFile || ciAppAlias(h, path) != nil
}

// Where steps look for programs. A step that calls `dmb` gets the program that runs the gate, not an
// older one that happens to be installed.
func ciProgramFolders(h *Host) *string {
	found := h.Env.Var("PATH")
	if found == nil {
		return nil
	}
	path := *found
	exe, err := h.Process.SelfPath()
	if err != nil {
		return new(path)
	}
	return new(ciFoldersWith(exe, path))
}

func ciFoldersWith(exe, path string) string {
	windows := sys.Target() == sys.Windows
	var v string
	if windows {
		v = rt.Replace(exe, "\\", "/")
	} else {
		v = exe
	}
	parts := rt.Split(v, "/")
	name := parts[len(parts)-1]
	if name != "dmb" && name != "dmb.exe" {
		return path
	}
	dir := exe[:len(exe)-len(name)-1]
	var sep string
	if windows {
		sep = ";"
	} else {
		sep = ":"
	}
	if strings.Contains(dir, sep) {
		return path
	}
	return dir + sep + path
}

func ciResolveTool(h *Host, root, token string) *string {
	if strings.Contains(token, "/") || strings.Contains(token, "\\") {
		candidate := nativeJoin(root, token)
		if ciIsFile(h, candidate) {
			return new(candidate)
		}
		return nil
	}
	windows := sys.Target() == sys.Windows
	suffixes := []string{""}
	if windows {
		for _, ext := range rt.Split(rt.Or(h.Env.Var("PATHEXT"), ".COM;.EXE;.BAT;.CMD"), ";") {
			suffixes = append(suffixes, ext)
		}
	}
	found := ciProgramFolders(h)
	if found == nil {
		return nil
	}
	paths := *found
	var v string
	if windows {
		v = ";"
	} else {
		v = ":"
	}
	for _, dir := range rt.Split(paths, v) {
		var base string
		if windows {
			base = rt.Replace(dir, "\"", "")
		} else {
			base = dir
		}
		for _, ext := range suffixes {
			candidate := nativeJoin(base, token+ext)
			if ciIsFile(h, candidate) {
				return new(candidate)
			}
		}
	}
	return nil
}

func ciInstalled(rel string) bool {
	for _, part := range rt.Split(rel, "/") {
		if ciIn([]string{"node_modules", ".venv", "venv", "site-packages"}, part) {
			return true
		}
	}
	return false
}

func ciSharedConfig(rel string) bool {
	if rel == simRel || strings.HasPrefix(rel, simShards+"/") {
		return false
	}
	parts := rt.Split(rel, "/")
	name, _ := rt.Pop(&parts)
	return ciInstalled(rel) || strings.HasPrefix(rel, ".deepmodebot/") || strings.HasPrefix(name, ".") || ciIn([]string{"package.blood", "Cargo.toml", "Cargo.lock", "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock", "pyproject.toml", "poetry.lock", "uv.lock", "requirements.txt", "go.mod", "go.sum", "pom.xml", "build.gradle", "settings.gradle", "tsconfig.json", "Makefile", "Dockerfile"}, name)
}

func ciSkipInput(rel, name string, dir bool, patterns *[]string) bool {
	if ciInstalled(rel) {
		return false
	}
	if name == ".scratch" || name == ".git" {
		return true
	}
	if patterns != nil {
		if name == ".worktrees" {
			return true
		}
		if dir && slices.Contains(gateSkipDirs, name) {
			for _, pattern := range *patterns {
				if strings.HasPrefix(pattern, rel+"/") {
					return false
				}
			}
			return true
		}
		return false
	}
	for _, suffix := range []string{"~", ".swp", ".swo", ".tmp", ".temp"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return name == ".DS_Store" || strings.HasPrefix(name, ".#") || dir && slices.Contains(gateSkipDirs, name)
}

type CiScan struct {
	Patterns *[]string
	Data     []byte
	Files    rt.Map[string, string]
	Cache    CiDependencies
}

func ciScanFile(h *Host, root, rel string, source bool, scan *CiScan) bool {
	path := nativeJoin(root, rel)
	var identity *string
	if !source && ciInstalled(rel) {
		identity = ciDepIdentity(h, path, rel, &scan.Cache)
	} else {
		identity = ciFileIdentity(h, path)
	}
	if identity == nil {
		return false
	}
	if source {
		ciFrame(&scan.Data, "file")
		ciFrame(&scan.Data, *identity)
	} else {
		scan.Files.Insert(rel, *identity)
	}
	return true
}

func ciScanInputs(h *Host, root, prefixValue string, scan *CiScan) bool {
	var dir string
	if prefixValue == "" {
		dir = root
	} else {
		dir = nativeJoin(root, prefixValue)
	}
	entries, err := h.Fs.List(dir)
	if err != nil {
		return false
	}
	slices.SortStableFunc(entries, func(a sys.DirEntry, b sys.DirEntry) int { return gatePathOrder(a.Name, b.Name) })
	for _, entry := range entries {
		var rel string
		if prefixValue == "" {
			rel = entry.Name
		} else {
			rel = prefixValue + "/" + entry.Name
		}
		if ciSkipInput(rel, entry.Name, entry.Kind == sys.KindDir, scan.Patterns) {
			continue
		}
		source := scan.Patterns == nil
		if source {
			ciFrame(&scan.Data, rel)
		}
		if entry.Kind == sys.KindDir {
			if source {
				ciFrame(&scan.Data, "directory")
			}
			if !ciScanInputs(h, root, rel, scan) {
				return false
			}
		} else if entry.Kind == sys.KindFile || ciAppAlias(h, nativeJoin(root, rel)) != nil {
			if !ciScanFile(h, root, rel, source, scan) {
				return false
			}
		} else {
			return false
		}
	}
	return true
}

func ciSourceDigest(h *Host, root string) *string {
	scan := CiScan{Data: []byte(nil), Files: rt.Map[string, string]{}, Cache: CiDependencies{}}
	if !ciScanInputs(h, root, "", &scan) {
		return nil
	}
	return new(hex.EncodeToString(rt.SHA256(scan.Data)))
}

func ciCacheUpdate(cache *rt.Map[string, string], results *[]CiResult, after rt.Map[string, string]) {
	for i := range len(*results) {
		id := (*results)[i].ID
		_ = rt.Or(cache.Remove(id), "")
		if (*results)[i].Status != "passed" && (*results)[i].Status != "cached" {
			continue
		}
		found := (*results)[i].Hash
		if found == nil {
			continue
		}
		v, _ := after.Get(id)
		if v == *found {
			cache.Insert(id, *found)
		} else {
			(*results)[i].Status = "failed"
			(*results)[i].Tail = "CI inputs changed during verification; rerun --cached to retry affected jobs"
		}
	}
}

type CiTools struct {
	Paths      rt.Map[string, *string]
	Identities rt.Map[string, string]
}

func ciToolPath(h *Host, root, token string, cache *CiTools) *string {
	v, v2 := cache.Paths.Get(token)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return result.Value
	}
	resolved := ciResolveTool(h, root, token)
	cache.Paths.Insert(token, resolved)
	return resolved
}

func ciToolIdentity(h *Host, path string, cache *CiTools) *string {
	v, v2 := cache.Identities.Get(path)
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		return new(result.Value)
	}
	found := ciFileIdentity(h, path)
	if found == nil {
		return nil
	}
	value := *found
	cache.Identities.Insert(path, value)
	return new(value)
}

const ciTestSdkValue string = ".scratch/blood-test-sdk-10.0.19041.5/c"

func ciTestSdk(h *Host, root string, tools *rt.Map[string, string], cache *CiTools) bool {
	sdk := nativeJoin(root, ciTestSdkValue)
	v, err := h.Fs.Exists(sdk)
	if err != nil {
		return false
	}
	if !v {
		return true
	}
	if !cache.Identities.Has(sdk) {
		found := ciSourceDigest(h, sdk)
		if found == nil {
			return false
		}
		digest := *found
		cache.Identities.Insert(sdk, digest)
	}
	v2, ok := cache.Identities.Get(sdk)
	if !ok {
		return false
	}
	tools.Insert(sdk, v2)
	return true
}

func ciBloodTools(h *Host, root string, tools *rt.Map[string, string], cache *CiTools) bool {
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "blood.exe", B: ".scratch/bin/blood.exe"}, rt.Tuple2[string, string]{A: "clang.exe", B: ".scratch/llvm20/bin/clang.exe"}} {
		found := ciToolPath(h, root, item.A, cache)
		if found == nil {
			found = new(nativeJoin(root, item.B))
		}
		path := *found
		found2 := ciToolIdentity(h, path, cache)
		if found2 == nil {
			return false
		}
		value := *found2
		tools.Insert(path, value)
	}
	return !(rt.Or(h.Env.Var("LIB"), "") == "") || ciTestSdk(h, root, tools, cache)
}

func ciCommandTool(h *Host, root, token string, tools *rt.Map[string, string], cache *CiTools) bool {
	if sys.Target() == sys.Windows && token == "blood" && ciIsFile(h, nativeJoin(root, "blood.cmd")) {
		return ciBloodTools(h, root, tools, cache)
	}
	found := ciToolPath(h, root, token, cache)
	if found == nil {
		return false
	}
	path := *found
	found2 := ciToolIdentity(h, path, cache)
	if found2 == nil {
		return false
	}
	value := *found2
	tools.Insert(path, value)
	return true
}

func ciToolKey(h *Host, root, path string) string {
	found := fenceRelative(root, path)
	if found == nil {
		return path
	}
	rel := *found
	if sys.Target() == sys.Windows {
		return rt.Replace(rel, "/", "\\")
	}
	return rel
}

func ciStepTools(h *Host, root, run string, tools *rt.Map[string, string], cache *CiTools) bool {
	for _, marker := range []string{"$", "`", "%", ".scratch", ".git"} {
		if strings.Contains(run, marker) {
			return false
		}
	}
	for _, part := range rt.Split(rt.Replace(rt.Replace(rt.Replace(run, ";", "\n"), "&", "\n"), "|", "\n"), "\n") {
		first, ok := rt.At(rt.Fields(part), 0)
		if !ok {
			continue
		}
		token := mdTrim(first, "'\"()")
		if ciIn([]string{"curl", "wget", "git", "ssh", "scp", "date", "time"}, token) {
			return false
		}
		if ciIn([]string{"echo", "true", "false", "test", ":", "cd", "exit", "set", "if", "then", "else", "fi"}, token) {
			continue
		}
		if !ciCommandTool(h, root, token, tools, cache) {
			return false
		}
	}
	for _, word := range rt.Fields(run) {
		found := ciToolPath(h, root, mdTrim(word, "'\"();"), cache)
		if found == nil {
			continue
		}
		path := *found
		found2 := ciToolIdentity(h, path, cache)
		if found2 == nil {
			return false
		}
		value := *found2
		tools.Insert(ciToolKey(h, root, path), value)
	}
	return true
}

func ciToolSignature(h *Host, root string, job CiJob, cache *CiTools) *string {
	var shell string
	if sys.Target() == sys.Windows {
		shell = "cmd"
	} else {
		shell = "sh"
	}
	var tools rt.Map[string, string]
	found := ciToolPath(h, root, shell, cache)
	if found == nil {
		return nil
	}
	exe := *found
	found2 := ciToolIdentity(h, exe, cache)
	if found2 == nil {
		return nil
	}
	identity := *found2
	tools.Insert(exe, identity)
	for _, step := range job.Steps {
		if !ciStepTools(h, root, step.Run, &tools, cache) {
			return nil
		}
	}
	keys := slices.Clone(tools.Keys())
	slices.SortStableFunc(keys, gatePathOrder)
	var items []string
	for _, key := range keys {
		v2 := simDebug(key)
		v, _ := tools.Get(key)
		items = append(items, v2+": "+simDebug(v))
	}
	return new("{" + strings.Join(items, ", ") + "}")
}

var ciSessionEnvValue []string = []string{"_", "PWD", "OLDPWD", "SHLVL", "WT_SESSION", "TERM_SESSION_ID", "WINDOWID", "KITTY_PID", "KITTY_WINDOW_ID", "PI_SESSION_FILE", "PI_SESSION_ID", "PI_TERMINAL_OWNER_PID", "PI_TOOL_CALL_ID", "PI_TOUCH_HOOK", "PI_TOUCH_ID", "PI_TOUCH_SOCK", "PI_TOUCH_SYNC", "OMP_BASH_SESSION", "TERN_IDENTITY", "TERN_PANE", "TERN_PANE_SOCKET", "TERN_WINDOW_KEY", "TERN_WINDOW_SOCKET", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_SSE_PORT", "CODEX_THREAD_ID", "ORCA_PANE_KEY", "ORCA_TAB_ID", "ORCA_TERMINAL_HANDLE"}

// Jobs never receive these, so a verdict cannot depend on them.
func ciSessionEnv(key string) bool {
	for _, name := range ciSessionEnvValue {
		if childKey(name) == childKey(key) {
			return true
		}
	}
	return false
}

type CiSnapshot struct {
	Digest   string
	Portable string
	Files    rt.Map[string, string]
	Paths    []string
}

func ciMatches(patterns []string, path string) bool {
	for _, pattern := range patterns {
		if slopGlob(pattern, path) {
			return true
		}
	}
	return false
}

func ciSnapshot(h *Host, root string, wf CiWorkflow) *CiSnapshot {
	payload := ciSnapshotSeed()
	var env rt.Map[string, string]
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			return nil
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			return nil
		}
		if env.Has(key) {
			return nil
		}
		if ciSessionEnv(key) || childKey(key) == childKey(reviewedConfigEnv) {
			continue
		}
		env.Insert(key, value)
	}
	names := slices.Clone(env.Keys())
	rt.Sort(names)
	for _, key := range names {
		ciFrame(&payload, key)
		v3, ok := env.Get(key)
		if !ok {
			return nil
		}
		ciFrame(&payload, v3)
	}
	exe, err := studioExecutable(h)
	if err != nil {
		return nil
	}
	found := ciFileIdentity(h, exe)
	if found == nil {
		return nil
	}
	ciFrame(&payload, *found)
	v3, err := ciBuildIdentity(h, root)
	if err != nil {
		return nil
	}
	ciFrame(&payload, v3)
	var patterns []string
	for _, key2 := range wf.Jobs.Keys() {
		found2 := wf.Jobs.Lookup(key2)
		if found2 == nil {
			return nil
		}
		job := *found2
		for _, p := range job.Inputs {
			patterns = append(patterns, p)
		}
	}
	scan := CiScan{Patterns: new(slices.Clone(patterns)), Data: []byte(nil), Files: rt.Map[string, string]{}, Cache: ciDepLoad(h, root)}
	if !ciScanInputs(h, root, "", &scan) {
		return nil
	}
	ciDepSave(h, root, scan.Cache)
	portable := rulesBytes(hex.EncodeToString(rt.SHA256(payload)))
	paths := slices.Clone(scan.Files.Keys())
	rt.Sort(paths)
	for _, rel := range paths {
		identity, ok := scan.Files.Get(rel)
		if !ok {
			return nil
		}
		ciFrame(&portable, rel)
		ciFrame(&portable, identity)
		if !ciSharedConfig(rel) && ciMatches(patterns, rel) {
			continue
		}
		ciFrame(&payload, rel)
		ciFrame(&payload, identity)

	}
	return new(CiSnapshot{
		Digest:   hex.EncodeToString(rt.SHA256(payload)),
		Portable: hex.EncodeToString(rt.SHA256(portable)),
		Files:    scan.Files,
		Paths:    paths,
	})
}

func ciSnapshotSeed() []byte {
	payload := rulesBytes("ci-selective-v6")
	var v string
	if sys.Target() == sys.Windows {
		v = "windows"
	} else if sys.Target() == sys.Linux {
		v = "linux"
	} else {
		v = "macos"
	}
	ciFrame(&payload, v)
	var v2 string
	if sys.HostCPU() == sys.ARM {
		v2 = "aarch64"
	} else {
		v2 = "x86_64"
	}
	ciFrame(&payload, v2)
	return payload
}

func ciValidInputs(patterns, paths []string) bool {
	if len(patterns) == 0 {
		return false
	}
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "/") || strings.Contains(pattern, "..") || strings.Contains(pattern, "\\") {
			return false
		}
		var found bool
		found2 := false
		for _, path := range paths {
			if slopGlob(pattern, path) {
				found = true
				found2 = true
				break
			}
		}
		if !found2 {
			found = false
		}
		if !found {
			return false
		}
	}
	return true
}

func ciJobData(snapshotValue CiSnapshot, id, tools string, job CiJob, soft bool) []byte {
	data := rulesBytes(snapshotValue.Digest)
	if soft || !ciSharedPortable(job) {
		ciFrame(&data, id)
	}
	ciFrame(&data, tools)
	ciFrame(&data, ciJobDebug(job)+";soft="+strconv.FormatBool(soft))
	for _, rel := range snapshotValue.Paths {
		if ciMatches(job.Inputs, rel) {
			ciFrame(&data, rel)
			v, _ := snapshotValue.Files.Get(rel)
			ciFrame(&data, v)
		}
	}
	return data
}

type CiHashes struct {
	Local    rt.Map[string, string]
	Portable rt.Map[string, string]
}

func ciPortableKey(shared *CiShared, id string, digest, portable string, keys *rt.Map[string, string]) {
	if shared != nil && shared.Jobs.Has(id) {
		keys.Insert(id, hex.EncodeToString(rt.SHA256([]byte("portable:"+digest+":"+portable+":"+shared.Tree))))
	}
}

func ciHashes(h *Host, root string, wf CiWorkflow, waves [][]string, shared *CiShared) CiHashes {
	keys := CiHashes{Local: rt.Map[string, string]{}, Portable: rt.Map[string, string]{}}
	base, err := realPath(h, root)
	if err != nil {
		return keys
	}
	found := ciSnapshot(h, base, wf)
	if found == nil {
		return keys
	}
	snapshotValue := *found
	var hashes rt.Map[string, string]
	reviewed := h.Env.Var(reviewedConfigEnv) != nil
	cache := CiTools{Paths: rt.Map[string, *string]{}, Identities: rt.Map[string, string]{}}
	for _, wave := range waves {
		for _, id := range wave {
			job, ok := wf.Jobs.GetClone(id)
			if !ok {
				continue
			}
			if !ciValidInputs(job.Inputs, snapshotValue.Paths) || reviewed && slices.ContainsFunc(job.Steps, func(step CiStep) bool {
				return ciLocalSlop(step.Run)
			}) {
				continue
			}
			found2 := ciToolSignature(h, base, job, &cache)
			if found2 == nil {
				continue
			}
			tools := *found2
			data := ciJobData(snapshotValue, id, tools, job, wf.AllowSoftFail)
			if !ciAppendDependencies(&data, job.Needs, hashes) {
				continue
			}
			digest := hex.EncodeToString(rt.SHA256(data))
			hashes.Insert(id, digest)
			keys.Local.Insert(id, hex.EncodeToString(rt.SHA256([]byte("local:"+digest+":"+base))))
			ciPortableKey(shared, id, digest, snapshotValue.Portable, &keys.Portable)
		}
	}
	return keys
}

func ciAppendDependencies(data *[]byte, needs []string, hashes rt.Map[string, string]) bool {
	for _, dep := range needs {
		digest, ok := hashes.Get(dep)
		if !ok {
			return false
		}
		ciFrame(data, dep)
		ciFrame(data, digest)
	}
	return true
}

func ciIn(values []string, candidate string) bool {
	return slices.Contains(values, candidate)
}
