package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_McpFrames_MCPFramingPreservesUnreadBytesAndCountsUTF8Bytes(t *testing.T) {
	reader := FrameReader{Chunk: []byte(nil)}
	state := FrameState{Data: []byte(nil)}
	reader.Chunk = append(reader.Chunk, []byte("\nContent-Type: application/json\r\nX-A: 1\r\nCONTENT-LEN")...)
	v, err := consumeFrame(&reader, &state, false, 128)
	if err != nil {
		t.Fatal(err)
	}
	if v != nil {
		t.Fatal("assert failed: v != nil")
	}
	reader.Chunk = reader.Chunk[:0]
	reader.Offset = 0
	reader.Chunk = append(reader.Chunk, []byte("GTH: 5\r\nContent-Length: 5\r\n\r\n\"")...)
	v2, err := consumeFrame(&reader, &state, false, 128)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != nil {
		t.Fatal("assert failed: v2 != nil")
	}
	reader.Chunk = reader.Chunk[:0]
	reader.Offset = 0
	reader.Chunk = append(reader.Chunk, []byte("猫\"  {\"id\":1}  \n[]")...)
	v3, err := consumeFrame(&reader, &state, false, 128)
	if err != nil {
		t.Fatal(err)
	}
	if v3 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(v3.Raw == "\"猫\"" && v3.Headers) {
		t.Fatal("assert failed: !(v3.Raw == \"\\\"猫\\\"\" && v3.Headers)")
	}
	if framedPayload(v3.Raw, true) != "Content-Length: 5\r\n\r\n\"猫\"" {
		t.Fatal("assert failed: framedPayload(v3.Raw, true) != \"Content-Length: 5\\r\\n\\r\\n\\\"猫\\\"\"")
	}
	later := FrameState{Data: []byte(nil)}
	v4, err := consumeFrame(&reader, &later, false, 128)
	if err != nil {
		t.Fatal(err)
	}
	if v4 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!v4.Headers && framedPayload(v4.Raw, false) == "{\"id\":1}\n") {
		t.Fatal("assert failed: !(!v4.Headers && framedPayload(v4.Raw, false) == \"{\\\"id\\\":1}\\n\")")
	}
	last := FrameState{Data: []byte(nil)}
	v5, err := consumeFrame(&reader, &last, true, 128)
	if err != nil {
		t.Fatal(err)
	}
	if v5 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!v5.Headers && v5.Raw == "[]") {
		t.Fatal("assert failed: !(!v5.Headers && v5.Raw == \"[]\")")
	}
}

func Test_McpFrames_MCPFramingRejectsOversizeConflictingAndTruncatedFrames(t *testing.T) {
	var headers strings.Builder
	for range 65 {
		headers.WriteString("X: y\n")
	}
	for _, bad := range []string{"Content-Length: 10\r\nContent-Length: 20\r\n\r\n", "Content-Length: 129\n\n", "Content-Length: 10\n\n{}", "Content-Length: +2\n\n", "X: y\n", "X: y\n\n", "X: y\nbad\n", headers.String()} {
		reader := FrameReader{Chunk: []byte(nil)}
		reader.Chunk = append(reader.Chunk, []byte(bad)...)
		state := FrameState{Data: []byte(nil)}
		if rt.Try(consumeFrame(&reader, &state, true, 128)).Err == nil {
			t.Fatal("assert failed: rt.Try(consumeFrame(&reader, &state, true, 128)).Err == nil")
		}
	}
	reader := FrameReader{Chunk: []byte(nil)}
	reader.Chunk = append(reader.Chunk, []byte("1234\n")...)
	state := FrameState{Data: []byte(nil)}
	if rt.Try(consumeFrame(&reader, &state, true, 4)).Err == nil {
		t.Fatal("assert failed: rt.Try(consumeFrame(&reader, &state, true, 4)).Err == nil")
	}
}

func Test_McpFrames_MCPSkipsEmptyBodiesAndRejectsNondecimalOrOverflowingLengths(t *testing.T) {
	reader := FrameReader{Chunk: []byte(nil)}
	state := FrameState{Data: []byte(nil)}
	reader.Chunk = append(reader.Chunk, []byte("Content-Length: 0\r\n\r\n\n  []\n")...)
	v, err := consumeFrame(&reader, &state, false, 128)
	if err != nil {
		t.Fatal(err)
	}
	if v == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(v.Raw == "[]" && !v.Headers) {
		t.Fatal("assert failed: !(v.Raw == \"[]\" && !v.Headers)")
	}
	for _, value := range []string{"", "1e2", "18446744073709551616"} {
		if rt.Try(frameLength(value)).Err == nil {
			t.Fatal("assert failed: rt.Try(frameLength(value)).Err == nil")
		}
	}
}
