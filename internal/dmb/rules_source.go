package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Match the checked-in native/data/rule-paths.json catalog.
var ruleSourceNames []string = []string{"agents.md", "agents.override.md", "agents.local.md", "agent.md", "claude.md", "claude.local.md", "gemini.md", ".cursorrules", ".windsurfrules", ".clinerules", ".roorules", ".rules"}

var ruleSourceFiles []string = []string{".github/copilot-instructions.md", ".omp/rules.md", ".omp/system.md", ".omp/append_system.md", ".claude/settings.json", ".claude/settings.local.json", ".codex/config.toml", ".gemini/settings.json", ".deepmodebot.json", ".deepmodebot/policy.xml"}

var ruleSourceDirs []string = []string{"/.claude/rules/", "/.claude/skills/", "/.claude/agents/", "/.claude/commands/", "/.omp/rules/", "/.omp/skills/", "/.omp/agents/", "/.omp/commands/", "/.agents/rules/", "/.agents/skills/", "/.agents/workflows/", "/.agent/rules/", "/.agent/skills/", "/.agent/workflows/", "/.cursor/rules/", "/.windsurf/rules/", "/.devin/rules/", "/.devin/skills/", "/.clinerules/", "/.roo/rules/", "/.kiro/steering/", "/.continue/rules/", "/.amazonq/rules/", "/.github/instructions/", "/.codex/rules/", "/.codex/agents/"}

var ruleHomeFiles []string = []string{".omp/agent/AGENTS.md", ".omp/agent/RULES.md", ".omp/agent/SYSTEM.md", ".omp/agent/APPEND_SYSTEM.md", ".omp/agent/config.yml", ".omp/agent/mcp.json", ".claude/CLAUDE.md", ".claude/settings.json", ".claude/settings.local.json", ".codex/AGENTS.md", ".codex/config.toml", ".codex/hooks.json", ".gemini/GEMINI.md", ".gemini/settings.json", ".gemini/config/hooks.json", ".gemini/config/mcp_config.json"}

var ruleHomeDirs []string = []string{".omp/agent/hooks", ".omp/agent/rules", ".omp/agent/skills", ".omp/agent/commands", ".omp/agent/agents", ".omp/agent/extensions", ".claude/hooks", ".claude/rules", ".claude/skills", ".claude/agents", ".claude/commands", ".codex/rules", ".codex/agents", ".codex/prompts", ".gemini/config/skills", ".gemini/config/rules", ".gemini/config/workflows", ".agents/skills", ".agents/rules", ".agents/workflows"}

func rulesNorm(raw string) string {
	path := rt.Replace(raw, "\\", "/")
	start := 0
	for strings.HasPrefix(path[start:len(path)], "./") {
		start += 2
	}
	end := len(path)
	for end > start && path[end-1] == 47 {
		end--
	}
	return path[start:end]
}

func rulesHome(h *Host) string {
	home := homeDir(h)
	v, err := realPath(h, home)
	if err != nil {
		v = home
	}
	return v
}

func rulesUser(h *Host, root string) bool {
	home := rulesHome(h)
	base, err := normCompareKey(h, home)
	if err != nil {
		base = fenceCase(rulesNorm(home))
	}
	v, err := normCompareKey(h, root)
	if err != nil {
		v = fenceCase(rulesNorm(root))
	}
	return v == base
}

func rulesRoot(h *Host, start string) string {
	resolved, err := realPath(h, start)
	if err != nil {
		resolved = start
	}
	roots, _ := gitProjectRoots(h, resolved)
	if roots != nil && !(len(*roots) == 0) {
		return (*roots)[0]
	}
	return resolved
}

func rulesStore(rel string) bool {
	low := rt.AsciiLower(rulesNorm(rel))
	return low == ".deepmodebot/rules" || strings.HasPrefix(low, ".deepmodebot/rules/")
}

func rulesSkipSegment(segment string) bool {
	switch segment {
	case ".git", "node_modules", ".scratch", ".worktrees":
		return true
	default:
		return false
	}
}

func rulesMatches(rel string, user bool) bool {
	low := rt.AsciiLower(rulesNorm(rel))
	if low == "" || strings.HasPrefix(low, "/") || rulesStore(low) {
		return false
	}
	parts := rt.Split(low, "/")
	if slices.Contains(parts, "..") {
		return false
	}
	base, _ := rt.Pop(&parts)
	for _, part := range parts {
		if rulesSkipSegment(part) {
			return false
		}
	}
	if user {
		for _, name := range ruleHomeFiles {
			if low == rt.AsciiLower(name) {
				return true
			}
		}
		for _, dir := range ruleHomeDirs {
			if strings.HasPrefix(low, dir+"/") {
				return true
			}
		}
		return false
	}
	if slices.Contains(ruleSourceNames, base) || slices.Contains(ruleSourceFiles, low) {
		return true
	}
	padded := "/" + low
	for _, dir := range ruleSourceDirs {
		if strings.Contains(padded, dir) {
			return true
		}
	}
	return false
}

