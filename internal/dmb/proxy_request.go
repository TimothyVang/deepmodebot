package dmb

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const proxyLimit int = 16777216

func proxyAuthenticated(token string, req HttpRequest) bool {
	if token == "" {
		return false
	}
	auth, _ := req.Headers.Get("proxy-authorization")
	value, ok2 := req.Headers.Get("x-dmb-proxy-token")
	if !ok2 {
		v, ok3 := strings.CutPrefix(auth, "Bearer ")
		if !ok3 {
			v = auth
		}
		value = v
	}
	return rt.SameSecret([]byte(value), []byte(token))
}

func proxyOmit(key string) bool {
	return ciIn([]string{"host", "connection", "content-length", "transfer-encoding", "keep-alive", "expect", "upgrade", "proxy-authenticate", "proxy-authorization", "proxy-connection", "te", "trailer", "trailers", "x-dmb-target-url", "x-dmb-proxy-token"}, key)
}

func proxyValidKey(key string) bool {
	if key == "" {
		return false
	}
	for _, b := range []byte(key) {
		if !rt.IsASCIIAlnum(b) && b != 45 && b != 95 {
			return false
		}
	}
	return true
}

func proxyValidValue(value string) bool {
	for _, b := range []byte(value) {
		if b < 32 || b == 127 {
			return false
		}
	}
	return true
}

func proxyValidHost(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	if result := rt.Try(sys.ParseIPv4(host)); result.Err == nil {
		return result.Value.String() == host && netPublicIP(host)
	}
	labels := rt.Split(host, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, b := range []byte(label) {
			if !rt.IsASCIIAlnum(b) && b != 45 {
				return false
			}
		}
	}
	// Exclude alternate numeric address spellings interpreted specially by URL clients.
	for _, b := range []byte(labels[len(labels)-1]) {
		if b < 97 || b > 122 {
			return false
		}
	}
	return true
}

func proxyRulesValid(rules jsonx.Value) bool {
	if !rules.IsObject() {
		return false
	}
	keys := rules.Keys()
	values := rules.Items()
	var hosts rt.Set[string]
	for i := range len(keys) {
		host := rt.AsciiLower(rt.Trim(keys[i]))
		if !proxyValidHost(host) || !hosts.Insert(host) {
			return false
		}
		value := values[i]
		if !value.IsObject() {
			return false
		}
		names := value.Keys()
		headers := value.Items()
		var seen rt.Set[string]
		for j := range len(names) {
			key := rt.AsciiLower(names[j])
			found := headers[j].AsString()
			if found == nil {
				return false
			}
			value2 := *found
			if !proxyValidKey(key) || proxyOmit(key) || !seen.Insert(key) || !proxyValidValue(value2) {
				return false
			}
		}
	}
	return !(hosts.Len() == 0)
}

func proxyDestination(target string) *rt.Tuple2[string, string] {
	for _, b := range []byte(target) {
		if b <= 32 || b >= 127 || b == 34 || b == 92 || b == 35 {
			return nil
		}
	}
	parts := rt.SplitN(target, "://", 2)
	if len(parts) != 2 || rt.AsciiLower(parts[0]) != "https" {
		return nil
	}
	rest := parts[1]
	found := rt.FindAny2([]byte(rest), 47, 63)
	if found == nil {
		found = new(len(rest))
	}
	cut := *found
	authority := rt.AsciiLower(rest[:cut])
	host, ok := strings.CutSuffix(authority, ":443")
	if !ok {
		host = authority
	}
	if !proxyValidHost(host) {
		return nil
	}
	path := rest[cut:len(rest)]
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return new(rt.Tuple2[string, string]{A: host, B: "https://" + host + path})
}

func proxyInjected(rules jsonx.Value, host string) *rt.Map[string, string] {
	if !proxyRulesValid(rules) {
		return nil
	}
	if !rules.IsObject() {
		return nil
	}
	keys := rules.Keys()
	values := rules.Items()
	for i := range len(keys) {
		if rt.AsciiLower(rt.Trim(keys[i])) != host {
			continue
		}
		value := values[i]
		if !value.IsObject() {
			return nil
		}
		names := value.Keys()
		headers := value.Items()
		var out rt.Map[string, string]
		for j := range len(names) {
			v := rt.AsciiLower(names[j])
			found := headers[j].AsString()
			if found == nil {
				return nil
			}
			out.Insert(v, *found)
		}
		return new(out)
	}
	return nil
}

func proxyPinned(addresses []string) *string {
	var checked []string
	for _, address := range addresses {
		if strings.Contains(address, ":") {
			ip, err := sys.ParseIPv6(address)
			if err != nil {
				return nil
			}
			octets := ip.AsSlice()
			if !netPublicIP(ip.String()) || octets[0] == 32 && octets[1] == 1 && octets[2] == 0 && octets[3] == 0 {
				return nil
			}
			checked = append(checked, "["+ip.String()+"]")
		} else {
			ip, err := sys.ParseIPv4(address)
			if err != nil {
				return nil
			}
			if !netPublicIP(ip.String()) {
				return nil
			}
			checked = append(checked, ip.String())
		}
	}
	if len(checked) == 0 {
		return nil
	}
	return new(strings.Join(checked, ","))
}

