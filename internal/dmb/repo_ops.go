package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func repoToday(h *Host) string {
	return firstChars(rt.FormatTime(h.Clock.Wall()), 10)
}

func repoValidDate(date string) bool {
	if len(date) != 10 {
		return false
	}
	stamp, err := rt.ParseTime(date + "T00:00:00Z")
	if err != nil {
		return false
	}
	return strings.HasPrefix(rt.FormatTime(stamp), date)
}

func repoShiftDate(date string, days int64) string {
	stamp, err := rt.ParseTime(date + "T00:00:00Z")
	if err != nil {
		return ""
	}
	if days < -100000 || days > 100000 {
		return ""
	}
	day := stamp.Ns/86400000000000 + days
	if day < -106751 || day > 106751 {
		return ""
	}
	return firstChars(rt.FormatTime(rt.Timestamp{Ns: day * 86400000000000}), 10)
}

func repoValidName(repo string) bool {
	return findRule(compileRule("^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$"), repo, 0) != nil
}

// gh --paginate can emit consecutive arrays without newlines. Only split
// between complete JSON containers, preserving quoted brackets and escapes.
func repoQuoted(c byte, escaped, quote *bool) {
	if *escaped {
		*escaped = false
	} else if c == 92 {
		*escaped = true
	} else if c == 34 {
		*quote = false
	}
}

func repoAppendPage(page string, out *[]jsonx.Value) error {
	value, err := jsonx.Parse(page)
	if err != nil {
		return UsageError{Message: "invalid JSON page"}
	}
	if value.IsList() {
		items := value.Items()

		for n := range len(items) {
			*out = append(*out, items[n])
		}
	} else {
		*out = append(*out, value)
	}
	return nil
}

func repoPages(raw string) ([]jsonx.Value, error) {
	var out []jsonx.Value
	start := 0
	depth := 0
	quote := false
	escaped := false
	errorValue := UsageError{Message: "invalid JSON page"}
	for i := range len(raw) {
		c := raw[i]
		if quote {
			repoQuoted(c, &escaped, &quote)
			continue
		}
		if depth == 0 {
			if c == 32 || c == 10 || c == 13 || c == 9 {
				continue
			}
			if c != 91 && c != 123 {
				return nil, errorValue
			}
			start = i
		}
		if c == 34 {
			quote = true
		} else if c == 91 || c == 123 {
			depth++
		} else if c == 93 || c == 125 {
			depth--
			if depth != 0 {
				continue
			}
			if err := repoAppendPage(raw[start:i+1], &out); err != nil {
				return nil, err
			}
		}
	}
	if depth != 0 {
		return nil, errorValue
	}
	return out, nil
}

func repoGhPages(h *Host, path string) ([]jsonx.Value, error) {
	found := doctorTool(h, "gh")
	if found == nil {
		return nil, UsageError{Message: "GitHub CLI `gh` not found on PATH"}
	}
	gh := *found
	result := installCommand(h, gh, []string{"api", "--paginate", "-H", "Accept: application/vnd.github+json", path})
	if !result.OK {
		var msg string
		if rt.Trim(result.Stderr) == "" {
			msg = rt.Trim(result.Stdout)
		} else {
			msg = rt.Trim(result.Stderr)
		}
		return nil, UsageError{Message: "gh api " + path + " failed: " + msg}
	}
	v, err := repoPages(result.Stdout)
	if err != nil {
		failure := err.(UsageError)
		return nil, UsageError{Message: "invalid JSON from gh api " + path + ": " + failure.Message}
	}
	return v, nil
}

func repoBaseAllowed(base string, local bool) bool {
	var host string
	if local {
		host = `^https?://(?:localhost|127\.0\.0\.1|\[::1\])(?::[0-9]{1,5})?(?:/[a-zA-Z0-9_./-]*)?$`
	} else {
		host = ""
	}
	if local && findRule(compileRule(host), base, 0) != nil {
		return true
	}
	return findRule(compileRule("^https://(?:api\\.)?github\\.com(?:/[a-zA-Z0-9_./-]*)?$"), base, 0) != nil
}

func netCurl(h *Host) (string, error) {
	found := doctorTool(h, "curl")
	if found == nil {
		var v string
		{
			var fallback string
			if sys.Target() == sys.Windows {
				fallback = nativeJoin(rt.Or(h.Env.Var("SystemRoot"), "C:\\Windows"), "System32/curl.exe")
			} else {
				fallback = "/usr/bin/curl"
			}
			if !fileExists(h, fallback) {
				return "", UsageError{Message: "curl is required for network queries"}
			}
			v = fallback
		}
		found = new(v)
	}
	curl := *found
	return curl, nil
}