func rulesProjectPath(rel string) bool {
	return rulesMatches(rel, false)
}

func rulesUserPath(rel string) bool {
	return rulesMatches(rel, true)
}

func rulesPath(h *Host, root, rel string) bool {
	return rulesMatches(rel, rulesUser(h, root))
}

func rulesIsh(rel string) bool {
	return rulesProjectPath(rel) || rulesProjectPath(rulesNorm(rel)+"/x")
}

func rulesClean(text string) string {
	out := ""
	for c := range rt.Chars(text) {
		if c <= 8 || c >= 11 && c <= 31 || c >= 127 && c <= 159 || c >= 0x200b && c <= 0x200f || c >= 0x202a && c <= 0x202e || c >= 0x2066 && c <= 0x2069 {
			cqUtf16Escape(&out, c)
		} else {
			out += string(rune(c))
		}
	}
	return out
}

func rulesEol(bytesValue []byte) []byte {
	data := bytesValue
	if rt.FindByte(data, 0, len(data), 0) < len(data) {
		return slices.Clone(bytesValue)
	}
	out := []byte(nil)
	start := 0
	for start < len(data) {
		cr := rt.FindByte(data, start, len(data), 13)
		out = append(out, data[start:cr]...)
		if cr == len(data) {
			break
		}
		start = cr + 1
		if start == len(data) || data[start] != 10 {
			out = append(out, 13)
		}
	}
	return out
}

func rulesGitBytes(h *Host, root string, args []string) *[]byte {
	cmd := sys.NewCommand("git")
	cmd.Cwd = root
	cmd.Args = slices.Clone(args)
	opts := sys.SpawnOptions{Stdin: sys.StdinNull, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return nil
	}
	data := []byte(nil)
	for {
		n, err := child.ReadStdout(&data)
		if err != nil {
			child.Abort()
			return nil
		}
		if n == 0 {
			break
		}
	}
	status, err := child.CloseExit()
	if err != nil {
		return nil
	}
	if status != sys.ExitCode(0) {
		return nil
	}
	return new(data)
}

func rulesGitList(h *Host, root string, args []string) []string {
	found := rulesGitBytes(h, root, args)
	if found == nil {
		return []string{}
	}
	var paths []string
	for _, name := range rt.Split(rt.Lossy(*found), "\x00") {
		if !(name == "") {
			paths = append(paths, name)
		}
	}
	return paths
}

func rulesRead(h *Host, root string, staged bool, rel string) *[]byte {
	if staged {
		found := rulesGitBytes(h, root, []string{"cat-file", "blob", ":" + rel})
		if found == nil {
			return nil
		}
		return new(rulesEol(*found))
	}
	path, err := rulesSafeTarget(h, root, rel, true)
	if err != nil {
		return nil
	}
	info, err := h.Fs.Lstat(path)
	if err != nil {
		return nil
	}
	if info.Kind == sys.KindSymlink {
		target, err := h.Fs.ReadLink(path)
		if err != nil {
			return nil
		}
		return new(rulesBytes(target))
	}
	if info.Kind != sys.KindFile {
		return nil
	}
	data, err := h.Fs.Read(path)
	if err != nil {
		return nil
	}
	return new(rulesEol(data))
}

func rulesLink(h *Host, root string, staged bool, rel string) bool {
	if staged {
		for _, entry := range rulesGitList(h, root, []string{"--literal-pathspecs", "ls-files", "-s", "-z", "--", rel}) {
			if strings.HasPrefix(entry, "120000 ") && strings.HasSuffix(entry, "\t"+rel) {
				return true
			}
		}
		return false
	}
	info, err := h.Fs.Lstat(nativeJoin(root, rel))
	if err != nil {
		return false
	}
	return info.Kind == sys.KindSymlink
}

func rulesWalkDir(entries []sys.DirEntry, dir string, user bool, found *rt.Set[string], stack *[]string) {
	for _, entry := range entries {
		name := entry.Name
		var rel string
		if dir == "" {
			rel = name
		} else {
			rel = dir + "/" + name
		}
		if entry.Kind == sys.KindDir {
			var segment string
			if user {
				segment = name
			} else {
				segment = rt.AsciiLower(name)
			}
			if !rulesSkipSegment(segment) {
				*stack = append(*stack, rel)
			}
		} else if !user || entry.Kind == sys.KindFile || entry.Kind == sys.KindSymlink {
			found.Insert(rt.Replace(rel, "\\", "/"))
		}
	}
}

