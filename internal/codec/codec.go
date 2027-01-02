// Package codec compresses and decompresses data, with a limit on how large a result may grow.
package codec

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"errors"
	"io"

	"github.com/klauspost/compress/zstd"
)

// Error says why compressed data was refused.
type Error string

const (
	Corrupt          Error = "Corrupt"
	Truncated        Error = "Truncated"
	OutputTooLarge   Error = "OutputTooLarge"
	ChecksumMismatch Error = "ChecksumMismatch"
)

func (e Error) Error() string { return "Error." + string(e) }

// Limits bounds what decompressing may produce. A zero MaxOut stands for DefaultMaxOut.
type Limits struct{ MaxOut, MaxBlocks, SizeHint int }

// DefaultMaxOut is how many bytes Inflate and Unzlib give at most unless told otherwise.
const DefaultMaxOut = 256 << 20

func (l Limits) maxOut() int {
	if l.MaxOut == 0 {
		return DefaultMaxOut
	}
	return l.MaxOut
}

func refused(err error) error {
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, io.EOF):
		return Truncated
	case errors.Is(err, gzip.ErrChecksum), errors.Is(err, zlib.ErrChecksum), errors.Is(err, zstd.ErrCRCMismatch):
		return ChecksumMismatch
	case errors.Is(err, zstd.ErrDecoderSizeExceeded), errors.Is(err, zstd.ErrWindowSizeExceeded):
		return OutputTooLarge
	}
	return Corrupt
}

// readAll reads r to its end but never keeps more than limit bytes.
func readAll(r io.Reader, limit int) ([]byte, error) {
	var out bytes.Buffer
	n, err := io.Copy(&out, io.LimitReader(r, int64(limit)))
	if err != nil {
		return nil, refused(err)
	}
	if n == int64(limit) {
		var more [1]byte
		switch _, err := io.ReadFull(r, more[:]); {
		case err == nil:
			return nil, OutputTooLarge
		case err != io.EOF:
			return nil, refused(err)
		}
	}
	return out.Bytes(), nil
}

// written runs the compressor that open starts over data. Writing to memory cannot fail.
func written(data []byte, open func(io.Writer) io.WriteCloser) []byte {
	var out bytes.Buffer
	w := open(&out)
	if _, err := w.Write(data); err != nil {
		panic(err)
	}
	if err := w.Close(); err != nil {
		panic(err)
	}
	return out.Bytes()
}

func Zlib(data []byte) []byte {
	return written(data, func(w io.Writer) io.WriteCloser { return zlib.NewWriter(w) })
}

func Gzip(data []byte) []byte {
	return written(data, func(w io.Writer) io.WriteCloser { return gzip.NewWriter(w) })
}

func Zstd(data []byte) []byte {
	w, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		panic(err)
	}
	return w.EncodeAll(data, nil)
}

// Inflate decodes raw deflate data.
func Inflate(data []byte, limits Limits) ([]byte, error) {
	return readAll(flate.NewReader(bytes.NewReader(data)), limits.maxOut())
}

// Unzlib decodes deflate data with a zlib header and checksum.
func Unzlib(data []byte, limits Limits) ([]byte, error) {
	r, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, refused(err)
	}
	return readAll(r, limits.maxOut())
}

// Gunzip decodes one or more gzip members. Zero bytes may follow the last one.
func Gunzip(data []byte, maxOut int) ([]byte, error) {
	in := bytes.NewReader(data)
	r, err := gzip.NewReader(in)
	if err != nil {
		return nil, refused(err)
	}
	var out []byte
	for {
		r.Multistream(false)
		part, err := readAll(r, maxOut-len(out))
		if err != nil {
			return nil, err
		}
		out = append(out, part...)
		rest := data[len(data)-in.Len():]
		if len(bytes.Trim(rest, "\x00")) == 0 {
			return out, nil
		}
		if err := r.Reset(in); err != nil {
			return nil, refused(err)
		}
	}
}

// Unzstd decodes zstd frames.
func Unzstd(data []byte, maxOut int) ([]byte, error) {
	r, err := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, refused(err)
	}
	defer r.Close()
	return readAll(r, maxOut)
}
