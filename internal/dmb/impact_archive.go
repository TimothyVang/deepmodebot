package dmb

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

// Only read the fixed-time, uncompressed archive produced by outcome_snapshot.
func impactTarNumber(field []byte) (int, error) {
	n := 0
	for _, b := range field {
		if b == 0 || b == 32 {
			break
		}
		if b < 48 || b > 55 {
			return 0, UsageError{Message: "invalid skill archive size"}
		}
		n = n*8 + int(b-48)
	}
	return n, nil
}

func impactTarField(bytesValue *[]byte, offset int, width, value int) {
	n := value
	for i := range width {
		(*bytesValue)[offset+width-1-i] = byte(48 + n%8)
		n /= 8
	}
	(*bytesValue)[offset+width] = 0
}

func impactTarPad(out *[]byte, block int) {
	for len(*out)%block != 0 {
		*out = append(*out, 0)
	}
}

func impactTarEmit(out, header *[]byte, data []byte) {
	impactTarField(header, 124, 11, len(data))
	for i := 148; i < 156; i++ {
		(*header)[i] = 32
	}
	for i := 329; i < 500; i++ {
		(*header)[i] = 0
	}
	sum := 0
	for _, b := range *header {
		sum += int(b)
	}
	impactTarField(header, 148, 6, sum)
	*out = append(*out, *header...)
	*out = append(*out, data...)
	impactTarPad(out, 512)
}

func impactTarPath(out, header *[]byte, name string) {
	var ascii []byte
	extended := len(name) > 100
	for c := range rt.Chars(name) {
		if c >= 128 {
			extended = true
			ascii = append(ascii, 63)
		} else {
			ascii = append(ascii, byte(c))
		}
	}
	if extended {
		text := " path=" + name + "\n"
		length := len(text) + 1
		for len(strconv.Itoa(length))+len(text) != length {
			length = len(strconv.Itoa(length)) + len(text)
		}
		var pax []byte
		pax = append(pax, []byte("././@PaxHeader")...)
		impactTarPad(&pax, 512)
		for _, offset := range []int{100, 108, 116} {
			impactTarField(&pax, offset, 7, 0)
		}
		impactTarField(&pax, 136, 11, 0)
		pax[156] = 120
		for i := 257; i < 265; i++ {
			pax[i] = (*header)[i]
		}
		impactTarEmit(out, &pax, []byte(strconv.Itoa(length)+text))
	}
	for i := range 100 {
		v, _ := rt.At(ascii, i)
		(*header)[i] = v
	}
}

func impactTarMember(out *[]byte, changes *[]jsonx.Value, header, data []byte, name, skill string) int {
	var block []byte
	block = append(block, header...)
	impactTarPath(out, &block, name)
	if impactCompressible(name, skill) {
		if result := rt.Try(rt.Text(data)); result.Err == nil {
			result2 := impactCompact(result.Value)
			if len(result2.Text) < len(data) {
				after := []byte(result2.Text)
				*changes = append(*changes, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "path", B: cockpitStr(name)}, rt.Tuple2[string, jsonx.Value]{A: "before_sha256", B: cockpitStr(hex.EncodeToString(rt.SHA256(data)))}, rt.Tuple2[string, jsonx.Value]{A: "after_sha256", B: cockpitStr(hex.EncodeToString(rt.SHA256(after)))}, rt.Tuple2[string, jsonx.Value]{A: "before_bytes", B: cockpitNum(len(data))}, rt.Tuple2[string, jsonx.Value]{A: "after_bytes", B: cockpitNum(len(after))}, rt.Tuple2[string, jsonx.Value]{A: "removed", B: tourRows(result2.Removed)}, rt.Tuple2[string, jsonx.Value]{A: "replacements", B: tourRows(result2.Replacements)}}))
				impactTarEmit(out, &block, after)
				return len(data) - len(after)
			}
		}
	}
	impactTarEmit(out, &block, data)
	return 0
}