type RepoRequest struct {
	Cmd sys.Command
	Gh  bool
}

func repoGetPrepare(h *Host, base, path string) (RepoRequest, error) {
	local := rt.AsciiLower(rt.Trim(rt.Or(h.Env.Var("DMB_ALLOW_LOCAL_API_BASE"), "")))
	origin, ok := strings.CutSuffix(rt.Trim(base), "/")
	if !ok {
		origin = rt.Trim(base)
	}
	if !repoBaseAllowed(origin, local == "1" || local == "true") || !strings.HasPrefix(path, "/") || strings.Contains(path, "\\") || strings.Contains(path, "\n") || strings.Contains(path, "\r") || strings.Contains(path, "\x00") {
		return RepoRequest{}, UsageError{Message: "unsupported GitHub API URL"}
	}
	token := h.Env.Var("GITHUB_TOKEN")
	if token == nil {
		token = h.Env.Var("GH_TOKEN")
	}
	if origin == "https://api.github.com" && rt.Or(token, "") != "" {
		if found := doctorTool(h, "gh"); found != nil {
			cmd, err := ompCommand(h, *found, []string{"api", "--hostname", "github.com", "-H", "Accept: application/vnd.github+json", path})
			if err != nil {
				return RepoRequest{}, err
			}
			return RepoRequest{Cmd: cmd, Gh: true}, nil
		}
	}
	curl, err := netCurl(h)
	if err != nil {
		return RepoRequest{}, err
	}
	cmd2, err := ompCommand(h, curl, []string{"-q", "--silent", "--show-error", "--globoff", "--noproxy", "*", "--max-time", "20", "--max-filesize", "4194304", "--header", "Accept: application/vnd.github+json", "--user-agent", "deepmodebot-dmb-net/" + dmbVersion, "--write-out", "%{http_code}", "--url", origin + path})
	if err != nil {
		return RepoRequest{}, err
	}
	return RepoRequest{Cmd: cmd2, Gh: false}, nil
}

func repoGetExecute(h *Host, req RepoRequest) (jsonx.Value, error) {
	result, err := h.Process.Run(req.Cmd)
	if err != nil {
		switch failure := err.(type) {
		case sys.Nonzero:
			if req.Gh {
				return jsonx.Value{}, UsageError{Message: "GitHub API request failed"}
			}
			return jsonx.Value{}, UsageError{Message: "request failed: " + rt.Trim(failure.Output.Stderr)}
		case sys.IoError:
			return jsonx.Value{}, UsageError{Message: "request failed: " + gateMapError(failure.Kind)}
		default:
			panic("unreachable")
		}
	}
	if req.Gh {
		if len(result.Stdout) > 4194304 {
			return jsonx.Value{}, UsageError{Message: "response body too large"}
		}
		v, err := jsonx.Parse(result.Stdout)
		if err != nil {
			return jsonx.Value{}, UsageError{Message: "invalid GitHub JSON response"}
		}
		return v, nil
	}
	if len(result.Stdout) < 3 {
		return jsonx.Value{}, UsageError{Message: "request failed: " + rt.Trim(result.Stderr)}
	}
	pos := len(result.Stdout) - 3
	status := result.Stdout[pos:len(result.Stdout)]
	if status != "200" {
		return jsonx.Value{}, UsageError{Message: "github status " + status}
	}
	if pos > 4194304 {
		return jsonx.Value{}, UsageError{Message: "response body too large"}
	}
	v2, err := jsonx.Parse(result.Stdout[:pos])
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid GitHub JSON response"}
	}
	return v2, nil
}

func repoGetJSON(h *Host, base, path string) (jsonx.Value, error) {
	v, err := repoGetPrepare(h, base, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := repoGetExecute(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func trendingReferences(h *Host) (string, error) {
	v, err := packageAsset(h, "native/data/repo-references.json")
	if err != nil {
		failure := err.(DbError)
		return "", UsageError{Message: failure.Message}
	}
	return v, nil
}

func trendingDir(h *Host) string {
	found := installGitRoot(h)
	if found == nil {
		found = new(wsReal(h, "."))
	}
	root := *found
	published := nativeJoin(root, "trending")
	if fileExists(h, nativeJoin(published, "catalog.json")) {
		return published
	}
	scratch, err := scratchDir(h, root)
	if err != nil {
		scratch = nativeJoin(root, ".scratch")
	}
	return nativeJoin(scratch, "trending")
}
