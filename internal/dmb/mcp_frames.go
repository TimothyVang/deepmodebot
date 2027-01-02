package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const maxStdioFrameBytes int = 16777216

const maxStdioHeaders int = 64

type StudioFrame struct {
	Raw     string
	Headers bool
}

type FrameReader struct {
	Chunk  []byte
	Offset int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *FrameReader) SetDefaults() {
	v.Chunk = []byte(nil)
}

type FrameState struct {
	Data   []byte
	Count  int
	Length *int
	Body   int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *FrameState) SetDefaults() {
	v.Data = []byte(nil)
}

func frameLength(value string) (int, error) {
	for i := range len(value) {
		if value[i] < 48 || value[i] > 57 {
			return 0, DbError{Message: "invalid Content-Length header"}
		}
	}
	v, err := rt.ParseCount(value)
	if err != nil {
		return 0, DbError{Message: "invalid Content-Length header"}
	}
	return v, nil
}

func frameHeader(line string) *string {
	if strings.HasPrefix(line, "{") || strings.HasPrefix(line, "[") {
		return nil
	}
	end, ok := rt.Find(line, ":")
	if !ok {
		return nil
	}
	name := rt.Trim(line[:end])
	if name == "" {
		return nil
	}
	for i := range len(name) {
		b := name[i]
		if b == 45 || b >= 48 && b <= 57 || b >= 65 && b <= 90 || b >= 97 && b <= 122 {
			continue
		}
		return nil
	}
	return new(rt.AsciiLower(name))
}

func frameLine(state *FrameState, line string, limit int) (*StudioFrame, error) {
	if line == "" {
		if state.Count == 0 {
			return nil, nil
		}
		if state.Length == nil {
			return nil, DbError{Message: "missing Content-Length header"}
		}
		n := *state.Length
		if n > limit {
			return nil, DbError{Message: "stdio Content-Length " + strconv.Itoa(n) + " exceeds " + strconv.Itoa(limit) + " byte limit"}
		}
		state.Body = n
		state.Count = 0
		state.Length = nil
		return nil, nil
	}
	if state.Count >= maxStdioHeaders {
		return nil, DbError{Message: "too many stdio frame headers"}
	}
	found := frameHeader(line)
	if found == nil {
		if state.Count > 0 {
			return nil, DbError{Message: "malformed stdio frame header"}
		}
		return new(StudioFrame{Raw: line, Headers: false}), nil
	}
	state.Count++
	if *found == "content-length" {
		v, _ := rt.Find(line, ":")
		start := v + 1
		n, err := frameLength(rt.Trim(line[start:len(line)]))
		if err != nil {
			return nil, err
		}
		if state.Length != nil {
			prev := *state.Length
			if prev != n {
				return nil, DbError{Message: "conflicting duplicate Content-Length headers"}
			}
		}
		state.Length = new(n)
	}
	return nil, nil
}

// Stop at exactly one frame, retaining any unread bytes from the same stdin read.
func frameBody(bytesValue []byte, offset *int, state *FrameState, eof bool) (*StudioFrame, error) {
	start := *offset
	need := state.Body - len(state.Data)
	var take int
	if need < len(bytesValue)-start {
		take = need
	} else {
		take = len(bytesValue) - start
	}
	*offset += take
	state.Data = append(state.Data, bytesValue[start:*offset]...)
	if len(state.Data) == state.Body {
		// Invalid UTF-8 in a sized body is a JSON parse error, not a framing error.
		v, _ := rt.Text(state.Data)
		return new(StudioFrame{Raw: v, Headers: true}), nil
	}
	if eof {
		return nil, DbError{Message: "early eof"}
	}
	return nil, nil
}

func frameLineEnd(bytesValue []byte, offset *int) {
	for *offset < len(bytesValue) {
		*offset++
		if bytesValue[*offset-1] == 10 {
			break
		}
	}
}

func consumeFrame(reader *FrameReader, state *FrameState, eof bool, limit int) (*StudioFrame, error) {
	bytesValue := reader.Chunk
	for {
		start := reader.Offset
		if state.Body > 0 {
			v, err := frameBody(bytesValue, &reader.Offset, state, eof)
			if err != nil {
				return nil, err
			}
			return v, nil
		}
		frameLineEnd(bytesValue, &reader.Offset)
		if len(state.Data)+(reader.Offset-start) > limit {
			return nil, DbError{Message: "stdio line exceeds " + strconv.Itoa(limit) + " byte limit"}
		}
		state.Data = append(state.Data, bytesValue[start:reader.Offset]...)
		if !eof && (start == reader.Offset || bytesValue[reader.Offset-1] != 10) {
			return nil, nil
		}
		if len(state.Data) == 0 {
			if state.Count > 0 {
				return nil, DbError{Message: "unexpected EOF in stdio frame headers"}
			}
			return nil, nil
		}
		line, err := rt.Text(state.Data)
		if err != nil {
			return nil, DbError{Message: promptUTF8Error(state.Data)}
		}
		state.Data = state.Data[:0]
		v, err := frameLine(state, rt.Trim(line), limit)
		if err != nil {
			return nil, err
		}
		if v != nil {
			return new(*v), nil
		}
	}
}

func nextFrame(h *Host, reader *FrameReader) (*StudioFrame, error) {
	state := FrameState{Data: []byte(nil)}
	eof := false
	for {
		v, err := consumeFrame(reader, &state, eof, maxStdioFrameBytes)
		if err != nil {
			return nil, err
		}
		if v != nil {
			return new(*v), nil
		}
		if eof {
			return nil, nil
		}
		reader.Chunk = reader.Chunk[:0]
		reader.Offset = 0
		n, err := h.Stdio.Read(&reader.Chunk)
		if err != nil {
			return nil, DbError{Message: "stdin read failed"}
		}
		eof = n == 0
	}
}

func framedPayload(raw string, headers bool) string {
	if headers {
		return "Content-Length: " + strconv.Itoa(len(raw)) + "\r\n\r\n" + raw
	}
	return raw + "\n"
}

func sendFrame(h *Host, raw string, headers bool) error {
	if err := h.Stdio.Write([]byte(framedPayload(raw, headers))); err != nil {
		return DbError{Message: "stdout write failed"}
	}
	return nil
}
