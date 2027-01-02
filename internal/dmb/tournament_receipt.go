package dmb

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

// Numeric URL hosts can use abbreviated IPv4, or octal and hex components.
// Classify the resolved address without looking up hostnames.
func tourIPNumber(part string) *int {
	if part == "" {
		return nil
	}
	var radix int
	if strings.HasPrefix(part, "0x") {
		radix = 16
	} else if strings.HasPrefix(part, "0") {
		radix = 8
	} else {
		radix = 10
	}
	var first int
	if radix == 16 {
		first = 2
	} else {
		first = 0
	}
	value := 0
	end := len(part)
	for i := first; i < end; i++ {
		found := rt.HexNibble(part[i])
		if found == nil {
			return nil
		}
		digit := *found
		if int(digit) >= radix {
			return nil
		}
		value = value*radix + int(digit)
		if value > 4294967295 {
			return nil
		}
	}
	return new(value)
}

func tourIpv4(host string) *int {
	parts := rt.Split(host, ".")
	if len(parts) == 0 || len(parts) > 4 {
		return nil
	}
	value := 0
	weight := 16777216
	for i := range len(parts) {
		found := tourIPNumber(parts[i])
		if found == nil {
			return nil
		}
		n := *found
		if i+1 == len(parts) {
			if n >= weight*256 {
				return nil
			}
			return new(value + n)
		}
		if n > 255 {
			return nil
		}
		value += weight * n
		weight /= 256
	}
	return nil
}

func tourPublicV4(value int) bool {
	a := value / 16777216
	b := value / 65536 % 256
	c := value / 256 % 256
	if a == 0 || a == 10 || a == 127 || a >= 224 && a <= 239 || value == 4294967295 {
		return false
	}
	if a == 100 && b >= 64 && b <= 127 || a == 169 && b == 254 || a == 172 && b >= 16 && b <= 31 {
		return false
	}
	if a == 192 && (b == 168 || b == 0 && c == 2) {
		return false
	}
	return !(a == 198 && b == 51 && c == 100) && !(a == 203 && b == 0 && c == 113)
}

func tourSegments(text string) []int {
	var words []int
	for _, part := range rt.Split(text, ":") {
		if part == "" {
			continue
		}
		if strings.Contains(part, ".") {
			found := tourIpv4(part)
			if found == nil {
				return []int{}
			}
			v := *found
			words = append(words, v/65536)
			words = append(words, v%65536)
		} else {
			found := tourIPNumber("0x" + part)
			if found == nil {
				return []int{}
			}
			n := *found
			words = append(words, n)
		}
	}
	return words
}

func tourPublicV6(text string) bool {
	pieces := rt.Split(text, "::")
	words := tourSegments(pieces[0])
	if len(pieces) == 2 {
		tail := tourSegments(pieces[1])
		for len(words)+len(tail) < 8 {
			words = append(words, 0)
		}
		for _, segment := range tail {
			words = append(words, segment)
		}
	}
	if len(words) != 8 {
		return false
	}
	a := words[0]
	b := words[1]
	if a >= 0xff00 || a&0xfe00 == 0xfc00 || a&0xffc0 == 0xfe80 {
		return false
	}
	if a == 0x2001 && b == 0xdb8 {
		return false
	}
	zero := words[2] == 0 && words[3] == 0 && words[4] == 0
	if a == 0x64 && b == 0xff9b && (zero && words[5] == 0 || words[2] == 1) {
		return false
	}
	if a == 0 && b == 0 && zero && (words[5] == 0 || words[5] == 0xffff) {
		return tourPublicV4(words[6]*65536 + words[7])
	}
	return true
}

