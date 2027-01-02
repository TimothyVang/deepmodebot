package dmb

import (
	"math"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func httpSplitHostPort(addr string) (string, *uint16) {
	s := rt.AsciiLower(rt.Trim(addr))
	if strings.HasPrefix(s, "[") {
		end, ok := rt.Find(s, "]")
		if !ok {
			return s, nil
		}
		host := rt.Trim(s[1:end])
		if end+1 == len(s) {
			return host, nil
		}
		if s[end+1] != 58 {
			return s, nil
		}
		port, err := rt.ParseUint(s[end+2:len(s)], uint16(math.MaxUint16))
		if err != nil {
			return s, nil
		}
		return host, new(port)
	}
	v, v2 := rt.Find(s, ":")
	if result := rt.TryOK(v, v2, rt.NotFound{}); result.Err == nil {
		port, err := rt.ParseUint(s[result.Value+1:len(s)], uint16(math.MaxUint16))
		if err != nil {
			return s, nil
		}
		return rt.Trim(s[:result.Value]), new(port)
	}
	return s, nil
}

func httpLoopback(addr string) bool {
	host, _ := httpSplitHostPort(addr)
	if host == "localhost" {
		return true
	}
	ip, err := sys.ParseAddr(host)
	if err != nil {
		return false
	}
	text := ip.String()
	return text == "::1" || strings.HasPrefix(text, "127.")
}

func httpValidateBind(addr, token string) error {
	if !httpLoopback(addr) && rt.Trim(token) == "" {
		return UsageError{Message: "refusing to bind non-loopback address \"" + addr + "\" without auth_token; set DMB_STUDIO_TOKEN or auth_token in ~/.deepmodebot/runtime.json"}
	}
	return nil
}

func httpAllowedOrigin(origin, addr string) bool {
	// Only reflect a value that can be serialized as a single HTTP header.
	for _, b := range []byte(origin) {
		if b < 32 || b >= 127 {
			return false
		}
	}
	_, bound := httpSplitHostPort(addr)
	if bound == nil {
		return false
	}
	expected := *bound
	if expected == 0 {
		return false
	}
	url, err := rt.ParseURL(origin)
	if err != nil {
		return false
	}
	var defaultPort uint16
	switch url.Scheme {
	case "http":
		defaultPort = 80
	case "https":
		defaultPort = 443
	default:
		return false
	}
	// The CORS allowlist is narrower than the 127/8 bind range.
	return (url.Host == "localhost" || url.Host == "127.0.0.1" || url.Host == "[::1]") && rt.Or(url.Port, defaultPort) == expected
}

func httpPublic(path string) bool {
	switch path {
	case "/ok", "/health", "/info", "/api/v1/info", "/", "/index.html":
		return true
	default:
		return strings.HasPrefix(path, "/webhooks/")
	}
}

func httpHasToken(req HttpRequest, token string) bool {
	if token == "" {
		return false
	}
	auth, _ := req.Headers.Get("authorization")
	var value string
	if strings.HasPrefix(auth, "Bearer ") {
		value = auth[7:len(auth)]
	} else {
		value = auth
	}
	if value == "" {
		v, _ := req.Headers.Get("x-api-key")
		value = v
	}
	return rt.SameSecret([]byte(value), []byte(token))
}

func httpHostError(req HttpRequest, addr, token string, publicPath bool, authed, mutating bool) *HttpResponse {
	if found := req.Headers.Lookup("host"); found != nil {
		host := rt.Trim(*found)
		if host == "" {
			return new(httpError(403, "invalid host header"))
		}
		for _, b := range []byte(host) {
			if b <= 32 || b >= 127 {
				return new(httpError(403, "invalid host header"))
			}
		}
		if !httpLoopback(host) {
			bound, _ := httpSplitHostPort(addr)
			requested, _ := httpSplitHostPort(host)
			wildcard := bound == "0.0.0.0" || bound == "::"
			allowRemote := wildcard && !(token == "") && (!publicPath || authed)
			if !allowRemote && (bound == "" || wildcard || requested != bound) {
				return new(httpError(403, "forbidden host header"))
			}
		}
	} else if mutating || !publicPath {
		return new(httpError(403, "missing host header"))
	}
	return nil
}

func httpAccess(req HttpRequest, addr, token string) (*HttpResponse, string) {
	mutating := req.Method != "GET" && req.Method != "HEAD" && req.Method != "OPTIONS"
	publicPath := httpPublic(req.Path)
	authed := httpHasToken(req, token)
	if found := httpHostError(req, addr, token, publicPath, authed, mutating); found != nil {
		return new(*found), ""
	}
	v, _ := req.Headers.Get("origin")
	origin := rt.Trim(v)
	allowed := !(origin == "") && httpAllowedOrigin(origin, addr)
	if !(origin == "") && !allowed {
		if mutating && !strings.HasPrefix(req.Path, "/webhooks/") {
			return new(httpError(403, "cross-origin mutating request blocked")), ""
		}
		if req.Method == "OPTIONS" {
			return new(HttpResponse{Status: 403, ContentType: ""}), ""
		}
	}
	var cors string
	if allowed {
		cors = origin
	} else {
		cors = ""
	}
	if req.Method == "OPTIONS" {
		return new(HttpResponse{Status: 204, ContentType: ""}), cors
	}
	if !(token == "") && !publicPath && !authed {
		return new(httpError(401, "unauthorized")), cors
	}
	return nil, cors
}
