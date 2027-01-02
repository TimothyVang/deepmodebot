package dmb

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func boardDigest(h *Host, path string) string {
	info, err := h.Fs.Stat(path)
	if err != nil {
		return "missing"
	}
	if info.Kind != sys.KindFile {
		return "nonfile"
	}
	return fileContentDigest(h, path)
}

func fileContentDigest(h *Host, path string) string {
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return "missing"
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	hash := sha256.New()
	chunk := []byte(nil)
	for {
		chunk = chunk[:0]
		n, err := h.Fs.ReadSomeMax(fd, &chunk, 65536)
		if err != nil {
			return "missing"
		}
		if n == 0 {
			break
		}
		hash.Write(chunk)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func boardGit(h *Host, root string, args []string) *string {
	cmd := sys.NewCommand("git")
	cmd.Args = []string{"-C", root}
	for _, arg := range args {
		cmd.Args = append(cmd.Args, arg)
	}
	env := []string{"GIT_OPTIONAL_LOCKS=0"}
	for _, pair := range h.Env.Entries() {
		key, err := rt.Text(pair.Key)
		if err != nil {
			continue
		}
		if childKey(key) == childKey("GIT_OPTIONAL_LOCKS") {
			continue
		}
		value, err := rt.Text(pair.Value)
		if err != nil {
			continue
		}
		env = append(env, key+"="+value)
	}
	cmd.Env = new(env)
	output, err := h.Process.Run(cmd)
	if err != nil {
		return nil
	}
	if output.Status != sys.ExitCode(0) {
		return nil
	}
	return new(output.Stdout)
}

func boardLinkedWorktree(h *Host, root, path string) bool {
	if !strings.HasPrefix(path, ".worktrees/") || !strings.HasSuffix(path, "/") || len(path) <= 12 {
		return false
	}
	name := path[11 : len(path)-1]
	if strings.Contains(name, "/") {
		return false
	}
	dir := nativeJoin(root, ".worktrees/"+name)
	v, _ := h.Fs.ReadText(nativeJoin(dir, ".git"))
	pointer := rt.Trim(v)
	if !strings.HasPrefix(pointer, "gitdir:") {
		return false
	}
	gitdir := nativeJoin(dir, rt.Trim(pointer[7:len(pointer)]))
	for _, file := range []string{"commondir", "HEAD"} {
		info, err := h.Fs.Stat(nativeJoin(gitdir, file))
		if err != nil {
			return false
		}
		if info.Kind != sys.KindFile {
			return false
		}
	}
	return true
}

func boardTreeIgnored(path string) bool {
	return path == ".scratch" || strings.HasPrefix(path, ".scratch/") || strings.Contains(path, "__pycache__")
}

func boardModes(h *Host, root string, index, status string) rt.Map[string, string] {
	var modes rt.Map[string, string]
	for _, record := range rt.Split(index, "\x00") {
		tab, ok := rt.Find(record, "\t")
		if !ok {
			continue
		}
		path := record[tab+1 : len(record)]
		if boardTreeIgnored(path) {
			continue
		}
		mode, _ := rt.At(rt.Fields(record[:tab]), 0)
		modes.Insert(path, mode)
	}
	source := false
	for _, row := range rt.Split(status, "\x00") {
		if source {
			source = false
			continue
		}
		if len(row) < 4 {
			continue
		}
		code := row[:2]
		source = strings.Contains(code, "R") || strings.Contains(code, "C")
		path := row[3:len(row)]
		if boardTreeIgnored(path) || code == "??" && boardLinkedWorktree(h, root, path) {
			continue
		}
		if modes.Lookup(path) == nil {
			modes.Insert(path, "")
		}
	}
	return modes
}

type BoardScope struct {
	Command  string
	Patterns []string
	Hash     rt.Hash
}

type BoardHashes struct {
	Full   rt.Hash
	Owned  []string
	Scopes []BoardScope
}

type BoardSnapshot struct {
	Tree   string
	Proofs rt.Map[string, string]
}

func boardScopes(h *Host, root, header string, hashes *BoardHashes) {
	text, err := h.Fs.ReadText(nativeJoin(root, ".deepmodebot/ci.yml"))
	if err != nil {
		return
	}
	if !strings.Contains(text, "proof-command:") {
		return
	}
	wf := ciParse(text)
	if err := ciValidate(wf); err != nil {
		return
	}
	var commands rt.Map[string, []string]
	for _, id := range wf.Jobs.Keys() {
		found := wf.Jobs.Lookup(id)
		if found == nil {
			return
		}
		job := *found
		hashes.Owned = append(hashes.Owned, rt.Clone(job.Inputs)...)
		if job.ProofCommand == "" {
			continue
		}
		if len(job.Inputs) == 0 || !(len(job.Needs) == 0) {
			return
		}
		inputs, _ := commands.GetClone(job.ProofCommand)
		inputs = append(inputs, rt.Clone(job.Inputs)...)
		commands.Insert(job.ProofCommand, inputs)
	}
	for _, command := range commands.Keys() {
		hash := sha256.New()
		hash.Write([]byte("proof-inputs-v1:" + header + ":" + hex.EncodeToString(rt.SHA256([]byte(text))) + ":" + jsonx.Encode(command) + "\n"))
		v, _ := commands.GetClone(command)
		hashes.Scopes = append(hashes.Scopes, BoardScope{Command: command, Patterns: v, Hash: hash})
	}
}

func boardHashEntry(hashes *BoardHashes, path, blob string) {
	hashes.Full.Write([]byte("F:" + path + ":" + blob + "\n"))
	if len(hashes.Scopes) == 0 {
		return
	}
	shared := ciSharedConfig(path) || !ciMatches(hashes.Owned, path)
	for i := range len(hashes.Scopes) {
		if shared || ciMatches(hashes.Scopes[i].Patterns, path) {
			hashes.Scopes[i].Hash.Write([]byte("F:" + jsonx.Encode(path) + ":" + blob + "\n"))
		}
	}
}

func boardGitHash(h *Host, root string, modes rt.Map[string, string], hashes *BoardHashes) {
	paths := slices.Clone(modes.Keys())
	rt.Sort(paths)
	for _, path := range paths {
		full := nativeJoin(root, path)
		info, err := h.Fs.Lstat(full)
		if err != nil {
			continue
		}
		var blob string
		if info.Kind == sys.KindSymlink {
			target, err := h.Fs.ReadLink(full)
			if err != nil {
				continue
			}
			blob = "120000 " + hex.EncodeToString(rt.SHA256([]byte(target)))
		} else if info.Kind != sys.KindFile {
			blob = "nonfile"
		} else {
			var mode string
			if sys.Target() == sys.Windows {
				indexed, _ := modes.Get(path)
				if indexed == "" {
					mode = "100644"
				} else {
					mode = indexed
				}
			} else if info.Mode&73 != 0 {
				mode = "100755"
			} else {
				mode = "100644"
			}
			blob = mode + " " + boardDigest(h, full)
		}
		boardHashEntry(hashes, path, blob)
	}
}

func boardWalkHash(h *Host, root string, hashes *BoardHashes) {
	skip := []string{".git", ".scratch", ".worktrees", "__pycache__", "node_modules", ".venv", "venv", "target", "dist", "build", ".next", ".nuxt", "vendor", "out"}
	stack := []string{""}
	var files []string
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
		for _, entry := range entries {
			var rel string
			if dir == "" {
				rel = entry.Name
			} else {
				rel = dir + "/" + entry.Name
			}
			if entry.Kind == sys.KindDir {
				if !slices.Contains(skip, entry.Name) {
					stack = append(stack, rel)
				}
			} else if entry.Kind == sys.KindFile {
				// Rust PathBuf orders components separately, so "a/b" precedes "a.txt".
				files = append(files, rt.Replace(rel, "/", "\x00"))
			}
		}
	}
	rt.Sort(files)
	for _, key := range files {
		rel := rt.Replace(key, "\x00", "/")
		name := rt.Replace(rel, "\\", "/")
		boardHashEntry(hashes, name, boardDigest(h, nativeJoin(root, rel)))
	}
}

func boardSnapshot(h *Host, root string, scoped bool) BoardSnapshot {
	hashes := BoardHashes{Full: sha256.New()}
	v, err := realPath(h, root)
	if err != nil {
		v = root
	}
	header := jsonx.Encode(v)
	hashes.Full.Write([]byte("ROOT:" + header + "\n"))
	if scoped {
		boardScopes(h, root, header, &hashes)
	}
	git := false
	v2, _ := h.Fs.Exists(nativeJoin(root, ".git"))
	if v2 {
		if found := boardGit(h, root, []string{"ls-files", "-s", "-z"}); found != nil {
			if found2 := boardGit(h, root, []string{"status", "--porcelain=v1", "-uall", "-z"}); found2 != nil {
				boardGitHash(h, root, boardModes(h, root, *found, *found2), &hashes)
				git = true
			}
		}
	}
	if !git {
		boardWalkHash(h, root, &hashes)
	}
	var proofs rt.Map[string, string]
	for i := range hashes.Scopes {
		proofs.Insert(hashes.Scopes[i].Command, hex.EncodeToString(hashes.Scopes[i].Hash.Sum(nil)))
	}
	return BoardSnapshot{Tree: hex.EncodeToString(hashes.Full.Sum(nil)), Proofs: proofs}
}

func boardTree(h *Host, root string) string {
	return boardSnapshot(h, root, false).Tree
}

func boardStamp(snapshotValue BoardSnapshot, row BoardSpec) string {
	if row.ProofKind == "cmd" || row.ProofKind == "test" {
		if found := snapshotValue.Proofs.Lookup(row.ProofCmd); found != nil && row.Subchecks.Encode() == "[]" {
			return *found
		}
	}
	return snapshotValue.Tree
}
