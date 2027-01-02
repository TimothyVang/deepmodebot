package main

import (
	"strings"
	"testing"
)

func Test_Exports_SavedExportIsEscapedAndReplacedOnlyByANewSubmission(t *testing.T) {
	db, err := openDB(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		SqliteClose(db)
	}()
	if err := initExports(db); err != nil {
		t.Fatal(err)
	}
	v, err := readExport(db)
	if err != nil {
		t.Fatal(err)
	}
	if v.Status != 404 {
		t.Fatal("assert failed: v.Status != 404")
	}
	v2, err := saveExport(db, []string{"<a>", "<a>", "&"})
	if err != nil {
		t.Fatal(err)
	}
	if v2.Status != 200 {
		t.Fatal("assert failed: v2.Status != 200")
	}
	saved, err := readExport(db)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(saved.Body, "2 unique invoices from 3 identifiers") {
		t.Fatal("assert failed: !strings.Contains(saved.Body, \"2 unique invoices from 3 identifiers\")")
	}
	if !strings.Contains(saved.Body, "<li>&lt;a&gt;</li><li>&amp;</li>") {
		t.Fatal("assert failed: !strings.Contains(saved.Body, \"<li>&lt;a&gt;</li><li>&amp;</li>\")")
	}
	v3, err := saveExport(db, []string{})
	if err != nil {
		t.Fatal(err)
	}
	if v3.Status != 200 {
		t.Fatal("assert failed: v3.Status != 200")
	}
	v4, err := readExport(db)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(v4.Body, "0 unique invoices from 0 identifiers") {
		t.Fatal("assert failed: !strings.Contains(v4.Body, \"0 unique invoices from 0 identifiers\")")
	}
}