func tourHttps(text string) error {
	invalid := "URL receipt must be an https:// URL with a public host: " + jsonx.Encode(text)
	if len(rt.Fields(text)) != 1 || rt.Trim(text) != text {
		return DbError{Message: invalid}
	}
	parsed, err := rt.ParseURL(text)
	if err != nil {
		return DbError{Message: invalid}
	}
	if parsed.Scheme != "https" || parsed.Host == "" {
		return DbError{Message: invalid}
	}
	host := rt.AsciiLower(percentUnquote(parsed.Host))
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	for strings.HasSuffix(host, ".") {
		host = host[:len(host)-1]
	}
	if host == "" {
		return DbError{Message: invalid}
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") {
		return DbError{Message: "URL receipt cannot target local or internal host: " + host}
	}
	publicIP := true
	if strings.Contains(host, ":") {
		ip, err := sys.ParseAddr(host)
		if err != nil {
			return DbError{Message: invalid}
		}
		host = ip.String()
		publicIP = tourPublicV6(host)
	} else if found := tourIpv4(host); found != nil {
		host = strconv.Itoa(*found/16777216) + "." + strconv.Itoa(*found/65536%256) + "." + strconv.Itoa(*found/256%256) + "." + strconv.Itoa(*found%256)
		publicIP = tourPublicV4(*found)
	} else if findRule(compileRule("(?:^|\\.)(?:[0-9]+|0x[0-9a-f]*)$"), host, 0) != nil {
		return DbError{Message: invalid}
	}
	if !publicIP {
		return DbError{Message: "URL receipt cannot target non-public IP address: " + host}
	}
	return nil
}

func tourFileReceipt(h *Host, text, root string) error {
	found := findRule(compileRule("^(.+?):(\\d+)(?:-(\\d+))?$"), text, 0)
	if found == nil {
		return DbError{Message: "invalid receipt " + jsonx.Encode(text) + ": expected '<repo-rel-path>:<line>', 'https://...', or 'cmd:<cmd> -> <out>'"}
	}
	hit := *found
	rel := hit.Groups[1]
	start, err := rt.ParseCount(hit.Groups[2])
	if err != nil {
		return DbError{Message: "invalid start line"}
	}
	end, err := rt.ParseCount(hit.Groups[3])
	if err != nil {
		end = start
	}
	if strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, "\\") || rt.IsAbsolute(rel) || len(rel) >= 2 && rel[1] == 58 || slices.Contains(rt.Split(rt.Replace(rel, "\\", "/"), "/"), "..") {
		return DbError{Message: "repo receipt must be a relative path inside root without '..': " + rel}
	}
	path, err := proofContained(h, nativeJoin(root, rel), root)
	if err != nil {
		return err
	}
	if !fileExists(h, path) {
		return DbError{Message: "receipt file does not exist inside root: " + rel}
	}
	data, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return DbError{Message: gateMapError(failure.Kind)}
	}
	lines := 1
	for i := range len(data) {
		if data[i] == 10 && i+1 < len(data) {
			lines++
		}
	}
	if start == 0 || end < start || end > lines {
		return DbError{Message: "receipt line " + strconv.Itoa(start) + "-" + strconv.Itoa(end) + " out of range for " + rel + " (" + strconv.Itoa(lines) + " lines)"}
	}
	return nil
}

func tourReceipt(h *Host, raw, root string) (jsonx.Value, error) {
	text := rt.Trim(raw)
	if text == "" {
		return jsonx.Value{}, DbError{Message: "receipt cannot be empty"}
	}
	if strings.HasPrefix(text, "http://") {
		return jsonx.Value{}, DbError{Message: "URL receipt must use https://, not http://"}
	}
	kind := "repo"
	if strings.HasPrefix(text, "https://") {
		if err := tourHttps(text); err != nil {
			return jsonx.Value{}, err
		}
		kind = "url"
	} else if strings.HasPrefix(text, "cmd:") {
		body := rt.Trim(text[4:len(text)])
		split, ok := rt.Find(body, "->")
		if !ok {
			return jsonx.Value{}, DbError{Message: "probe receipt must use 'cmd:<command> -> <observed output>'"}
		}
		if rt.Trim(body[:split]) == "" || rt.Trim(body[split+2:len(body)]) == "" {
			return jsonx.Value{}, DbError{Message: "probe receipt needs both command and observed output"}
		}
		kind = "probe"
	} else if err := tourFileReceipt(h, text, root); err != nil {
		return jsonx.Value{}, err
	}
	v, err := jsonx.Parse("{\"kind\":" + jsonx.Encode(kind) + ",\"raw\":" + jsonx.Encode(text) + "}")
	if err != nil {
		return jsonx.Value{}, DbError{Message: "invalid receipt encoding"}
	}
	return v, nil
}
