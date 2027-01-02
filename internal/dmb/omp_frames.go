package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// OMP uses Studio's FrameReader and send_frame, but oversized lines are
// recoverable and header errors terminate the connection after an RPC reply.
const ompHeaderBytes int = 65536

type OmpFrame struct {
	Raw     string
	Headers bool
	Error   string
	Fatal   bool
}

type OmpInput struct {
	Pending     []byte
	Overflow    bool
	Headers     []string
	HeaderBytes int
	Body        *int
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *OmpInput) SetDefaults() {
	v.Pending = []byte(nil)
}

func ompHeaderStart(line string) bool {
	if line == "" {
		return false
	}
	b := line[0]
	if !(b >= 65 && b <= 90) && !(b >= 97 && b <= 122) {
		return false
	}
	end := len(line)
	for i := 1; i < end; i++ {
		c := line[i]
		if c == 58 {
			return true
		}
		if c == 45 || c >= 48 && c <= 57 || c >= 65 && c <= 90 || c >= 97 && c <= 122 {
			continue
		}
		return false
	}
	return false
}

func ompBodyLength(headers []string) (int, error) {
	var found *int
	for _, line := range headers {
		colon, ok := rt.Find(line, ":")
		if !ok {
			continue
		}
		if rt.AsciiLower(rt.Trim(line[:colon])) != "content-length" {
			continue
		}
		value := rt.Trim(line[colon+1 : len(line)])
		valid := !(value == "")
		for i := range len(value) {
			if value[i] < 48 || value[i] > 57 {
				valid = false
				break
			}
		}
		if !valid {
			return 0, DbError{Message: "Invalid Content-Length header: " + jsonx.Encode(value)}
		}
		n, err := rt.ParseCount(value)
		if err != nil {
			return 0, DbError{Message: "Content-Length exceeds maximum payload size of " + strconv.Itoa(maxStdioFrameBytes) + " bytes"}
		}
		if n > maxStdioFrameBytes {
			return 0, DbError{Message: "Content-Length " + strconv.Itoa(n) + " exceeds maximum payload size of " + strconv.Itoa(maxStdioFrameBytes) + " bytes"}
		}
		if found != nil {
			prev := *found
			if prev != n {
				return 0, DbError{Message: "Conflicting duplicate Content-Length headers"}
			}
		}
		found = new(n)
	}
	if found == nil {
		return 0, DbError{Message: "Missing Content-Length header"}
	}
	return *found, nil
}

func ompFatal(message string) OmpFrame {
	return OmpFrame{Headers: true, Fatal: true, Error: message}
}

func ompHeaderSizeError() OmpFrame {
	return ompFatal("Request headers exceed maximum size of " + strconv.Itoa(ompHeaderBytes) + " bytes")
}

func ompLine(state *OmpInput, line string, size int) *OmpFrame {
	if len(state.Headers) == 0 {
		if rt.Trim(line) == "" {
			return nil
		}
		if !ompHeaderStart(line) {
			return new(OmpFrame{Raw: rt.Trim(line)})
		}
	} else if line == "" {
		length, err := ompBodyLength(state.Headers)
		if err != nil {
			failure := err.(DbError)
			return new(ompFatal(failure.Message))
		}
		state.Body = new(length)
		return nil
	}
	if len(state.Headers) == maxStdioHeaders {
		return new(ompFatal("Request headers exceed maximum count of " + strconv.Itoa(maxStdioHeaders)))
	}
	state.HeaderBytes += size
	if state.HeaderBytes > ompHeaderBytes {
		return new(ompHeaderSizeError())
	}
	state.Headers = append(state.Headers, line)
	return nil
}

// A line that crosses the limit must still be drained through LF before
// returning its error. Subsequent frames can share that final input chunk.
func ompBody(bytesValue []byte, offset *int, state *OmpInput, length int) *OmpFrame {
	start := *offset
	need := length - len(state.Pending)
	var take int
	if need < len(bytesValue)-start {
		take = need
	} else {
		take = len(bytesValue) - start
	}
	*offset += take
	state.Pending = append(state.Pending, bytesValue[start:*offset]...)
	if len(state.Pending) < length {
		return nil
	}
	return new(OmpFrame{Raw: rt.Lossy(state.Pending), Headers: true})
}

func ompTakeLine(state *OmpInput, size int) string {
	data := state.Pending
	end := size
	if data[end-1] == 10 {
		end--
	}
	if end > 0 && data[end-1] == 13 {
		end--
	}
	line := rt.Lossy(data[:end])
	state.Pending = state.Pending[:0]
	return line
}

func consumeOmp(reader *FrameReader, state *OmpInput, eof bool, maxLine int) *OmpFrame {
	bytesValue := reader.Chunk
	for {
		start := reader.Offset
		if state.Body != nil {
			length := *state.Body
			return ompBody(bytesValue, &reader.Offset, state, length)
		}
		frameLineEnd(bytesValue, &reader.Offset)
		var limit int
		if len(state.Headers) == 0 {
			limit = maxLine
		} else {
			limit = ompHeaderBytes
		}
		if len(state.Pending)+(reader.Offset-start) > limit {
			state.Overflow = true
		}
		if !state.Overflow {
			state.Pending = append(state.Pending, bytesValue[start:reader.Offset]...)
		}
		if !eof && (reader.Offset == start || bytesValue[reader.Offset-1] != 10) {
			return nil
		}
		if state.Overflow {
			if !(len(state.Headers) == 0) {
				return new(ompHeaderSizeError())
			}
			return new(OmpFrame{Error: "Request line exceeds maximum payload size of " + strconv.Itoa(maxLine) + " bytes"})
		}
		size := len(state.Pending)
		if size == 0 {
			return nil
		}
		line := ompTakeLine(state, size)
		if found := ompLine(state, line, size); found != nil {
			return new(*found)
		}
	}
}

func nextOmpFrame(h *Host, reader *FrameReader) (*OmpFrame, error) {
	state := OmpInput{Pending: []byte(nil)}
	eof := false
	for {
		if found := consumeOmp(reader, &state, eof, maxStdioFrameBytes); found != nil {
			return new(*found), nil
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
