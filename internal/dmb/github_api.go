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

// Both tools receive the request over stdin. No authorization values,
// one-use codes, or private key bytes enter the command line or logs.
func ghbPipe(h *Host, exe string, args []string, payload string, limit, timeoutMs int, label string) ([]byte, error) {
	lower := rt.AsciiLower(exe)
	if strings.HasSuffix(lower, ".cmd") || strings.HasSuffix(lower, ".bat") {
		return nil, UsageError{Message: "native executable required"}
	}
	cmd := sys.NewCommand(exe)
	cmd.Args = slices.Clone(args)
	opts := sys.SpawnOptions{Stdin: sys.StdinPipe, Stdout: sys.Capture, Stderr: sys.Discard, OwnGroup: true, ResetSigpipe: true}
	child, err := h.Process.Spawn(cmd, opts)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: "cannot start " + exe + ": " + gateMapError(failure.Kind)}
	}
	if err := child.WriteAll([]byte(payload)); err != nil {
		switch err.(type) {
		default:
			child.Abort()
			return nil, UsageError{Message: "failed writing request to " + exe}
		}
	}
	child.CloseStdin()
	data, err := boundedStdout(h, child, limit, h.Clock.Now()+timeoutMs*1000000, label)
	if err != nil {
		failure := err.(UsageError)
		child.Abort()
		return nil, UsageError{Message: failure.Message}
	}
	status, err := child.CloseExit()
	if err != nil {
		return nil, UsageError{Message: "cannot determine exit status of " + exe}
	}
	if status != sys.ExitCode(0) {
		return nil, UsageError{Message: exe + " failed"}
	}
	return data, nil
}

func ghbB64(data []byte) string {
	return rt.Replace(rt.Replace(rt.Base64Encode(data, rt.Base64StandardNoPad), "+", "-"), "/", "_")
}

func ghbJwt(h *Host, cfg jsonx.Value) (string, error) {
	now := h.Clock.Wall().Ns / 1000000000
	header := ghbB64([]byte(`{"alg":"RS256","typ":"JWT"}`))
	issuer := jsonx.Encode(boardDisplay(cfg, "client_id", ""))
	payload := ghbB64([]byte("{\"exp\":" + strconv.FormatInt(now+540, 10) + ",\"iat\":" + strconv.FormatInt(now-60, 10) + ",\"iss\":" + issuer + "}"))
	input := header + "." + payload
	found := ghbOpenssl(h)
	if found == nil {
		return "", UsageError{Message: "OpenSSL is required for GitHub App signing"}
	}
	openssl := *found
	signature, err := ghbPipe(h, openssl, []string{"dgst", "-sha256", "-sign", boardDisplay(cfg, "private_key_path", "")}, input, 8388608, 35000, "GitHub App")
	if err != nil {
		return "", err
	}
	return input + "." + ghbB64(signature), nil
}

func ghbPrivateWrite(h *Host, path, text string) error {
	parent, err := rt.ParentPathIn(rt.HostFlavor(), path)
	if err != nil {
		return UsageError{Message: "missing config directory"}
	}
	if err := f2pMkdir(h, parent); err != nil {
		return err
	}
	if err := boardReplace(h, path, text, 384); err != nil {
		failure := err.(sys.IoError)
		return UsageError{Message: "failed writing " + path + ": " + gateMapError(failure.Kind)}
	}
	return nil
}

func ghbRateLimit(h *Host, fields []string, detail string) string {
	now := h.Clock.Wall().Ns / 1000000000
	retry := now + 1
	var reasons []string
	if fields[2] == "0" {
		reset, err := rt.ParseInt(fields[1], int64(math.MaxInt64))
		if err != nil {
			reset = now + 60
		}
		if reset > retry {
			retry = reset
		}
		reasons = append(reasons, "GitHub primary rate limit exhausted")
	}
	retrySeconds := rt.Try(rt.ParseCount(fields[0])).Option()
	if retrySeconds != nil {
		if *retrySeconds < 9000000000 && now+int64(*retrySeconds) > retry {
			retry = now + int64(*retrySeconds)
		}
		reasons = append(reasons, "GitHub Retry-After")
	}
	if len(reasons) == 0 {
		retry = now + 60
		var v string
		if detail == "" {
			v = "GitHub rate limit"
		} else {
			v = "GitHub secondary rate limit"
		}
		reasons = append(reasons, v)
	}
	var date string
	if retry > 9223372036 {
		date = strconv.FormatInt(retry, 10)
	} else {
		date = rt.FormatTime(rt.Timestamp{Ns: retry * 1000000000})
	}
	return strings.Join(reasons, "; ") + "; discovery paused until " + date
}

