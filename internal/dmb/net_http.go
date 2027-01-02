package dmb

import (
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type NetUrl struct {
	URL    string
	Origin string
	Host   string
	Local  bool
}

func netValidateOrigin(h *Host, host string, port *uint16, scheme string, extra ...string) (bool, error) {
	flag := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DMB_ALLOW_LOCAL_API_BASE"), "")))
	local := (flag == "1" || flag == "true") && (host == "localhost" || host == "127.0.0.1" || host == "::1")
	if scheme != "https" && !(local && scheme == "http") {
		return false, UsageError{Message: "egress URL must use https:// (got \"" + scheme + "\")"}
	}
	if !local {
		if !ciIn(extra, host) && !ciIn([]string{"api.github.com", "github.com", "raw.githubusercontent.com", "export.arxiv.org", "arxiv.org", "api.openalex.org", "api.ror.org", "api.crossref.org", "api.semanticscholar.org", "www.ebi.ac.uk", "eutils.ncbi.nlm.nih.gov", "api2.openreview.net", "api.ies.ed.gov", "clinicaltrials.gov", "api.biorxiv.org", "zenodo.org", "api.archives-ouvertes.fr", "api.datacite.org", "huggingface.co", "datatracker.ietf.org", "registry.npmjs.org", "crates.io", "pypi.org", "api.deps.dev", "www.federalregister.gov", "search.worldbank.org", "hn.algolia.com", "api.fxtwitter.com", "api.stackexchange.com", "en.wikipedia.org", "www.wikidata.org"}, host) {
			return false, UsageError{Message: "egress host \"" + host + "\" is not in the allowlist (set DMB_ALLOW_LOCAL_API_BASE=1 for loopback local tests)"}
		}
		if port != nil && *port != 443 {
			return false, UsageError{Message: "egress URL must use standard HTTPS port 443 (got " + strconv.Itoa(int(*port)) + ")"}
		}
	}
	return local, nil
}

func netTarget(h *Host, raw string, extra ...string) (NetUrl, error) {
	url := rt.Trim(raw)
	if url == "" {
		return NetUrl{}, UsageError{Message: "empty egress URL"}
	}
	for c := range rt.Chars(url) {
		if c <= 32 || c == 34 || c == 92 || c == 127 {
			return NetUrl{}, UsageError{Message: "invalid egress URL"}
		}
	}
	parts := rt.SplitN(url, "://", 2)
	if len(parts) != 2 {
		return NetUrl{}, UsageError{Message: "invalid egress URL \"" + url + "\": relative URL without a base"}
	}
	scheme := rt.AsciiLower(parts[0])
	rest := parts[1]
	pos := len(rest)
	for _, mark := range []string{"/", "?", "#"} {
		i, ok := rt.Find(rest, mark)
		if !ok {
			i = len(rest)
		}
		if i < pos {
			pos = i
		}
	}
	authority := rt.AsciiLower(rest[:pos])
	if strings.Contains(authority, "@") {
		return NetUrl{}, UsageError{Message: "egress URL must not contain embedded credentials"}
	}
	host, port := httpSplitHostPort(authority)
	local, err := netValidateOrigin(h, host, port, scheme, extra...)
	if err != nil {
		return NetUrl{}, err
	}
	var name string
	if host == "::1" {
		name = "[::1]"
	} else {
		name = host
	}
	origin := scheme + "://" + name
	if port != nil {
		var v uint16
		if scheme == "https" {
			v = 443
		} else {
			v = 80
		}
		if *port != v {
			origin += (":" + strconv.Itoa(int(*port)))
		}
	}
	path := rest[pos:len(rest)]
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return NetUrl{URL: origin + path, Origin: origin, Host: host, Local: local}, nil
}

func netValidateEgressURL(h *Host, raw string) (string, error) {
	v, err := netTarget(h, raw)
	if err != nil {
		return "", err
	}
	return v.URL, nil
}

// Dns.resolve supplies canonical literals. Pin curl to checked addresses.
func netPublicIP(ip string) bool {
	if strings.Contains(ip, ":") {
		return (strings.HasPrefix(ip, "2") || strings.HasPrefix(ip, "3")) && !strings.HasPrefix(ip, "2001:db8:") && !strings.HasPrefix(ip, "2002:")
	}
	parts := rt.Split(ip, ".")
	if len(parts) != 4 {
		return false
	}
	var octets []byte
	for _, part := range parts {
		v, err := rt.ParseUint(part, byte(math.MaxUint8))
		if err != nil {
			return false
		}
		octets = append(octets, v)
	}
	a := octets[0]
	b := octets[1]
	c := octets[2]
	return !(a == 0 || a == 10 || a == 127 || a >= 224 || a == 100 && b >= 64 && b <= 127 || a == 169 && b == 254 || a == 172 && b >= 16 && b <= 31 || a == 192 && (b == 168 || b == 0 && (c == 0 || c == 2)) || a == 198 && (b == 18 || b == 19 || b == 51 && c == 100) || a == 203 && b == 0 && c == 113)
}

type NetResponse struct {
	Status   uint16
	Body     string
	Retry    string
	Redirect string
}

func netJSONHeaders(h *Host, target NetUrl, args *[]string, payload *string) error {
	*args = append(*args, "--header")
	*args = append(*args, "Accept: application/json")
	if target.Host == "api.github.com" || target.Host == "github.com" {
		found := h.Env.Var("GITHUB_TOKEN")
		if found == nil {
			found = new(rt.Or(h.Env.Var("GH_TOKEN"), ""))
		}
		token := *found
		if !(rt.Trim(token) == "") {
			for c := range rt.Chars(token) {
				if c < 33 || c > 126 || c == 34 || c == 92 {
					return UsageError{Message: "invalid token format"}
				}
			}
			*payload += ("header = \"Authorization: Bearer " + token + "\"\n")
		}
	}
	return nil
}

func netPin(h *Host, target NetUrl, args *[]string) error {
	ips, err := h.DNS.Resolve(target.Host)
	if err != nil {
		return UsageError{Message: "request failed: DNS resolution failed"}
	}
	var pinned []string
	for _, ip := range ips {
		if netPublicIP(ip) {
			var v string
			if strings.Contains(ip, ":") {
				v = "[" + ip + "]"
			} else {
				v = ip
			}
			pinned = append(pinned, v)
		}
	}
	if len(pinned) == 0 {
		return UsageError{Message: "request failed: no public address"}
	}
	*args = append(*args, "--resolve")
	*args = append(*args, target.Host+":443:"+strings.Join(pinned, ","))
	return nil
}

func netResponse(raw string, maxBytes int) (NetResponse, error) {
	var fields []string
	end := len(raw)
	for range 3 {
		index, ok := rt.FindLast(raw[:end], "\n")
		if !ok {
			return NetResponse{}, UsageError{Message: "missing HTTP response status"}
		}
		fields = append(fields, rt.Trim(raw[index+1:end]))
		end = index
	}
	if end > maxBytes {
		return NetResponse{}, UsageError{Message: "response body too large"}
	}
	status, err := rt.ParseUint(fields[2], uint16(math.MaxUint16))
	if err != nil {
		return NetResponse{}, UsageError{Message: "invalid HTTP response status"}
	}
	return NetResponse{Status: status, Body: raw[:end], Retry: fields[1], Redirect: fields[0]}, nil
}

func netTransfer(h *Host, target NetUrl, maxBytes, timeoutMs int, json bool) (NetResponse, error) {
	curl, err := netCurl(h)
	if err != nil {
		return NetResponse{}, err
	}
	args := []string{"-q", "--silent", "--noproxy", "*", "--globoff", "--proto", "=https,http", "--max-time", strconv.Itoa((timeoutMs + 999) / 1000), "--max-filesize", strconv.Itoa(maxBytes), "--user-agent", "deepmodebot-dmb-net/" + dmbVersion, "--config", "-", "--write-out", "\n%{http_code}\n%header{retry-after}\n%{redirect_url}"}
	if !target.Local {
		if err := netPin(h, target, &args); err != nil {
			return NetResponse{}, err
		}
	}
	payload := "url = \"" + target.URL + "\"\n"
	if json {
		if err := netJSONHeaders(h, target, &args, &payload); err != nil {
			return NetResponse{}, err
		}
	}
	bytesValue, err := ghbPipe(h, curl, args, payload, maxBytes+65536, timeoutMs+3000, "network request")
	if err != nil {
		return NetResponse{}, err
	}
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return NetResponse{}, UsageError{Message: "invalid response encoding"}
	}
	v, err := netResponse(raw, maxBytes)
	if err != nil {
		return NetResponse{}, err
	}
	return v, nil
}

