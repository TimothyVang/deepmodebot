package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type SessionFile struct {
	Path    string
	Harness string
	File    string
	Label   string
}

type SessionWatcher struct {
	Home  string
	Next  int
	Seen  rt.Map[string, int64]
	Queue []SessionFile
}

func ingestFiles(h *Host, watcher *SessionWatcher, dir string, harness, parent string) {
	v, _ := h.Fs.List(dir)
	for _, entry := range v {
		file := entry.Name
		if !strings.HasSuffix(file, ".jsonl") || file == ".jsonl" {
			continue
		}
		label := parent
		if harness == "omp" {
			label = file
			for strings.HasSuffix(label, ".jsonl") {
				label = label[:len(label)-6]
			}
		}
		watcher.Queue = append(watcher.Queue, SessionFile{Path: nativeJoin(dir, file), Harness: harness, File: file, Label: label})
	}
}

func ingestScan(h *Host, watcher *SessionWatcher) {
	brain := nativeJoin(watcher.Home, ".gemini/antigravity-cli/brain")
	v, _ := h.Fs.List(brain)
	for _, entry := range v {
		path := nativeJoin(nativeJoin(brain, entry.Name), ".system_generated/logs/transcript.jsonl")
		watcher.Queue = append(watcher.Queue, SessionFile{Path: path, Harness: "agy", File: "transcript.jsonl", Label: "logs"})
	}
	projects := nativeJoin(watcher.Home, ".claude/projects")
	v2, _ := h.Fs.List(projects)
	for _, entry2 := range v2 {
		ingestFiles(h, watcher, nativeJoin(projects, entry2.Name), "claude", entry2.Name)
	}
	sessions := nativeJoin(watcher.Home, ".omp/agent/sessions")
	ingestFiles(h, watcher, sessions, "omp", "")
}

func ingestPrompt(line string) string {
	obj, err := jsonx.Parse(line)
	if err != nil {
		return ""
	}
	for _, key := range []string{"prompt", "text", "content", "user_input"} {
		raw, ok := obj.Get(key)
		if !ok {
			continue
		}
		value := rt.Trim(rt.Or(raw.AsString(), ""))
		if len(value) <= 4 {
			continue
		}
		if len(value) <= 220 {
			return value
		}
		cut := 220
		for !rt.CharBoundary(value, cut) {
			cut--
		}
		return value[:cut] + "..."
	}
	return ""
}

func ingestSummary(h *Host, path string) (int, string) {
	fd, err := h.Fs.Open(path, sys.OpenRead)
	if err != nil {
		return 0, ""
	}
	defer func() {
		_ = h.Fs.Close(fd)
	}()
	chunk := []byte(nil)
	pending := []byte(nil)
	count := 0
	prompt := ""
	for {
		chunk = chunk[:0]
		n, err := h.Fs.ReadSomeMax(fd, &chunk, 65536)
		if err != nil {
			break
		}
		if n == 0 && len(pending) == 0 {
			break
		}
		if n == 0 {
			lf := []byte{10}
			chunk = append(chunk, lf...)
		}
		bytesValue := chunk
		start := 0
		for i := range len(bytesValue) {
			if bytesValue[i] != 10 {
				continue
			}
			pending = append(pending, bytesValue[start:i]...)
			line, err := rt.Text(pending)
			if err != nil {
				return count, prompt
			}
			count++
			if count <= 40 && prompt == "" {
				prompt = ingestPrompt(line)
			}
			if count > 5000 {
				return count, prompt
			}
			pending = pending[:0]
			start = i + 1
		}
		pending = append(pending, bytesValue[start:len(bytesValue)]...)
		if n == 0 {
			break
		}
	}
	return count, prompt
}

func ingestTick(h *Host, watcher *SessionWatcher, db int) {
	if watcher.Home == "" {
		return
	}
	if len(watcher.Queue) == 0 {
		now := h.Clock.Now()
		if now < watcher.Next {
			return
		}
		watcher.Next = now + 45000000000
		ingestScan(h, watcher)
	}
	src, ok := rt.Pop(&watcher.Queue)
	if !ok {
		return
	}
	info, err := h.Fs.Stat(src.Path)
	if err != nil {
		return
	}
	if info.Kind != sys.KindFile || info.Modified.Ns < h.Clock.Wall().Ns-259200000000000 {
		return
	}
	v, _ := watcher.Seen.Get(src.Path)
	if v == info.Modified.Ns {
		return
	}
	count, prompt := ingestSummary(h, src.Path)
	if count == 0 {
		return
	}
	hash := hex.EncodeToString(rt.SHA256([]byte(src.Harness + ":" + src.Path)))
	id := "cli-" + hash[:16]
	stamp, err := jsonx.Parse(jsonx.Encode(traceIso(info.Modified)))
	if err != nil {
		return
	}
	inputs, err := jsonx.Parse("{\"source_file\":" + jsonx.Encode(src.File) + ",\"prompt\":" + jsonx.Encode(prompt) + ",\"events\":" + strconv.Itoa(count) + "}")
	if err != nil {
		return
	}
	outputs, err := jsonx.Parse("{\"size_bytes\":" + strconv.Itoa(info.Len) + ",\"events\":" + strconv.Itoa(count) + "}")
	if err != nil {
		return
	}
	item := TracePayload{
		ID:          id,
		SessionName: "cli-sessions",
		Name:        src.Harness + "-session:" + src.Label,
		StartTime:   stamp,
		EndTime:     stamp,
		Inputs:      inputs,
		Outputs:     outputs,
		Tags:        []string{"auto-ingested", src.Harness},
		Extra:       jsonx.Value{},
	}
	if rt.Try(traceStore(h, db, item, src.Harness)).Err == nil {
		watcher.Seen.Insert(src.Path, info.Modified.Ns)
	}
}
