package main

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func initExports(db int) error {
	if err := execute(db, "CREATE TABLE IF NOT EXISTS exports (id INTEGER PRIMARY KEY CHECK (id = 1), ids_json TEXT NOT NULL, source_count INTEGER NOT NULL)"); err != nil {
		return err
	}
	return nil
}

func saveExport(db int, ids []string) (Response, error) {
	encoded := jsonx.Encode(exportInvoiceIds(ids))
	count := len(ids)
	stmt, err := prepare(db, "INSERT OR REPLACE INTO exports VALUES (1, ?, ?)")
	if err != nil {
		return Response{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	data := []byte(encoded)
	if SqliteBindText(stmt, 1, data, int32(len(encoded)), -1) != 0 {
		return Response{}, dbError(db)
	}
	if SqliteBindInteger(stmt, 2, int64(count)) != 0 {
		return Response{}, dbError(db)
	}
	v, err := nextRow(db, stmt)
	if err != nil {
		return Response{}, err
	}
	if v {
		return Response{}, DbError{Message: "Unexpected row on write"}
	}
	return Response{Status: 200, Body: "{\"ids\":" + encoded + ",\"source_count\":" + strconv.Itoa(count) + "}", Mime: "application/json"}, nil
}

func readExport(db int) (Response, error) {
	stmt, err := prepare(db, "SELECT ids_json, source_count FROM exports WHERE id = 1")
	if err != nil {
		return Response{}, err
	}
	defer func() {
		SqliteFinalize(stmt)
	}()
	v, err := nextRow(db, stmt)
	if err != nil {
		return Response{}, err
	}
	if !v {
		return page(404, "<h1>No export saved</h1><a href=\"/\">Create an export</a>"), nil
	}
	saved, err := jsonx.Parse(columnText(stmt, 0))
	if err != nil {
		saved = jsonx.Value{}
	}
	found := identifiers(saved)
	if found == nil {
		return Response{}, DbError{Message: "Invalid saved identifiers"}
	}
	ids := *found
	return savedPage(ids, SqliteNumber(stmt, 1)), nil
}
