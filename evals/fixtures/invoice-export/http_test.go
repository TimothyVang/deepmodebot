package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_HTTP_InvalidAndPartialHTTPSubmissionsLeaveTheStoredExportUntouched(t *testing.T) {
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
	host := "127.0.0.1:18991"
	head := "POST /exports HTTP/1.1\r\nHost: " + host + "\r\nContent-Type: application/json\r\n"
	partial := []byte(head + "Content-Length: 20\r\n\r\n{}")
	v, err := request(db, host, partial)
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	cases := []rt.Tuple2[string, uint16]{rt.Tuple2[string, uint16]{A: "Origin: http://other\r\nContent-Length: 2", B: 403}, rt.Tuple2[string, uint16]{A: "Content-Length: 32769", B: 400}, rt.Tuple2[string, uint16]{A: "Content-Length: 0", B: 400}, rt.Tuple2[string, uint16]{A: "Content-Length: 2", B: 400}, rt.Tuple2[string, uint16]{A: "Host: " + host, B: 400}}
	for _, item := range cases {
		data := []byte(head + item.A + "\r\n\r\n{}")
		v2, err := request(db, host, data)
		if err != nil {
			t.Fatal(err)
		}
		if v2 == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		response := *v2
		if response.Status != item.B {
			t.Fatal("assert failed: response.Status != item.B")
		}
	}
	v2, err := readExport(db)
	if err != nil {
		t.Fatal(err)
	}
	if v2.Status != 404 {
		t.Fatal("assert failed: v2.Status != 404")
	}
}