func ghbReply(h *Host, raw string) (jsonx.Value, error) {
	end := len(raw)
	var fields []string
	for range 4 {
		index, ok := rt.FindLast(raw[:end], "\n")
		if !ok {
			return jsonx.Value{}, UsageError{Message: "missing GitHub response status"}
		}
		fields = append(fields, rt.Trim(raw[index+1:end]))
		end = index
	}
	body := raw[:end]
	code, err := rt.ParseCount(fields[3])
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid GitHub response status"}
	}
	if code == 403 || code == 429 {
		low := rt.AsciiLower(body)
		if fields[2] == "0" || !(fields[0] == "") || strings.Contains(low, "rate limit") || strings.Contains(low, "abuse") {
			return jsonx.Value{}, UsageError{Message: ghbRateLimit(h, fields, body)}
		}
	}
	if code < 200 || code >= 300 {
		return jsonx.Value{}, UsageError{Message: "GitHub API returned HTTP " + strconv.Itoa(code)}
	}
	if rt.Trim(body) == "" {
		return jsonx.Value{}, nil
	}
	v, err := jsonx.Parse(body)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid GitHub API JSON"}
	}
	return v, nil
}

func ghbRequest(h *Host, path, token string, bearer, post bool) (jsonx.Value, error) {
	if !strings.HasPrefix(path, "/") || strings.Contains(path, "..") {
		return jsonx.Value{}, UsageError{Message: "invalid GitHub API path"}
	}
	for _, text := range []string{path, token} {
		for c := range rt.Chars(text) {
			if c < 33 || c > 126 || c == 34 || c == 92 {
				return jsonx.Value{}, UsageError{Message: "invalid GitHub request"}
			}
		}
	}
	found := doctorTool(h, "curl")
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "curl is required for the GitHub API"}
	}
	curl := *found
	payload := "url = \"https://api.github.com" + path + "\"\n"
	args := []string{"-q", "--silent", "--globoff", "--proto", "=https", "--max-time", "30", "--max-filesize", "8388608", "--header", "Accept: application/vnd.github+json", "--header", "X-GitHub-Api-Version: 2022-11-28", "--user-agent", "deepmodebot-dmb-tools/" + dmbVersion, "--config", "-", "--write-out", `
%{http_code}
%header{x-ratelimit-remaining}
%header{x-ratelimit-reset}
%header{retry-after}`}
	if !(token == "") {
		var prefixValue string
		if bearer {
			prefixValue = "Bearer"
		} else {
			prefixValue = "token"
		}
		payload += ("header = \"Authorization: " + prefixValue + " " + token + "\"\n")
	}
	if post {
		args = append(args, "--request")
		args = append(args, "POST")
		if !(token == "") {
			args = append(args, "--header")
			args = append(args, "Content-Type: application/json")
			args = append(args, "--data")
			args = append(args, "{}")
		}
	}
	bytesValue, err := ghbPipe(h, curl, args, payload, 8388608, 35000, "GitHub App")
	if err != nil {
		return jsonx.Value{}, err
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "invalid GitHub response encoding"}
	}
	v2, err := ghbReply(h, v)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func ghbConvert(h *Host, code string) (jsonx.Value, error) {
	if !(findRule(compileRule("^[a-zA-Z0-9_-]+$"), code, 0) != nil) || len(code) > 128 {
		return jsonx.Value{}, UsageError{Message: "invalid or missing code"}
	}
	v, err := ghbRequest(h, "/app-manifests/"+code+"/conversions", "", true, true)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
