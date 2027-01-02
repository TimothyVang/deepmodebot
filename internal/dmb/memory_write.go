package dmb

import (
	"encoding/hex"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type MemoryWrite struct {
	Key      string
	Kind     string
	Content  string
	Tags     string
	Source   string
	Priority int64
	TtlHours float64
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *MemoryWrite) SetDefaults() {
	v.Priority = 2
}

// Rust trims Unicode whitespace before applying the scalar limit.
func trimMemory(text string, limit int) string {
	var result strings.Builder
	count := 0
	end := 0
	for c := range rt.Chars(text) {
		space := rt.IsSpace(c)
		if space && count == 0 {
			continue
		}
		if count < limit {
			result.WriteRune(rune(c))
			count++
		}
		if !space {
			end = len(result.String())
			if count == limit {
				break
			}
		}
	}
	return result.String()[:end]
}

func sortedTags(tags string, normalize bool) string {
	var seen rt.Set[string]
	var result []string
	for _, raw := range rt.Split(tags, ",") {
		var tag string
		if normalize {
			tag = rt.AsciiLower(trimMemory(raw, math.MaxInt))
		} else {
			tag = raw
		}
		if !(tag == "") && seen.Insert(tag) {
			result = append(result, tag)
		}
	}
	rt.Sort(result)
	return strings.Join(result, ",")
}

func cleanMemory(note *MemoryWrite) error {
	kinds := []string{"fact", "decision", "gotcha", "convention", "ci_result", "hotspot", "handoff"}
	if !slices.Contains(kinds, note.Kind) {
		expected := rt.Replace(jsonx.Encode(kinds), ",", ", ")
		return DbError{Message: "invalid kind " + jsonx.Encode(note.Kind) + "; expected one of " + expected}
	}
	note.Priority = rt.Clamp(note.Priority, 0, 3)
	note.Content = trimMemory(note.Content, 2048)
	if note.Content == "" {
		return DbError{Message: "content must be non-empty"}
	}
	note.Tags = sortedTags(note.Tags, true)
	return nil
}

func estimateTokens(key string, content, source string) int64 {
	count := utf8.RuneCountInString(key) + utf8.RuneCountInString(content) + utf8.RuneCountInString(source)
	return int64((count + 32) / 4)
}

func contentDigest(kind, content string) string {
	var normalized strings.Builder
	space := false
	for c := range rt.Chars(content) {
		if rt.IsSpace(c) {
			space = !(normalized.String() == "")
		} else {
			if space {
				normalized.WriteString(" ")
				space = false
			}
			normalized.WriteRune(rune(rt.LowerChar(c)))
			if c == 0x130 {
				normalized.WriteRune(rune(uint32(0x307)))
			}
		}
	}
	hash := hex.EncodeToString(rt.SHA256([]byte(kind + ":" + normalized.String())))
	return hash[:16]
}

type WriteReceipt struct {
	ContentHash string  `json:"content_hash,required"`
	DB          *string `json:"db,omitempty"`
	Key         string  `json:"key,required"`
	Status      string  `json:"status,required"`
	TokensEst   int64   `json:"tokens_est,required"`
}

type DuplicateMemory struct {
	ID   int64
	Key  string
	Tags string
}

func findDuplicate(db int, note MemoryWrite, digest string) (*DuplicateMemory, error) {
	sql := "SELECT id,key,tags FROM memories WHERE content_hash=?1 AND kind=?2 AND key!=?3"
	stmt, err := prepareBound(db, sql, []Param{ParamText{digest}, ParamText{note.Kind}, ParamText{note.Key}})
	if err != nil {
		return nil, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return nil, err
	}
	if !v {
		return nil, nil
	}
	return new(DuplicateMemory{ID: SqliteNumber(stmt, 0), Key: columnText(stmt, 1), Tags: columnText(stmt, 2)}), nil
}

func hasMemoryKey(db int, key string) (bool, error) {
	stmt, err := prepareBound(db, "SELECT id FROM memories WHERE key=?1", []Param{ParamText{key}})
	if err != nil {
		return false, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return false, err
	}
	return v, nil
}

// The caller has normalized and screened all fields before opening the write transaction.
func persistMemory(db int, path string, note MemoryWrite, now float64) (_ string, err error) {
	digest := contentDigest(note.Kind, note.Content)
	tokens := estimateTokens(note.Key, note.Content, note.Source)
	var expiry Param
	if note.TtlHours > 0.0 {
		expiry = ParamReal{now + note.TtlHours*3600.0}
	} else {
		expiry = ParamNull{}
	}
	if err := execute(db, "BEGIN IMMEDIATE"); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			_ = execute(db, "ROLLBACK")
		}
	}()
	receipt := WriteReceipt{ContentHash: digest, TokensEst: tokens, Key: note.Key, Status: "inserted"}
	v, err := findDuplicate(db, note, digest)
	if err != nil {
		return "", err
	}
	if v != nil {
		merged := sortedTags(v.Tags+","+note.Tags, false)
		sql := "UPDATE memories SET priority=MIN(priority,?1),tags=?2,updated_at=?3,expires_at=?4 WHERE id=?5"
		if err := executeBound(db, sql, []Param{ParamInteger{note.Priority}, ParamText{merged}, ParamReal{now}, expiry, ParamInteger{v.ID}}); err != nil {
			return "", err
		}
		receipt.Key = v.Key
		receipt.Status = "deduped"
	} else {
		insert := "INSERT INTO memories(key,kind,priority,content,tags,source,content_hash,tokens_est,hits,created_at,updated_at,last_accessed,expires_at) VALUES (?1,?2,?3,?4,?5,?6,?7,?8,0,?9,?9,?9,?10)"
		update := "UPDATE memories SET kind=?2,priority=?3,content=?4,tags=?5,source=?6,content_hash=?7,tokens_est=?8,updated_at=?9,expires_at=?10 WHERE key=?1"
		exists, err := hasMemoryKey(db, note.Key)
		if err != nil {
			return "", err
		}
		var v2 string
		if exists {
			v2 = update
		} else {
			v2 = insert
		}
		if err := executeBound(db, v2, []Param{ParamText{note.Key}, ParamText{note.Kind}, ParamInteger{note.Priority}, ParamText{note.Content}, ParamText{note.Tags}, ParamText{note.Source}, ParamText{digest}, ParamInteger{tokens}, ParamReal{now}, expiry}); err != nil {
			return "", err
		}
		if exists {
			receipt.Status = "updated"
		}
		receipt.DB = new(path)
	}
	if err := execute(db, "COMMIT"); err != nil {
		return "", err
	}
	json := jsonx.Encode(receipt)
	v3, err := jsonx.Pretty(json)
	if err != nil {
		v3 = json
	}
	return v3, nil
}

func writeMemory(path string, note MemoryWrite, now float64) (string, error) {
	db, err := openDB(path, false)
	if err != nil {
		return "", err
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "PRAGMA busy_timeout=5000; PRAGMA mmap_size=0; PRAGMA cache_size=-8000;"); err != nil {
		return "", err
	}
	if err := initSchema(db); err != nil {
		return "", err
	}
	v, err := persistMemory(db, path, note, now)
	if err != nil {
		return "", err
	}
	return v, nil
}
