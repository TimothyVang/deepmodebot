package dmb

import (
	"encoding/binary"
	"hash/crc32"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/codec"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type DocZipEntry struct {
	Method     uint16
	Crc        uint32
	Start      int
	Compressed int
	Size       int
}

type DocZip struct {
	Names     []string
	Entries   rt.Map[string, DocZipEntry]
	Data      []byte
	TotalRead int
}

func docZipTotal(name string, size int, compressed, prior int) (int, error) {
	if size > 16777216 {
		return 0, UsageError{Message: "zip entry '" + name + "' exceeds per-entry cap (" + strconv.Itoa(size) + " > 16777216 bytes)"}
	}
	if size > 1048576 && compressed < (size+99)/100 {
		return 0, UsageError{Message: "zip entry '" + name + "' exceeds max compression ratio (100x: " + strconv.Itoa(size) + " / " + strconv.Itoa(compressed) + ")"}
	}
	total := prior + size
	if total > 67108864 {
		return 0, UsageError{Message: "zip archive exceeds total uncompressed cap (" + strconv.Itoa(total) + " > 67108864 bytes)"}
	}
	return total, nil
}

func zip16(b []byte, at int) int {
	return int(binary.LittleEndian.Uint16(b[at:]))
}

func zip32(b []byte, at int) int {
	return int(binary.LittleEndian.Uint32(b[at:]))
}

func zipInvalid() UsageError {
	return UsageError{Message: "invalid Zip archive: Invalid Central Directory header"}
}

func zipDirectory(b []byte, maxEntries int) (int, int, int, error) {
	end := len(b)
	for end >= 22 && len(b)-end <= 65535 {
		p := end - 22
		end--
		if zip32(b, p) != 0x06054b50 || p+22+zip16(b, p+20) != len(b) {
			continue
		}
		if zip32(b, p+4) != 0 || zip16(b, p+8) != zip16(b, p+10) {
			return 0, 0, 0, zipInvalid()
		}
		count := zip16(b, p+10)
		size := zip32(b, p+12)
		offset := zip32(b, p+16)
		limit := p
		if p >= 20 && zip32(b, p-20) == 0x07064b50 {
			z := int(binary.LittleEndian.Uint64(b[(p - 12):]))
			if p < 76 || z > p-76 || zip32(b, z) != 0x06064b50 || zip32(b, p-4) != 1 || zip32(b, p-16) != 0 || int(binary.LittleEndian.Uint64(b[(z+16):])) != 0 {
				return 0, 0, 0, zipInvalid()
			}
			count = int(binary.LittleEndian.Uint64(b[(z + 32):]))
			size = int(binary.LittleEndian.Uint64(b[(z + 40):]))
			offset = int(binary.LittleEndian.Uint64(b[(z + 48):]))
			limit = z
		}
		if count > maxEntries {
			return 0, 0, 0, UsageError{Message: "zip archive exceeds max entries (" + strconv.Itoa(count) + " > " + strconv.Itoa(maxEntries) + ")"}
		}
		if offset > limit || size > limit-offset {
			return 0, 0, 0, zipInvalid()
		}
		return offset, offset + size, count, nil
	}
	return 0, 0, 0, UsageError{Message: "invalid Zip archive: Could not find EOCD"}
}

// ZIP64 stores only the fields whose fixed-width values overflowed.
func zipSizes(b []byte, at int, extra, limit int) (int, int, int, error) {
	size := zip32(b, at+24)
	compressed := zip32(b, at+20)
	offset := zip32(b, at+42)
	if size == 4294967295 || compressed == 4294967295 || offset == 4294967295 {
		p := extra
		for p+4 <= limit && zip16(b, p) != 1 {
			p += 4 + zip16(b, p+2)
		}
		if p+4 > limit {
			return 0, 0, 0, zipInvalid()
		}
		end := p + 4 + zip16(b, p+2)
		if end > limit {
			return 0, 0, 0, zipInvalid()
		}
		p += 4
		if size == 4294967295 {
			if p+8 > end {
				return 0, 0, 0, zipInvalid()
			}
			size = int(binary.LittleEndian.Uint64(b[p:]))
			p += 8
		}
		if compressed == 4294967295 {
			if p+8 > end {
				return 0, 0, 0, zipInvalid()
			}
			compressed = int(binary.LittleEndian.Uint64(b[p:]))
			p += 8
		}
		if offset == 4294967295 {
			if p+8 > end {
				return 0, 0, 0, zipInvalid()
			}
			offset = int(binary.LittleEndian.Uint64(b[p:]))
		}
	}
	return size, compressed, offset, nil
}

