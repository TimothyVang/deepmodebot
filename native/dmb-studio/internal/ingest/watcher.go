package ingest

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"deepmodebot/dmb-studio/internal/store"
)

// Watcher passively tails local agy, claude, and omp CLI session files into Studio's SQLite runs table.
type Watcher struct {
	Store *store.Store
	Home  string

	mu   sync.Mutex
	seen map[string]int64 // filePath -> last mtime unix nano
}

func NewWatcher(st *store.Store) *Watcher {
	h, _ := os.UserHomeDir()
	return &Watcher{
		Store: st,
		Home:  h,
		seen:  make(map[string]int64),
	}
}

func (w *Watcher) Start(ctx context.Context) {
	go func() {
		w.ScanOnce(ctx)
		ticker := time.NewTicker(45 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w.ScanOnce(ctx)
			}
		}
	}()
}

// ScanOnce discovers recently modified agy/claude/omp transcripts and indexes summary runs into studio.db.
func (w *Watcher) ScanOnce(ctx context.Context) int {
	if w.Home == "" {
		return 0
	}
	type source struct {
		harness string
		glob    string
	}
	sources := []source{
		{"agy", filepath.Join(w.Home, ".gemini", "antigravity-cli", "brain", "*", ".system_generated", "logs", "transcript.jsonl")},
		{"claude", filepath.Join(w.Home, ".claude", "projects", "*", "*.jsonl")},
		{"omp", filepath.Join(w.Home, ".omp", "agent", "sessions", "*.jsonl")},
	}
	cutoff := time.Now().Add(-72 * time.Hour)
	ingested := 0
	for _, src := range sources {
		matches, _ := filepath.Glob(src.glob)
		for _, path := range matches {
			fi, err := os.Stat(path)
			if err != nil || fi.IsDir() || fi.ModTime().Before(cutoff) {
				continue
			}
			mtime := fi.ModTime().UnixNano()
			w.mu.Lock()
			prev := w.seen[path]
			if prev == mtime {
				w.mu.Unlock()
				continue
			}
			w.seen[path] = mtime
			w.mu.Unlock()

			if w.ingestTranscript(ctx, src.harness, path, fi) {
				ingested++
			}
		}
	}
	return ingested
}

func (w *Watcher) ingestTranscript(ctx context.Context, harnessID, path string, fi os.FileInfo) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()

	var firstPrompt string
	lineCount := 0
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 32*1024), 2*1024*1024)
	for scanner.Scan() {
		lineCount++
		if firstPrompt == "" && lineCount <= 40 {
			var obj map[string]any
			if json.Unmarshal(scanner.Bytes(), &obj) == nil {
				for _, k := range []string{"prompt", "text", "content", "user_input"} {
					if s, ok := obj[k].(string); ok && len(strings.TrimSpace(s)) > 4 {
						firstPrompt = strings.TrimSpace(s)
						if len(firstPrompt) > 220 {
							firstPrompt = firstPrompt[:220] + "..."
						}
						break
					}
				}
			}
		}
		if lineCount > 5000 {
			break
		}
	}
	if lineCount == 0 {
		return false
	}

	sum := sha256.Sum256([]byte(harnessID + ":" + filepath.Clean(path)))
	id := "cli-" + hex.EncodeToString(sum[:8])
	inRaw, _ := json.Marshal(map[string]any{
		"source_file": filepath.Base(path),
		"prompt":      firstPrompt,
		"events":      lineCount,
	})
	outRaw, _ := json.Marshal(map[string]any{
		"size_bytes": fi.Size(),
		"events":     lineCount,
	})
	name := harnessID + "-session:" + filepath.Base(filepath.Dir(path))
	if harnessID == "omp" {
		name = "omp-session:" + strings.TrimSuffix(filepath.Base(path), ".jsonl")
	}
	err = w.Store.UpsertRun(ctx, &store.RunRecord{
		ID:          id,
		TraceID:     id,
		SessionName: "cli-sessions",
		Name:        name,
		RunType:     "chain",
		Status:      "success",
		Harness:     harnessID,
		StartTime:   fi.ModTime().UTC().Format(time.RFC3339Nano),
		EndTime:     fi.ModTime().UTC().Format(time.RFC3339Nano),
		Inputs:      inRaw,
		Outputs:     outRaw,
		Tags:        []string{"auto-ingested", harnessID},
	})
	return err == nil
}