func rulesUserEntries(h *Host, root string, found *rt.Set[string], stack *[]string) {
	for _, file := range ruleHomeFiles {
		info, err := h.Fs.Lstat(nativeJoin(root, file))
		if err != nil {
			continue
		}
		if info.Kind != sys.KindDir {
			found.Insert(file)
		}
	}
	for _, top := range ruleHomeDirs {
		info, err := h.Fs.Lstat(nativeJoin(root, top))
		if err != nil {
			continue
		}
		if info.Kind == sys.KindSymlink {
			found.Insert(top)
		}
		if info.Kind == sys.KindDir {
			*stack = append(*stack, top)
		}
	}
}

func rulesWalk(h *Host, root string, user bool) []string {
	var found rt.Set[string]
	var stack []string
	if user {
		rulesUserEntries(h, root, &found, &stack)
	} else {
		stack = append(stack, "")
	}
	for !(len(stack) == 0) {
		dir, ok := rt.Pop(&stack)
		if !ok {
			break
		}
		var entries []sys.DirEntry
		if dir == "" {
			v, _ := h.Fs.List(root)
			entries = v
		} else {
			v, _ := h.Fs.List(nativeJoin(root, dir))
			entries = v
		}
		rulesWalkDir(entries, dir, user, &found, &stack)
	}
	return slopUnique(found)
}

func rulesFiles(h *Host, root string, staged bool) []string {
	user := !staged && rulesUser(h, root)
	var paths []string
	if staged {
		paths = rulesGitList(h, root, []string{"ls-files", "-z", "--cached"})
	} else {
		paths = rulesWalk(h, root, user)
	}
	var out []string
	for _, rel := range paths {
		if rulesMatches(rel, user) {
			out = append(out, rel)
		}
	}
	return out
}

func rulesUnsafeTarget(rel, target string) bool {
	tValue := rt.Replace(target, "\\", "/")
	if strings.HasPrefix(tValue, "/") || len(tValue) >= 2 && tValue[1] == 58 && (tValue[0] >= 65 && tValue[0] <= 90 || tValue[0] >= 97 && tValue[0] <= 122) {
		return true
	}
	parts := rt.Split(rel, "/")
	_, _ = rt.Pop(&parts)
	parent := strings.Join(parts, "/")
	var joined string
	if parent == "" {
		joined = tValue
	} else {
		joined = parent + "/" + tValue
	}
	var names []string
	for _, component := range rt.Split(joined, "/") {
		if component == "" || component == "." {
			continue
		}
		if component == ".." {
			if len(names) == 0 {
				return true
			}
			_, _ = rt.Pop(&names)
		} else {
			names = append(names, component)
		}
	}
	return !rulesIsh(strings.Join(names, "/"))
}

func rulesStagedLinks(h *Host, root string) rt.Map[string, string] {
	var links rt.Map[string, string]
	for _, entry := range rulesGitList(h, root, []string{"ls-files", "-s", "-z"}) {
		if !strings.HasPrefix(entry, "120000 ") {
			continue
		}
		tab, ok := rt.Find(entry, "\t")
		if !ok {
			continue
		}
		rel := entry[tab+1 : len(entry)]
		if !rulesIsh(rel) {
			continue
		}
		fields := rt.Fields(entry[:tab])
		if len(fields) >= 3 {
			links.Insert(rel, fields[1])
		}
	}
	return links
}

func rulesUntracked(h *Host, root string, staged bool) rt.Map[string, string] {
	var bad rt.Map[string, string]
	if staged {
		links := rulesStagedLinks(h, root)
		var blobs rt.Map[string, string]
		for _, rel := range links.Keys() {
			sha, ok := links.Get(rel)
			if !ok {
				continue
			}
			if !blobs.Has(sha) {
				found := rulesGitBytes(h, root, []string{"cat-file", "blob", sha})
				if found == nil {
					found = new([]byte(nil))
				}
				raw := *found
				blobs.Insert(sha, rt.Lossy(raw))
			}
			target, _ := blobs.Get(sha)
			if rulesUnsafeTarget(rel, target) {
				bad.Insert(rel, target)
			}
		}
	} else if !rulesUser(h, root) {
		bad = rulesBadLinks(h, root, bad)
	}
	return bad
}

func rulesBadLinks(h *Host, root string, bad rt.Map[string, string]) rt.Map[string, string] {
	for _, rel := range rulesWalk(h, root, false) {
		if !rulesIsh(rel) || !rulesLink(h, root, false, rel) {
			continue
		}
		target, err := h.Fs.ReadLink(nativeJoin(root, rel))
		if err != nil {
			continue
		}
		if rulesUnsafeTarget(rel, target) {
			bad.Insert(rel, target)
		}
	}
	return bad
}