func impactTarName(header []byte) (string, error) {
	i := 0
	for i < 100 && header[i] != 0 {
		i++
	}
	invalid := UsageError{Message: "invalid skill archive name"}
	name, err := rt.Text(header[:i])
	if err != nil {
		return "", invalid
	}
	if header[345] == 0 {
		return name, nil
	}
	end := 345
	for end < 500 && header[end] != 0 {
		end++
	}
	prefixValue, err := rt.Text(header[345:end])
	if err != nil {
		return "", invalid
	}
	return prefixValue + "/" + name, nil
}

func impactCompression(source OutcomeSkills, skill string) (jsonx.Value, error) {
	data := source.Archive
	var out []byte
	var changes []jsonx.Value
	saved := 0
	pos := 0
	found := false
	pending := ""
	var seen rt.Set[string]
	for pos+512 <= len(data) && data[pos] != 0 {
		header := data[pos : pos+512]
		pos += 512
		size, err := impactTarNumber(header[124:136])
		if err != nil {
			return jsonx.Value{}, err
		}
		if size > len(data)-pos {
			return jsonx.Value{}, UsageError{Message: "invalid skill archive"}
		}
		payload := data[pos : pos+size]
		pos += (size + 511) / 512 * 512
		if header[156] == 120 {
			v, err := impactArchiveRecord(payload)
			if err != nil {
				return jsonx.Value{}, err
			}
			pending = v
			continue
		}
		var name string
		if pending == "" {
			v2, err := impactTarName(header)
			if err != nil {
				return jsonx.Value{}, err
			}
			name = v2
		} else {
			name = pending
		}
		pending = ""
		if header[156] != 48 && header[156] != 53 {
			return jsonx.Value{}, UsageError{Message: "unsupported archive member: " + name}
		}
		file, ok3 := strings.CutSuffix(name, "/")
		if !ok3 {
			file = name
		}
		if _, err := outcomeSkillMember(file, "", 0); err != nil {
			return jsonx.Value{}, err
		}
		if seen.Has(file) {
			return jsonx.Value{}, UsageError{Message: "duplicate archive member: " + file}
		}
		seen.Insert(file)
		if name == skill+"/SKILL.md" && !strings.Contains(skill, "/") {
			found = true
		}
		saved += impactTarMember(&out, &changes, header, payload, name, skill)
	}
	if !found {
		return jsonx.Value{}, UsageError{Message: "unknown skill: " + skill}
	}
	for range 1024 {
		out = append(out, 0)
	}
	impactTarPad(&out, 10240)
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "skill", B: cockpitStr(skill)}, rt.Tuple2[string, jsonx.Value]{A: "files", B: tourRows(changes)}, rt.Tuple2[string, jsonx.Value]{A: "bytes_saved", B: cockpitNum(saved)}, rt.Tuple2[string, jsonx.Value]{A: "source_archive_sha256", B: cockpitStr(hex.EncodeToString(rt.SHA256(data)))}, rt.Tuple2[string, jsonx.Value]{A: "archive_sha256", B: cockpitStr(hex.EncodeToString(rt.SHA256(out)))}}), nil
}

func impactArchiveRecord(payload []byte) (string, error) {
	record, err := rt.Text(payload)
	if err != nil {
		return "", UsageError{Message: "invalid skill archive metadata"}
	}
	path, ok := rt.Find(record, " path=")
	if !ok {
		return "", UsageError{Message: "unsupported skill archive metadata"}
	}
	v, ok2 := strings.CutSuffix(record[path+6:len(record)], "\n")
	if !ok2 {
		return "", UsageError{Message: "invalid skill archive path"}
	}
	return v, nil
}

func impactCandidateHash(source OutcomeSkills, skill string) (string, error) {
	if skill == "" {
		return hex.EncodeToString(rt.SHA256(source.Archive)), nil
	}
	result, err := impactCompression(source, skill)
	if err != nil {
		return "", err
	}
	v, _ := result.Get("bytes_saved")
	if rt.Equal(v.AsInt64(), new(int64(0))) {
		return "", UsageError{Message: "compression produced no verified reduction"}
	}
	return boardDisplay(result, "archive_sha256", ""), nil
}