func proxyConnection(value string) rt.Set[string] {
	var names rt.Set[string]
	for _, item := range rt.Split(value, ",") {
		names.Insert(rt.AsciiLower(rt.Trim(item)))
	}
	return names
}

func proxyConfig(req HttpRequest, url string, injected rt.Map[string, string]) *string {
	var config strings.Builder
	config.WriteString("url = " + jsonx.Encode(url) + "\n")
	v, _ := req.Headers.Get("connection")
	remove := proxyConnection(v)
	for _, name := range slices.Clone(req.Headers.Keys()) {
		key := rt.AsciiLower(name)
		if proxyOmit(key) || remove.Has(key) || injected.Lookup(key) != nil {
			continue
		}
		if !proxyValidKey(key) {
			return nil
		}
		value, ok2 := req.Headers.Get(name)
		if !ok2 {
			return nil
		}
		if !proxyValidValue(value) {
			return nil
		}
		config.WriteString("header = " + jsonx.Encode(key+": "+value) + "\n")
	}
	for _, name2 := range slices.Clone(injected.Keys()) {
		value, ok2 := injected.Get(name2)
		if !ok2 {
			return nil
		}
		config.WriteString("header = " + jsonx.Encode(name2+": "+value) + "\n")
	}
	var body string
	if len(req.Raw) > 0 {
		v2, err := rt.Text(req.Raw)
		if err != nil {
			return nil
		}
		body = v2
	} else {
		body = req.Body
	}
	if !(body == "") {
		if req.Method == "HEAD" {
			return nil
		}
		for _, b := range []byte(body) {
			if b < 32 && b != 9 && b != 10 && b != 13 {
				return nil
			}
		}
		// data-raw keeps leading @ literal. Never let the body denote a host file.
		config.WriteString("data-raw = " + jsonx.Encode(body) + "\n")
	}
	return new(config.String())
}

// Curl decodes chunk framing. Build a new close-delimited reply from the
// validated status and headers, keeping response bytes out of UTF-8 conversion.
func proxyWire(raw []byte, head bool, start int, status uint16, lines []string) *[]byte {
	var headers []rt.Tuple2[string, string]
	var connection strings.Builder
	end := len(lines)
	for i := 1; i < end; i++ {
		pair := rt.SplitN(lines[i], ":", 2)
		if len(pair) != 2 {
			return nil
		}
		name := rt.AsciiLower(pair[0])
		value := rt.Trim(pair[1])
		if !proxyValidKey(name) || !proxyValidValue(value) {
			return nil
		}
		if name == "connection" {
			connection.WriteString("," + value)
		}
		if !proxyOmit(name) {
			headers = append(headers, rt.Tuple2[string, string]{A: name, B: value})
		}
	}
	remove := proxyConnection(connection.String())
	wire := []byte(nil)
	wire = append(wire, ("HTTP/1.1 " + strconv.Itoa(int(status)) + " Response\r\nConnection: close\r\n")...)
	for _, item := range headers {
		if !remove.Has(item.A) {
			wire = append(wire, (item.A + ": " + item.B + "\r\n")...)
		}
	}
	sendBody := !head && status != 204 && status != 304
	if sendBody {
		wire = append(wire, ("Content-Length: " + strconv.Itoa(len(raw)-start) + "\r\n")...)
	}
	wire = append(wire, "\r\n"...)
	if sendBody {
		wire = append(wire, raw[start:len(raw)]...)
	}
	return new(wire)
}

func proxyReply(raw []byte, head bool) *[]byte {
	start := 0
	limit := min(len(raw), 65536)
	for start < limit {
		end := rt.FindBytes(raw, start, limit, []byte("\r\n\r\n"))
		if end == limit {
			return nil
		}
		block, err := rt.Text(raw[start:end])
		if err != nil {
			return nil
		}
		start = end + 4
		lines := rt.Split(block, "\r\n")
		parts := rt.Split(lines[0], " ")
		if len(parts) < 2 || !ciIn([]string{"HTTP/1.0", "HTTP/1.1", "HTTP/2", "HTTP/3"}, parts[0]) {
			return nil
		}
		status, err := rt.ParseUint(parts[1], uint16(math.MaxUint16))
		if err != nil {
			return nil
		}
		if status == 100 || status == 102 || status == 103 {
			continue
		}
		if status < 200 || status > 599 || len(raw)-start > proxyLimit {
			return nil
		}
		return proxyWire(raw, head, start, status, lines)
	}
	return nil
}