func docZipIndex(b []byte) ([]string, rt.Map[string, DocZipEntry], error) {
	start, end, count, err := zipDirectory(b, 2000)
	if err != nil {
		return nil, rt.Map[string, DocZipEntry]{}, err
	}
	at := start
	var names []string
	var entries rt.Map[string, DocZipEntry]
	total := 0
	for len(names) < count {
		if at+46 > end || zip32(b, at) != 0x02014b50 || zip16(b, at+34) != 0 {
			return nil, rt.Map[string, DocZipEntry]{}, zipInvalid()
		}
		extra := at + 46 + zip16(b, at+28)
		limit := extra + zip16(b, at+30)
		next := limit + zip16(b, at+32)
		if next > end {
			return nil, rt.Map[string, DocZipEntry]{}, zipInvalid()
		}
		name := rt.Lossy(b[at+46 : extra])
		size, compressed, local, err := zipSizes(b, at, extra, limit)
		if err != nil {
			return nil, rt.Map[string, DocZipEntry]{}, err
		}
		v, err := docZipTotal(name, size, compressed, total)
		if err != nil {
			return nil, rt.Map[string, DocZipEntry]{}, err
		}
		total = v
		method := binary.LittleEndian.Uint16(b[(at + 10):])
		if local > start || start-local < 30 || zip32(b, local) != 0x04034b50 || binary.LittleEndian.Uint16(b[(local+8):]) != method || zip16(b, at+8)%2 != 0 || zip16(b, local+6)%2 != 0 {
			return nil, rt.Map[string, DocZipEntry]{}, zipInvalid()
		}
		data := local + 30 + zip16(b, local+26) + zip16(b, local+28)
		if data > start || compressed > start-data || entries.Has(name) {
			return nil, rt.Map[string, DocZipEntry]{}, zipInvalid()
		}
		entries.Insert(name, DocZipEntry{Method: method, Crc: binary.LittleEndian.Uint32(b[(at + 16):]), Start: data, Compressed: compressed, Size: size})
		names = append(names, name)
		at = next
	}
	if at != end {
		return nil, rt.Map[string, DocZipEntry]{}, zipInvalid()
	}
	return names, entries, nil
}

func docZip(h *Host, path string) (DocZip, error) {
	// Bound the in-memory container independently of its decompressed content.
	data, err := h.Fs.ReadRegularBounded(path, 134217728)
	if err != nil {
		failure := err.(sys.IoError)
		return DocZip{}, UsageError{Message: gateMapError(failure.Kind)}
	}
	names, entries, err := docZipIndex(data)
	if err != nil {
		return DocZip{}, err
	}
	return DocZip{Names: names, Entries: entries, Data: data}, nil
}

func zipDecode(name string, entry DocZipEntry, bytesValue []byte) (string, error) {
	if len(bytesValue) != entry.Size {
		return "", UsageError{Message: "failed to read " + name + ": invalid size"}
	}
	if crc32.ChecksumIEEE(bytesValue) != entry.Crc {
		return "", UsageError{Message: "failed to read " + name + ": Invalid checksum"}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		detail := promptUTF8Error(bytesValue)
		return "", UsageError{Message: "failed to decode " + name + " as UTF-8: " + detail}
	}
	return v, nil
}

func docZipText(zip *DocZip, name string) (string, error) {
	entry, ok := zip.Entries.Get(name)
	if !ok {
		return "", UsageError{Message: "missing zip entry " + name + ": specified file not found in archive"}
	}
	total, err := docZipTotal(name, entry.Size, entry.Compressed, zip.TotalRead)
	if err != nil {
		return "", err
	}
	input := zip.Data[entry.Start : entry.Start+entry.Compressed]
	var text string
	switch entry.Method {
	case 0:
		v, err := zipDecode(name, entry, input)
		if err != nil {
			return "", err
		}
		text = v
	case 8:
		raw, err := codec.Inflate(input, codec.Limits{MaxOut: entry.Size})
		if err != nil {
			return "", UsageError{Message: "failed to read " + name + ": invalid deflate stream"}
		}
		bytesValue := raw
		v2, err := zipDecode(name, entry, bytesValue)
		if err != nil {
			return "", err
		}
		text = v2
	default:
		return "", UsageError{Message: "missing zip entry " + name + ": unsupported compression method"}
	}
	zip.TotalRead = total
	return text, nil
}
