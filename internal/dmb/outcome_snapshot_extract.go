package dmb

import (
	"encoding/binary"
	"encoding/hex"
	"hash/crc32"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/codec"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func outcomeSkillMember(name, prefixValue string, mode int) (string, error) {
	if mode != 0 && mode != 8 {
		return "", UsageError{Message: "skill archive contains unsupported member"}
	}
	rel, ok := strings.CutPrefix(name, prefixValue)
	if !ok {
		return "", UsageError{Message: "unexpected skill archive path"}
	}
	if rel == "" || strings.Contains(rel, "\\") || strings.HasPrefix(rel, "/") {
		return "", UsageError{Message: "unexpected skill archive path"}
	}
	for _, part := range rt.Split(rel, "/") {
		if impactBadComponent(part) {
			return "", UsageError{Message: "unsafe relative path: .omp/skills/" + rel}
		}
	}
	return rel, nil
}

// Validate all member types and relative paths before creating any files.
// Skill trees use a single budget for binary and text members together.
func outcomeSkillIndex(b []byte, prefixValue string) ([]rt.Tuple2[string, DocZipEntry], error) {
	// Every central directory record occupies at least 46 bytes. Skills have a separate expanded size budget.
	start, end, count, err := zipDirectory(b, len(b)/46)
	if err != nil {
		return nil, err
	}
	at := start
	var entries []rt.Tuple2[string, DocZipEntry]
	var names rt.Set[string]
	total := 0
	for range count {
		if at+46 > end || zip32(b, at) != 0x02014b50 || zip16(b, at+34) != 0 {
			return nil, zipInvalid()
		}
		extra := at + 46 + zip16(b, at+28)
		limit := extra + zip16(b, at+30)
		next := limit + zip16(b, at+32)
		if next > end {
			return nil, zipInvalid()
		}
		name, err := rt.Text(b[at+46 : extra])
		if err != nil {
			return nil, zipInvalid()
		}
		mode := zip32(b, at+38) >> 28
		if strings.HasSuffix(name, "/") && (mode == 0 || mode == 4) {
			at = next
			continue
		}
		rel, err := outcomeSkillMember(name, prefixValue, mode)
		if err != nil {
			return nil, err
		}
		size, compressed, local, err := zipSizes(b, at, extra, limit)
		if err != nil {
			return nil, err
		}
		if size > 67108864-total {
			return nil, UsageError{Message: "skill archive exceeds 64 MiB"}
		}
		total += size
		method := binary.LittleEndian.Uint16(b[(at + 10):])
		if local > start || start-local < 30 || zip32(b, local) != 0x04034b50 || binary.LittleEndian.Uint16(b[(local+8):]) != method || zip16(b, at+8)%2 != 0 || zip16(b, local+6)%2 != 0 {
			return nil, zipInvalid()
		}
		localEnd := local + 30 + zip16(b, local+26)
		data := localEnd + zip16(b, local+28)
		ok := data > start || compressed > start-data || names.Has(rel)
		if !ok {
			v, _ := rt.Text(b[local+30 : localEnd])
			ok = v != name
		}
		if ok {
			return nil, zipInvalid()
		}
		names.Insert(rel)
		entries = append(entries, rt.Tuple2[string, DocZipEntry]{A: rel, B: DocZipEntry{Method: method, Crc: binary.LittleEndian.Uint32(b[(at + 16):]), Start: data, Compressed: compressed, Size: size}})
		at = next
	}
	if at != end {
		return nil, zipInvalid()
	}
	return entries, nil
}

func outcomeWriteSkill(h *Host, path string, entry DocZipEntry, bytesValue []byte) (string, error) {
	if len(bytesValue) != entry.Size || crc32.ChecksumIEEE(bytesValue) != entry.Crc {
		return "", zipInvalid()
	}
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return "", UsageError{Message: "missing skill parent"}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		failure := err.(sys.IoError)
		return "", UsageError{Message: gateMapError(failure.Kind)}
	}
	if err := workflowWriteNew(h, path, bytesValue); err != nil {
		return "", err
	}
	return hex.EncodeToString(rt.SHA256(bytesValue)), nil
}

func workflowExtractSkills(h *Host, project, prefixValue string, archive []byte, retired string, compressed, destination string) (rt.Map[string, string], error) {
	var hashes rt.Map[string, string]
	v, err := outcomeSkillIndex(archive, prefixValue)
	if err != nil {
		return rt.Map[string, string]{}, err
	}
	for _, item := range v {
		if !(retired == "") && strings.HasPrefix(item.A, retired+"/") {
			continue
		}
		path, err := workflowInside(h, project, destination+"/"+item.A)
		if err != nil {
			return rt.Map[string, string]{}, err
		}
		input := archive[item.B.Start : item.B.Start+item.B.Compressed]
		if impactCompressible(item.A, compressed) {
			if item.B.Method != 0 || len(input) != item.B.Size || crc32.ChecksumIEEE(input) != item.B.Crc {
				return rt.Map[string, string]{}, zipInvalid()
			}
			if result := rt.Try(rt.Text(input)); result.Err == nil {
				result2 := impactCompact(result.Value)
				bytesValue := []byte(result2.Text)
				updated := DocZipEntry{Method: 0, Crc: crc32.ChecksumIEEE(bytesValue), Start: 0, Compressed: len(bytesValue), Size: len(bytesValue)}
				v2, err := outcomeWriteSkill(h, path, updated, bytesValue)
				if err != nil {
					return rt.Map[string, string]{}, err
				}
				hashes.Insert(item.A, v2)
				continue
			}
		}
		var hash string
		switch item.B.Method {
		case 0:
			v2, err := outcomeWriteSkill(h, path, item.B, input)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			hash = v2
		case 8:
			raw, err := codec.Inflate(input, codec.Limits{MaxOut: item.B.Size})
			if err != nil {
				return rt.Map[string, string]{}, UsageError{Message: "failed to read " + item.A + ": invalid deflate stream"}
			}
			v3, err := outcomeWriteSkill(h, path, item.B, raw)
			if err != nil {
				return rt.Map[string, string]{}, err
			}
			hash = v3
		default:
			return rt.Map[string, string]{}, UsageError{Message: "skill archive contains unsupported member"}
		}
		hashes.Insert(item.A, hash)
	}
	return hashes, nil
}