func proxyTransfer(h *Host, config string, method, pin string) *[]byte {
	// Resolve only an OS-owned client and isolate it from inherited proxy,
	// tracing, certificate overrides and credential environment variables.
	windows := sys.Target() == sys.Windows
	var system string
	if windows {
		system = rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows")
	} else {
		system = ""
	}
	var exe string
	if windows {
		exe = nativeJoin(system, "System32/curl.exe")
	} else {
		exe = "/usr/bin/curl"
	}
	if !fileExists(h, exe) {
		return nil
	}
	cmd := sys.NewCommand(exe)
	var env []string
	if windows {
		env = append(env, "SystemRoot="+system)
	}
	cmd.Env = new(env)
	cmd.Args = []string{"-q", "--silent", "--globoff", "--noproxy", "*", "--proto", "=https", "--max-redirs", "0", "--max-time", "60", "--max-filesize", "16777216", "--resolve", pin, "--include", "--config", "-"}
	if method == "HEAD" {
		cmd.Args = append(cmd.Args, "--head")
	} else {
		cmd.Args = append(cmd.Args, "--request")
		cmd.Args = append(cmd.Args, method)
	}
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		return nil
	}
	if rt.TryUnit(child.WriteAll([]byte(config))).Err != nil {
		child.Abort()
		return nil
	}
	child.CloseStdin()
	raw, err := boundedStdout(h, child, proxyLimit+65536, h.Clock.Now()+61000000000, "proxy")
	if err != nil {
		child.Abort()
		return nil
	}
	result, err := child.CloseExit()
	if err != nil {
		return nil
	}
	if result != sys.ExitCode(0) {
		return nil
	}
	return proxyReply(raw, method == "HEAD")
}

func proxyError(code uint16, text string, head bool) []byte {
	return httpWire(HttpResponse{Status: code, Body: text, ContentType: "text/plain; charset=utf-8"}, "", head, false)
}

// Reflect only a validated host in denials, never URL credentials or a query.
func proxyDenial(target string, rules jsonx.Value) string {
	parts := rt.SplitN(target, "://", 2)
	if len(parts) != 2 {
		return "invalid target URL"
	}
	if rt.AsciiLower(parts[0]) != "https" {
		return "secret proxy only permits https:// targets"
	}
	rest := parts[1]
	found := rt.FindAny2([]byte(rest), 47, 63)
	if found == nil {
		found = new(len(rest))
	}
	cut := *found
	authority := rt.AsciiLower(rest[:cut])
	if strings.Contains(authority, "@") {
		return "secret proxy forbids embedded URL credentials"
	}
	host := rt.SplitN(authority, ":", 2)[0]
	if !proxyValidHost(host) && rt.Try(sys.ParseIPv4(host)).Err != nil {
		return "invalid target URL"
	}
	if proxyInjected(rules, host) == nil {
		return "host \"" + host + "\" not in secret proxy allowlist"
	}
	return "only standard HTTPS port 443 is permitted"
}

func proxyForward(h *Host, rules jsonx.Value, token string, req HttpRequest) []byte {
	head := req.Method == "HEAD"
	if !proxyAuthenticated(token, req) {
		return proxyError(407, "unauthorized secret proxy request", head)
	}
	if !ciIn([]string{"GET", "HEAD", "POST", "PUT", "DELETE", "PATCH", "OPTIONS"}, req.Method) {
		return proxyError(405, "unsupported method", head)
	}
	target, ok := req.Headers.Get("x-dmb-target-url")
	if !ok {
		if strings.HasPrefix(req.Path, "/") {
			target = ""
		} else {
			target = req.Path
		}
	}
	if target == "" {
		return proxyError(400, "missing target URL", head)
	}
	found := proxyDestination(target)
	if found == nil {
		return proxyError(403, proxyDenial(target, rules), head)
	}
	found2 := proxyInjected(rules, found.A)
	if found2 == nil {
		return proxyError(403, "host \""+found.A+"\" not in secret proxy allowlist", head)
	}
	if len(req.Raw) > proxyLimit || len(req.Body) > proxyLimit {
		return proxyError(413, "request exceeds 16 MiB limit", head)
	}
	found3 := proxyConfig(req, found.B, *found2)
	if found3 == nil {
		return proxyError(415, "unsupported request headers or body", head)
	}
	addresses, err := h.DNS.Resolve(found.A)
	if err != nil {
		return proxyError(502, "DNS lookup failed", head)
	}
	if len(addresses) == 0 {
		return proxyError(502, "DNS lookup failed", head)
	}
	found4 := proxyPinned(addresses)
	if found4 == nil {
		return proxyError(403, "target address is not allowed", head)
	}
	found5 := proxyTransfer(h, *found3, req.Method, found.A+":443:"+*found4)
	if found5 == nil {
		found5 = new(proxyError(502, "upstream request failed", head))
	}
	return *found5
}
