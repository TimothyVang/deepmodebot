package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ghbInstallations(h *Host, cfg jsonx.Value) ([]jsonx.Value, error) {
	jwt, err := ghbJwt(h, cfg)
	if err != nil {
		return nil, err
	}
	var rows []jsonx.Value
	page := 1
	for {
		data, err := ghbRequest(h, "/app/installations?per_page=100&page="+strconv.Itoa(page), jwt, true, false)
		if err != nil {
			return nil, err
		}
		entries, err := rvArray(data, "installations")
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			rows = append(rows, entry)
		}
		if len(entries) < 100 {
			break
		}
		page++
	}
	return rows, nil
}

func ghbToken(h *Host, brand, cfg jsonx.Value, id int) (string, error) {
	file := nativeJoin(ghbConfigDir(h, brand), "token-cache.json")
	cache, err := wfLoad(h, file)
	if err != nil {
		cache = cockpitObject([]rt.Tuple2[string, jsonx.Value]{})
	}
	hit, _ := cache.Get(strconv.Itoa(id))
	v, _ := hit.Get("expires")
	expiry := rt.Or(v.AsFloat(), 0.0)
	if expiry > boardNow(h)+600.0 {
		v2, _ := hit.Get("token")
		if found := v2.AsString(); found != nil {
			return *found, nil
		}
	}
	v4 := "/app/installations/" + strconv.Itoa(id) + "/access_tokens"
	v3, err := ghbJwt(h, cfg)
	if err != nil {
		return "", err
	}
	data, err := ghbRequest(h, v4, v3, true, true)
	if err != nil {
		return "", err
	}
	v5, _ := data.Get("token")
	found := v5.AsString()
	if found == nil {
		return "", UsageError{Message: "missing token in access_tokens response"}
	}
	token := *found
	v6, _ := data.Get("expires_at")
	found2 := v6.AsString()
	if found2 == nil {
		return "", UsageError{Message: "missing expires_at in access_tokens response"}
	}
	raw := *found2
	timeValue, err := rt.ParseTime(raw)
	if err != nil {
		return "", UsageError{Message: "invalid ISO-8601 timestamp " + simDebug(raw)}
	}
	seconds := timeValue.Ns / 1000000000
	v8 := rt.Tuple2[string, jsonx.Value]{A: "token", B: cockpitStr(token)}
	v7, err := jsonx.Parse(strconv.FormatInt(seconds, 10) + ".0")
	if err != nil {
		v7 = jsonx.Value{}
	}
	record := cockpitObject([]rt.Tuple2[string, jsonx.Value]{v8, rt.Tuple2[string, jsonx.Value]{A: "expires", B: v7}})
	if err := ghbPrivateWrite(h, file, orderedJSON(tourPut(cache, strconv.Itoa(id), record))); err != nil {
		return "", err
	}
	return token, nil
}

func ghbRepos(h *Host, token string) ([]string, error) {
	var names []string
	page := 1
	for {
		data, err := ghbRequest(h, "/installation/repositories?per_page=100&page="+strconv.Itoa(page), token, false, false)
		if err != nil {
			return nil, err
		}
		repos := rulesRows(data, "repositories")
		previous := len(names)
		for _, repo := range repos {
			name := boardDisplay(repo, "full_name", "")
			if ghbValidRepo(name) {
				names = append(names, name)
			}
		}
		if len(names) == previous || len(names) >= cqAckNumber(data, "total_count") {
			break
		}
		page++
	}
	return names, nil
}

func ghbDiscover(h *Host, brand jsonx.Value) []string {
	cfg, err := ghbLoadConfig(h, brand)
	if err != nil {
		return []string{}
	}
	installations, err := ghbInstallations(h, cfg)
	if err != nil {
		return []string{}
	}
	var repos []string
	for _, entry := range installations {
		v, _ := entry.Get("id")
		found := v.AsInt()
		if found == nil {
			continue
		}
		id := *found
		token, err := ghbToken(h, brand, cfg, id)
		if err != nil {
			continue
		}
		names, err := ghbRepos(h, token)
		if err != nil {
			continue
		}
		for _, name := range names {
			repos = append(repos, name)
		}
	}
	return repos
}

func ghbIdentity(h *Host, brand, cfg jsonx.Value, repo string) (string, error) {
	if !(repo == "") {
		v, err := ghbJwt(h, cfg)
		if err != nil {
			return "", err
		}
		data, err := ghbRequest(h, "/repos/"+repo+"/installation", v, true, false)
		if err != nil {
			return "", err
		}
		v2, _ := data.Get("id")
		found := v2.AsInt()
		if found == nil {
			return "", UsageError{Message: "missing installation id for " + repo}
		}
		id := *found
		v3, err := ghbToken(h, brand, cfg, id)
		if err != nil {
			return "", err
		}
		return v3, nil
	}
	var rows []jsonx.Value
	v, err := ghbInstallations(h, cfg)
	if err != nil {
		return "", err
	}
	for _, entry := range v {
		v2, _ := entry.Get("id")
		v5 := rt.Tuple2[string, jsonx.Value]{A: "id", B: v2}
		v3, _ := entry.Get("account")
		v4, _ := v3.Get("login")
		v7 := rt.Tuple2[string, jsonx.Value]{A: "account", B: v4}
		v6, _ := entry.Get("repository_selection")
		rows = append(rows, cockpitObject([]rt.Tuple2[string, jsonx.Value]{v5, v7, rt.Tuple2[string, jsonx.Value]{A: "selection", B: v6}}))
	}
	v2, _ := cfg.Get("slug")
	return prettyJSON(orderedJSON(cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "slug", B: v2}, rt.Tuple2[string, jsonx.Value]{A: "bot", B: cockpitStr(ghbLogin(cfg))}, rt.Tuple2[string, jsonx.Value]{A: "installations", B: tourRows(rows)}}))), nil
}

func ghbAuth(h *Host, brand jsonx.Value, cmd string, rest []string) (byte, error) {
	repo := ""
	if cmd == "token" {
		i := 0
		for i+1 < len(rest) {
			if rest[i] == "--repo" {
				repo = rest[i+1]
				i += 2
			} else {
				i++
			}
		}
		if repo == "" {
			h.Stdio.Eprintln("ghapp token: --repo OWNER/REPO is required")
			return 2, nil
		}
		if !ghbValidRepo(repo) {
			h.Stdio.Eprintln("ghapp token: " + ghbInvalidRepo(repo))
			return 2, nil
		}
	}
	cfg, err := ghbLoadConfig(h, brand)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("ghapp: " + failure.Message)
		return 1, nil
	}
	output, err := ghbIdentity(h, brand, cfg, repo)
	if err != nil {
		failure := err.(UsageError)
		h.Stdio.Eprintln("ghapp " + cmd + ": " + failure.Message)
		return 1, nil
	}
	if err := h.Stdio.Write([]byte(output + "\n")); err != nil {
		return 0, err
	}
	return 0, nil
}
