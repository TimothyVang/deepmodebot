package dmb

import (
	"testing"
)

func Test_OmpFrames_OMPDrainsAnOversizedLineAndRecoversAtTheNextMessage(t *testing.T) {
	reader := FrameReader{Chunk: []byte(nil)}
	state := OmpInput{Pending: []byte(nil)}
	reader.Chunk = append(reader.Chunk, []byte("12345")...)
	if consumeOmp(&reader, &state, false, 4) != nil {
		t.Fatal("assert failed: consumeOmp(&reader, &state, false, 4) != nil")
	}
	reader.Chunk = reader.Chunk[:0]
	reader.Offset = 0
	reader.Chunk = append(reader.Chunk, []byte("6\n{}\n")...)
	found := consumeOmp(&reader, &state, false, 4)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(!found.Fatal && !found.Headers && found.Error == "Request line exceeds maximum payload size of 4 bytes") {
		t.Fatal("assert failed: !(!found.Fatal && !found.Headers && found.Error == \"Request line exceeds maximum payload size of 4 bytes\")")
	}
	fresh := OmpInput{Pending: []byte(nil)}
	found2 := consumeOmp(&reader, &fresh, false, 4)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Raw == "{}" && found2.Error == "") {
		t.Fatal("assert failed: !(found2.Raw == \"{}\" && found2.Error == \"\")")
	}
}

func Test_OmpFrames_OMPIgnoresUnrecognizedHeaderFieldsAndPreservesZeroLengthBodies(t *testing.T) {
	reader := FrameReader{Chunk: []byte(nil)}
	reader.Chunk = append(reader.Chunk, []byte("\nX-Test: y\r\nignored\r\nCONTENT-LENGTH: 0\r\nContent-Length: 0\r\n\r\nContent-Length: 3\n\n猫")...)
	state := OmpInput{Pending: []byte(nil)}
	found := consumeOmp(&reader, &state, false, 128)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.Headers && found.Raw == "" && found.Error == "") {
		t.Fatal("assert failed: !(found.Headers && found.Raw == \"\" && found.Error == \"\")")
	}
	more := OmpInput{Pending: []byte(nil)}
	found2 := consumeOmp(&reader, &more, false, 128)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Headers && found2.Raw == "猫") {
		t.Fatal("assert failed: !(found2.Headers && found2.Raw == \"猫\")")
	}
	if framedPayload(found2.Raw, true) != "Content-Length: 3\r\n\r\n猫" {
		t.Fatal("assert failed: framedPayload(found2.Raw, true) != \"Content-Length: 3\\r\\n\\r\\n猫\"")
	}
}

func Test_OmpFrames_OMPMalformedFramingIsFatalWhileTruncatedInputEndsTheStream(t *testing.T) {
	for _, invalid := range []string{"Content-Length: 2\nContent-Length: 3\n\n", "X-Header: value\n\n", "Content-Length: -1\n\n", "Content-Length: 16777217\n\n", "Content-Length: 18446744073709551616\n\n"} {
		reader := FrameReader{Chunk: []byte(nil)}
		reader.Chunk = append(reader.Chunk, []byte(invalid)...)
		state := OmpInput{Pending: []byte(nil)}
		found := consumeOmp(&reader, &state, true, 128)
		if found == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		if !(found.Fatal && found.Headers && !(found.Error == "")) {
			t.Fatal("assert failed: !(found.Fatal && found.Headers && !(found.Error == \"\"))")
		}
	}
	reader := FrameReader{Chunk: []byte(nil)}
	reader.Chunk = append(reader.Chunk, []byte("Content-Length: 4\n\n{}")...)
	state := OmpInput{Pending: []byte(nil)}
	if consumeOmp(&reader, &state, true, 128) != nil {
		t.Fatal("assert failed: consumeOmp(&reader, &state, true, 128) != nil")
	}
	if !(!ompHeaderStart(" Content-Length: 2") && !ompHeaderStart("X : a")) {
		t.Fatal("assert failed: !(!ompHeaderStart(\" Content-Length: 2\") && !ompHeaderStart(\"X : a\"))")
	}
	if !(!ompHeaderStart("2x: abc") && ompHeaderStart("X-2: abc")) {
		t.Fatal("assert failed: !(!ompHeaderStart(\"2x: abc\") && ompHeaderStart(\"X-2: abc\"))")
	}
}

func Test_OmpFrames_OMPEnforcesTotalHeaderBytesAndCount(t *testing.T) {
	bytesValue := OmpInput{Pending: []byte(nil)}
	if ompLine(&bytesValue, "X: a", 65535) != nil {
		t.Fatal("assert failed: ompLine(&bytesValue, \"X: a\", 65535) != nil")
	}
	found := ompLine(&bytesValue, "X: b", 5)
	if found == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found.Fatal && found.Error == "Request headers exceed maximum size of 65536 bytes") {
		t.Fatal("assert failed: !(found.Fatal && found.Error == \"Request headers exceed maximum size of 65536 bytes\")")
	}
	count := OmpInput{Pending: []byte(nil)}
	for range 64 {
		if ompLine(&count, "X: a", 5) != nil {
			t.Fatal("assert failed: ompLine(&count, \"X: a\", 5) != nil")
		}
	}
	found2 := ompLine(&count, "X: b", 5)
	if found2 == nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(found2.Fatal && found2.Error == "Request headers exceed maximum count of 64") {
		t.Fatal("assert failed: !(found2.Fatal && found2.Error == \"Request headers exceed maximum count of 64\")")
	}
}
