package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_MemoryWrite_MemoryNormalizationPrecedesScreeningAndPreservesUnicodeLength(t *testing.T) {
	note := MemoryWrite{Key: "k", Kind: "fact", Content: "  HELLO\t WORLD ", Priority: 8, Tags: " z, A, ,a,Z "}
	if err := cleanMemory(&note); err != nil {
		t.Fatal(err)
	}
	if !(note.Priority == 3 && note.Tags == "a,z" && note.Content == "HELLO\t WORLD") {
		t.Fatal("assert failed: !(note.Priority == 3 && note.Tags == \"a,z\" && note.Content == \"HELLO\\t WORLD\")")
	}
	if contentDigest("fact", note.Content) != "d3d9b7802467bd56" {
		t.Fatal("assert failed: contentDigest(\"fact\", note.Content) != \"d3d9b7802467bd56\"")
	}
	gap := ""
	gap += string(rune(uint32(0x3000)))
	if contentDigest("fact", "hello"+gap+"world") != "d3d9b7802467bd56" {
		t.Fatal("assert failed: contentDigest(\"fact\", \"hello\" + gap + \"world\") != \"d3d9b7802467bd56\"")
	}
	if estimateTokens(gap, gap, gap) != 8 {
		t.Fatal("assert failed: estimateTokens(gap, gap, gap) != 8")
	}
	if trimMemory("a b", 2) != "a " {
		t.Fatal("assert failed: trimMemory(\"a b\", 2) != \"a \"")
	}
	if trimMemory("a  ", 2) != "a" {
		t.Fatal("assert failed: trimMemory(\"a  \", 2) != \"a\"")
	}
	note.Content = gap
	if rt.TryUnit(cleanMemory(&note)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(cleanMemory(&note)).Err == nil")
	}
	note.Content = "valid"
	note.Kind = "unknown"
	if rt.TryUnit(cleanMemory(&note)).Err == nil {
		t.Fatal("assert failed: rt.TryUnit(cleanMemory(&note)).Err == nil")
	}
}

func Test_MemoryWrite_DedupMergesTagsAndTTLWhileUpdatingAKeyPreservesHitsAndCreation(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := initSchema(db); err != nil {
		t.Fatal(err)
	}
	note := MemoryWrite{Key: "orig", Kind: "fact", Content: "Hello world", Tags: "a,c", Source: "src", TtlHours: 0.5, Priority: 2}
	first, err := persistMemory(db, "db", note, 10.0)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(first, `"status": "inserted"`) && strings.Contains(first, `"db": "db"`)) {
		t.Fatal("assert failed: !(strings.Contains(first, `\"status\": \"inserted\"`) && strings.Contains(first, `\"db\": \"db\"`))")
	}
	v, err := scalar(db, "SELECT COUNT(*) FROM memories WHERE expires_at=1810 AND created_at=10")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
	other := MemoryWrite{Key: "dup", Kind: "fact", Content: "HELLO   WORLD", Tags: "a,b", Priority: 0}
	duplicate, err := persistMemory(db, "db", other, 12.0)
	if err != nil {
		t.Fatal(err)
	}
	if !(strings.Contains(duplicate, `"status": "deduped"`) && strings.Contains(duplicate, `"key": "orig"`)) {
		t.Fatal("assert failed: !(strings.Contains(duplicate, `\"status\": \"deduped\"`) && strings.Contains(duplicate, `\"key\": \"orig\"`))")
	}
	if strings.Contains(duplicate, "\"db\"") {
		t.Fatal("assert failed: strings.Contains(duplicate, \"\\\"db\\\"\")")
	}
	v2, err := scalar(db, "SELECT COUNT(*) FROM memories WHERE expires_at IS NULL AND priority=0 AND tags='a,b,c' AND source='src' AND updated_at=12")
	if err != nil {
		t.Fatal(err)
	}
	if v2 != 1 {
		t.Fatal("assert failed: v2 != 1")
	}
	if err := execute(db, "UPDATE memories SET hits=4"); err != nil {
		t.Fatal(err)
	}
	note.Content = "new value"
	update, err := persistMemory(db, "db", note, 20.0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(update, `"status": "updated"`) {
		t.Fatal("assert failed: !strings.Contains(update, `\"status\": \"updated\"`)")
	}
	v3, err := scalar(db, "SELECT COUNT(*) FROM memories WHERE hits=4 AND created_at=10 AND last_accessed=10 AND updated_at=20 AND expires_at=1820")
	if err != nil {
		t.Fatal(err)
	}
	if v3 != 1 {
		t.Fatal("assert failed: v3 != 1")
	}
	v4, err := scalar(db, "SELECT COUNT(*) FROM memories_fts WHERE memories_fts MATCH 'hello'")
	if err != nil {
		t.Fatal(err)
	}
	if v4 != 0 {
		t.Fatal("assert failed: v4 != 0")
	}
}
