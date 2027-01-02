package dmb

import (
	"testing"
)

func Test_Sqlite_SQLiteSupportsDeepmodeFullTextSearch(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE VIRTUAL TABLE search USING fts5(content, tokenize='porter unicode61'); INSERT INTO search VALUES ('testing');"); err != nil {
		t.Fatal(err)
	}
	v, err := scalar(db, "SELECT count(*) FROM search WHERE search MATCH 'test'")
	if err != nil {
		t.Fatal(err)
	}
	if v != 1 {
		t.Fatal("assert failed: v != 1")
	}
}

func Test_Sqlite_BindingsPreserveEmptyTextLiteralQuotesAndNumericTypes(t *testing.T) {
	db, err := openDB(":memory:", false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := execute(db, "CREATE TABLE notes(a TEXT NOT NULL, b TEXT NOT NULL, c INTEGER, d REAL, e REAL)"); err != nil {
		t.Fatal(err)
	}
	label := unescapeNote("O&apos;Brien &#x1F4DD;")
	if err := executeBound(db, "INSERT INTO notes VALUES (?1,?2,?3,?4,?5)", []Param{ParamText{label}, ParamText{""}, ParamInteger{42}, ParamReal{1.25}, ParamNull{}}); err != nil {
		t.Fatal(err)
	}
	stmt, err := prepareBound(db, "SELECT a, b, c, d, e IS NULL FROM notes WHERE a = ?1", []Param{ParamText{label}})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		t.Fatal(err)
	}
	if !v {
		t.Fatal("assert failed: !v")
	}
	if columnText(stmt, 0) != label {
		t.Fatal("assert failed: columnText(stmt, 0) != label")
	}
	if columnText(stmt, 1) != "" {
		t.Fatal("assert failed: columnText(stmt, 1) != \"\"")
	}
	if SqliteNumber(stmt, 2) != 42 {
		t.Fatal("assert failed: SqliteNumber(stmt, 2) != 42")
	}
	if SqliteReal(stmt, 3) != 1.25 {
		t.Fatal("assert failed: SqliteReal(stmt, 3) != 1.25")
	}
	if SqliteNumber(stmt, 4) != 1 {
		t.Fatal("assert failed: SqliteNumber(stmt, 4) != 1")
	}
}
