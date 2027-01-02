package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

const httpBodyLimit int = 33554432

type HttpFrame struct {
	Req     HttpRequest
	Offset  int
	Length  int
	Chunked bool
	Pending bool
	Parts   int
	Decoded []byte
}

// SetDefaults fills in the fields whose default is not the zero value.
func (v *HttpFrame) SetDefaults() {
	v.Req = HttpRequest{Raw: []byte(nil), Method: "GET", Path: "/"}
	v.Decoded = []byte(nil)
}

func httpEnd(data []byte, start int, headers bool) *int {
	i := start
	for i+1 < len(data) {
		if data[i] == 13 && data[i+1] == 10 && (!headers || i+3 < len(data) && data[i+2] == 13 && data[i+3] == 10) {
			return new(i)
		}
		i++
	}
	return nil
}

func httpChunkLen(data []byte) *int {
	n := 0
	if len(data) == 0 || data[0] == 59 {
		return nil
	}
	for _, b := range data {
		if b == 59 {
			break
		}
		found := rt.HexNibble(b)
		if found == nil {
			return nil
		}
		nibble := *found
		n = n*16 + int(nibble)
		if n > httpBodyLimit {
			break
		}
	}
	return new(n)
}

func httpPayload(req *HttpRequest, data []byte, raw bool) uint16 {
	if raw || strings.HasPrefix(req.Path, "/webhooks/") || req.Path == "/runs/multipart" || req.Path == "/api/v1/runs/multipart" {
		req.Raw = append(req.Raw, data...)
	} else {
		v, err := rt.Text(data)
		if err != nil {
			return 400
		}
		req.Body = v
	}
	return 200
}

// Return zero until a complete frame arrives. Each connection serves one request.
func httpParseChunks(frame *HttpFrame, data []byte, bodyLimit int, raw bool) uint16 {
	for {
		if result, done := httpParseChunkHeader(frame, data, bodyLimit); done {
			return result
		}
		end := frame.Offset + frame.Length
		if end+2 > len(data) {
			return 0
		}
		if data[end] != 13 || data[end+1] != 10 {
			return 400
		}
		if frame.Length == 0 {
			return httpPayload(&frame.Req, frame.Decoded, raw)
		}
		frame.Decoded = append(frame.Decoded, data[frame.Offset:end]...)
		frame.Offset = end + 2
		frame.Pending = false
	}
}

func httpParseChunkHeader(frame *HttpFrame, data []byte, bodyLimit int) (uint16, bool) {
	if !frame.Pending {
		found := httpEnd(data, frame.Offset, false)
		if found == nil {
			if len(data)-frame.Offset > 1024 {
				return 400, true
			}
			return 0, true
		}
		next := *found
		if next-frame.Offset > 1024 {
			return 400, true
		}
		found2 := httpChunkLen(data[frame.Offset:next])
		if found2 == nil {
			return 400, true
		}
		frame.Length = *found2
		frame.Parts++
		if frame.Parts > 65536 || len(frame.Decoded)+frame.Length > bodyLimit {
			return 413, true
		}
		frame.Offset = next + 2
		frame.Pending = true
	}
	return 0, false
}

func httpParseHeader(frame *HttpFrame, data []byte, bodyLimit int) *uint16 {
	found := httpEnd(data, 0, true)
	if found == nil {
		var v uint16
		if len(data) > 32768 {
			v = 431
		} else {
			v = 0
		}
		return new(v)
	}
	end := *found
	if end > 32768 {
		return new(uint16(431))
	}
	text, err := rt.Text(data[:end])
	if err != nil {
		return new(uint16(400))
	}
	found2 := httpHead(text)
	if found2 == nil {
		return new(uint16(400))
	}
	frame.Req = *found2
	frame.Offset = end + 4
	v, v2 := frame.Req.Headers.Get("transfer-encoding")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		if rt.AsciiLower(result.Value) != "chunked" {
			return new(uint16(400))
		}
		frame.Chunked = true
	} else {
		size, ok := frame.Req.Headers.Get("content-length")
		if !ok {
			size = "0"
		}
		for _, b := range []byte(size) {
			if b < 48 || b > 57 {
				return new(uint16(400))
			}
		}
		v3, err := rt.ParseCount(size)
		if err != nil {
			return new(uint16(400))
		}
		frame.Length = v3
		if frame.Length > bodyLimit {
			return new(uint16(413))
		}
	}
	return nil
}

func httpParse(frame *HttpFrame, data []byte, bodyLimit int, raw bool) uint16 {
	if frame.Offset == 0 {
		if found := httpParseHeader(frame, data, bodyLimit); found != nil {
			return *found
		}
	}
	if !frame.Chunked {
		end := frame.Offset + frame.Length
		if end > len(data) {
			return 0
		}
		return httpPayload(&frame.Req, data[frame.Offset:end], raw)
	}
	return httpParseChunks(frame, data, bodyLimit, raw)
}