func netRequest(h *Host, url string, maxBytes, timeoutMs int, json bool, extra ...string) (NetResponse, error) {
	target, err := netTarget(h, url, extra...)
	if err != nil {
		return NetResponse{}, err
	}
	for range 5 {
		resp, err := netTransfer(h, target, maxBytes, timeoutMs, json)
		if err != nil {
			return NetResponse{}, err
		}
		if resp.Redirect == "" || resp.Status < 300 || resp.Status >= 400 {
			return resp, nil
		}
		next, err := netTarget(h, resp.Redirect, extra...)
		if err != nil {
			return NetResponse{}, err
		}
		if next.Origin != target.Origin {
			return NetResponse{}, UsageError{Message: "blocked cross-origin redirect from " + target.Origin + " to " + next.Origin}
		}
		target = next
	}
	return NetResponse{}, UsageError{Message: "too many redirects"}
}

func netGet(h *Host, url string, maxBytes, timeoutMs int, extra ...string) (uint16, string, error) {
	resp, err := netRequest(h, url, maxBytes, timeoutMs, false, extra...)
	if err != nil {
		return 0, "", err
	}
	return resp.Status, resp.Body, nil
}

func rhGet(h *Host, url string) (jsonx.Value, error) {
	for i := range 3 {
		resp, err := netRequest(h, url, 8388608, 18000, true)
		if err != nil {
			return jsonx.Value{}, err
		}
		code := resp.Status
		if i < 2 && (code == 429 || code == 502 || code == 503 || code == 504) {
			var delay int64
			if i == 0 {
				delay = 300
			} else {
				delay = 900
			}
			secs := rt.Try(rt.ParseCount(resp.Retry)).Option()
			if secs != nil {
				if *secs > 3 {
					delay = 3000
				} else {
					delay = int64(*secs) * 1000
				}
			}
			h.Clock.Sleep(time.Duration(delay) * time.Millisecond)
			continue
		}
		if code < 200 || code >= 300 {
			var reason string
			switch code {
			case 400:
				reason = " Bad Request"
			case 401:
				reason = " Unauthorized"
			case 403:
				reason = " Forbidden"
			case 404:
				reason = " Not Found"
			case 429:
				reason = " Too Many Requests"
			case 500:
				reason = " Internal Server Error"
			case 502:
				reason = " Bad Gateway"
			case 503:
				reason = " Service Unavailable"
			case 504:
				reason = " Gateway Timeout"
			default:
				reason = ""
			}
			return jsonx.Value{}, UsageError{Message: "HTTP " + strconv.Itoa(int(code)) + reason + ": " + rt.Trim(firstChars(resp.Body, 180))}
		}
		v, err := jsonx.Parse(resp.Body)
		if err != nil {
			bad := err.(jsonx.Bad)
			return jsonx.Value{}, UsageError{Message: "invalid JSON: " + guardJSONError(resp.Body, bad)}
		}
		return v, nil
	}
	return jsonx.Value{}, UsageError{Message: "request failed"}
}