// Request one blob per round trip. Git echoes absent names verbatim, including
// spaces. Treat only valid object headers as a promise of a following payload.
func rulesBatchBlob(child *sys.Child, rel, prefixValue string, normalize bool) (*[]byte, error) {
	if err := child.WriteAll([]byte(prefixValue + rel + "\n")); err != nil {
		return nil, err
	}
	data := []byte(nil)
	offset := 0
	for {
		v, err := child.ReadStdout(&data)
		if err != nil {
			return nil, err
		}
		if v == 0 {
			return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
		}
		offset = rt.FindByte(data, offset, len(data), 10)
		if offset < len(data) {
			break
		}
	}
	header := rt.Split(rt.Lossy(data[:offset]), " ")
	if len(header) != 3 || strings.Contains(header[0], ":") {
		return nil, nil
	}
	size, err := rt.ParseCount(header[2])
	if err != nil {
		return nil, nil
	}
	offset++
	if size >= math.MaxInt-offset {
		return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
	}
	end := offset + size
	for len(data) <= end {
		v2, err := child.ReadStdout(&data)
		if err != nil {
			return nil, err
		}
		if v2 == 0 {
			return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
		}
	}
	if len(data) != end+1 || data[end] != 10 {
		return nil, sys.IoError{Kind: sys.Invalid, Path: "git cat-file"}
	}
	if header[1] != "blob" {
		return nil, nil
	}
	return new(rulesBlobPayload(data[offset:end], normalize)), nil
}

func rulesBlobPayload(data []byte, normalize bool) []byte {
	bytesValue := []byte(nil)
	bytesValue = append(bytesValue, data...)
	if normalize {
		return rulesEol(bytesValue)
	}
	return bytesValue
}

func rulesReadBatch(h *Host, root string, paths []string, result *rt.Map[string, []byte], prefixValue string, normalize bool) int {
	cmd := sys.NewCommand("git")
	cmd.Cwd = root
	cmd.Args = []string{"cat-file", "--batch"}
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return 0
	}
	count := 0
	for _, path := range paths {
		if strings.Contains(path, "\n") || strings.Contains(path, "\r") {
			break
		}
		blob, err := rulesBatchBlob(child, path, prefixValue, normalize)
		if err != nil {
			child.Abort()
			return count
		}
		if blob != nil {
			result.Insert(path, slices.Clone(*blob))
		}
		count++
	}
	child.CloseStdin()
	if _, err := child.CloseExit(); err != nil {
		return count
	}
	return count
}

func rulesReadMany(h *Host, root string, staged bool, names rt.Set[string]) rt.Map[string, []byte] {
	var out rt.Map[string, []byte]
	paths := slopUnique(names)
	var start int
	if staged && !(len(paths) == 0) {
		start = rulesReadBatch(h, root, paths, &out, ":", true)
	} else {
		start = 0
	}
	end := len(paths)
	for i := start; i < end; i++ {
		if found := rulesRead(h, root, staged, paths[i]); found != nil {
			out.Insert(paths[i], slices.Clone(*found))
		}
	}
	return out
}

func rulesState(h *Host, root string, staged bool, ledger jsonx.Value, memory bool) (RuleState, error) {
	approved := rulesApproved(ledger)
	var files rt.Set[string]
	var snapshots rt.Set[string]
	for _, rel := range rulesFiles(h, root, staged) {
		files.Insert(rel)
	}
	for _, key := range approved.Keys() {
		if strings.HasPrefix(key, "memory:") {
			if !memory {
				continue
			}
		} else {
			files.Insert(key)
		}
		sha, ok := approved.Get(key)
		if !ok {
			continue
		}
		if len(sha) != 64 || strings.Contains(sha, "/") || strings.Contains(sha, "\\") {
			continue
		}
		snapshots.Insert(rulesBlobs + "/" + sha)
	}
	current := rulesReadMany(h, root, staged, files)
	if memory && (staged || !rulesUser(h, root)) {
		mem, err := rulesMemory(h, root)
		if err != nil {
			return RuleState{}, err
		}
		for _, key2 := range mem.Keys() {
			data, ok := mem.GetClone(key2)
			if !ok {
				continue
			}
			current.Insert(key2, data)
		}
	}
	blobs := rulesReadMany(h, root, staged, snapshots)
	var kept rt.Map[string, []byte]
	kept = rulesKeptBlobs(memory, approved, blobs, kept)
	return RuleState{Current: current, Kept: kept}, nil
}

func rulesKeptBlobs(memory bool, approved rt.Map[string, string], blobs, kept rt.Map[string, []byte]) rt.Map[string, []byte] {
	for _, key2 := range approved.Keys() {
		if !memory && strings.HasPrefix(key2, "memory:") {
			continue
		}
		sha, ok := approved.Get(key2)
		if !ok {
			continue
		}
		data, ok2 := blobs.GetClone(rulesBlobs + "/" + sha)
		if !ok2 {
			continue
		}
		if hex.EncodeToString(rt.SHA256(data)) == sha {
			kept.Insert(key2, data)
		}
	}
	return kept
}
