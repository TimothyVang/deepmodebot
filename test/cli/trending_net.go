package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

const topic string = "topic:notes stars:>100"

const busy string = "topic:busy stars:>100"

const org string = "org:acme stars:>10 archived:false"

const missing string = "org:missing stars:>10 archived:false"

func queryText(text string) (string, error) {
	bytesValue := []byte(nil)
	i := 0
	for i < len(text) {
		if text[i] == 37 {
			if err := require(i+2 < len(text), "partial URL escape"); err != nil {
				return "", err
			}
			found := rt.HexNibble(text[i+1])
			if found == nil {
				return "", Failure{Message: "bad URL escape"}
			}
			hi := *found
			found2 := rt.HexNibble(text[i+2])
			if found2 == nil {
				return "", Failure{Message: "bad URL escape"}
			}
			lo := *found2
			bytesValue = append(bytesValue, hi*16+lo)
			i += 3
		} else {
			var v byte
			if text[i] == 43 {
				v = 32
			} else {
				v = text[i]
			}
			bytesValue = append(bytesValue, v)
			i++
		}
	}
	v, err := rt.Text(bytesValue)
	if err != nil {
		return "", Failure{Message: "invalid query text"}
	}
	return v, nil
}

func trendingQuery(req LocalRequest, limit string) (string, error) {
	if err := require(req.Method == "GET" && localHeader(req, "authorization") == nil, "expected anonymous GET"); err != nil {
		return "", err
	}
	path := rt.SplitN(req.Target, "?", 2)
	if err := require(len(path) == 2 && path[0] == "/fixture/search/repositories", "wrong repository search path"); err != nil {
		return "", err
	}
	var params []string
	query := ""
	for _, raw := range rt.Split(path[1], "&") {
		param, err := queryText(raw)
		if err != nil {
			return "", err
		}
		if strings.HasPrefix(param, "q=") {
			query = param[2:]
		} else {
			params = append(params, param)
		}
	}
	if err := require(!(query == "") && len(params) == 3 && slices.Contains(params, "sort=stars") && slices.Contains(params, "order=desc") && slices.Contains(params, "per_page="+limit), "wrong search parameters "+req.Target); err != nil {
		return "", err
	}
	return query, nil
}

func trendingReply(req LocalRequest, renamed bool) (string, string, error) {
	var v string
	if strings.Contains(req.Target, "per_page=3") {
		v = "3"
	} else {
		v = "5"
	}
	q, err := trendingQuery(req, v)
	if err != nil {
		return "", "", err
	}
	if q == busy {
		return "429 Too Many Requests", "{}", nil
	}
	if q == missing {
		return "404 Not Found", "{}", nil
	}
	if q == org {
		return "200 OK", `{"items":[{"full_name":"acme/docs","html_url":"https://github.com/acme/docs","stargazers_count":400,"language":"Go","description":"Guide"}]}`, nil
	}
	if err := require(q == topic, "unexpected query "+q); err != nil {
		return "", "", err
	}
	var name string
	if renamed {
		name = "renamed"
	} else {
		name = "editor"
	}
	var stars string
	if renamed {
		stars = "501"
	} else {
		stars = "400"
	}
	var pushed string
	if renamed {
		pushed = "2026-09-12T00:00:00Z"
	} else {
		pushed = "2026-07-01T01:01:01Z"
	}
	desc := strings.Repeat("\\u00e9", 70)
	first := `{"id":987654321,"full_name":"local/` + name + `","stargazers_count":` + stars + `,"language":"Rust","description":"  Markdown | notes ` + desc + `","created_at":"2023-01-02T03:04:05Z","pushed_at":"` + pushed + "\"}"
	blank := `{"full_name":"local/blank","description":null,"language":null,"html_url":null,"created_at":null,"pushed_at":null}`
	duplicate := rt.Replace(first, "count\":"+stars, "count\":999")
	return "200 OK", "{\"items\":[" + first + "," + blank + "," + duplicate + "]}", nil
}

func trendingRun(h *Host, listener *sys.File, pair Pair, ops OpsPair, args, queries []string, limit string, status byte, renamed bool) (jsonx.Value, error) {
	v, err := h.Net.LocalPort(listener)
	if err != nil {
		return jsonx.Value{}, err
	}
	url := "http://127.0.0.1:" + strconv.Itoa(int(v)) + "/fixture/"
	argv := extended(args, []string{"--api-base", url})
	var results []Ran
	expected := slices.Clone(queries)
	rt.Sort(expected)
	for _, exe := range []string{pair.Reference, pair.Candidate} {
		server := LocalServer{API: "trending", Second: renamed}
		var r Ran
		if exe == pair.Reference {
			v2, err := localRun(h, listener, &server, ops.Reference, exe, argv, 30000000000)
			if err != nil {
				return jsonx.Value{}, err
			}
			r = v2
		} else {
			v2, err := localRun(h, listener, &server, ops.Candidate, exe, argv, 30000000000)
			if err != nil {
				return jsonx.Value{}, err
			}
			r = v2
		}
		if err := require(r.Status == status, "unexpected status "+strconv.Itoa(int(r.Status))+" for "+jsonx.Encode(argv)+": "+r.Err); err != nil {
			return jsonx.Value{}, err
		}
		var actual []string
		for _, req := range server.Requests {
			v3, err := trendingQuery(req, limit)
			if err != nil {
				return jsonx.Value{}, err
			}
			actual = append(actual, v3)
		}
		rt.Sort(actual)
		if err := require(rt.Equal(actual, expected), "wrong GitHub queries: "+jsonx.Encode(actual)); err != nil {
			return jsonx.Value{}, err
		}
		results = append(results, r)
	}
	if status == 0 && slices.Contains(args, "--json") {
		if err := require(results[0].Err == results[1].Err, "different search diagnostics"); err != nil {
			return jsonx.Value{}, err
		}
		actual, err := parse(results[1].Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		v2, err := parse(results[0].Out)
		if err != nil {
			return jsonx.Value{}, err
		}
		if err := compareEngineOutput(actual, v2, "blood"); err != nil {
			return jsonx.Value{}, err
		}
		return actual, nil
	}
	if err := same("trending", results[1], results[0]); err != nil {
		return jsonx.Value{}, err
	}
	v3, err := parse(jsonx.Encode(results[1].Out))
	if err != nil {
		return jsonx.Value{}, err
	}
	return v3, nil
}

func trendingSuite(h *Host, pair Pair, base string) error {
	listener, err := localListener(h)
	if err != nil {
		return err
	}
	defer func() {
		h.Net.CloseQuiet(listener)
	}()
	for _, label := range []string{"search", "update"} {
		root, err := fixture(h, base, label)
		if err != nil {
			return err
		}
		v, err := fixture(h, root, "candidate")
		if err != nil {
			return err
		}
		v2, err := gitFixture(h, v)
		if err != nil {
			return err
		}
		v3, err := fixture(h, root, "reference")
		if err != nil {
			return err
		}
		v4, err := gitFixture(h, v3)
		if err != nil {
			return err
		}
		ops := OpsPair{Candidate: v2, Reference: v4}
		ops.Candidate.Env = append(ops.Candidate.Env, "DMB_ALLOW_LOCAL_API_BASE=1")
		ops.Reference.Env = append(ops.Reference.Env, "DMB_ALLOW_LOCAL_API_BASE=1")
		if label == "search" {
			result, err := trendingRun(h, listener, pair, ops, []string{"net", "trending", "--topics", "notes, busy", "--orgs", "orgs/acme,missing", "--limit", "3", "--json"}, []string{topic, busy, org, missing}, "3", 0, false)
			if err != nil {
				return err
			}
			if err := count(result, "count", 3); err != nil {
				return err
			}
			v5, err := field(result, "repos")
			if err != nil {
				return err
			}
			repos, err := arrayOf(v5)
			if err != nil {
				return err
			}
			names := []string{"acme/docs", "local/editor", "local/blank"}
			if err := require(len(repos) == len(names), "wrong search result count"); err != nil {
				return err
			}
			for i := range len(names) {
				v6, err := field(repos[i], "full_name")
				if err != nil {
					return err
				}
				if err := require(rt.Equal(v6.AsString(), new(names[i])), "wrong result order"); err != nil {
					return err
				}
			}
			v6, err := field(repos[2], "language")
			if err != nil {
				return err
			}
			if err := require(rt.Equal(v6.AsString(), new("")), "missing language not normalized"); err != nil {
				return err
			}
			v7, err := field(result, "errors")
			if err != nil {
				return err
			}
			v8, err := parse(`["github status 404 for org missing","github status 429 for topic busy"]`)
			if err != nil {
				return err
			}
			if err := require(rt.Equal(v7, v8), "unexpected search errors"); err != nil {
				return err
			}
			if _, err := trendingRun(h, listener, pair, ops, []string{"net", "trending", "--topics", "notes"}, []string{topic}, "5", 0, false); err != nil {
				return err
			}
			if _, err := trendingRun(h, listener, pair, ops, []string{"net", "trending", "--orgs", "https://github.com/orgs/acme/repositories", "--json"}, []string{org}, "5", 0, false); err != nil {
				return err
			}
			if _, err := trendingRun(h, listener, pair, ops, []string{"net", "trending", "--limit", "0"}, []string{}, "5", 1, false); err != nil {
				return err
			}
			if _, err := trendingRun(h, listener, pair, ops, []string{"net", "trending", "--unknown"}, []string{}, "5", 1, false); err != nil {
				return err
			}
		} else {
			for _, renamed := range []bool{false, true} {
				if _, err := trendingRun(h, listener, pair, ops, []string{"trending", "update", "--out", "out", "--topics", "notes,busy", "--orgs", "acme", "--limit", "3"}, []string{topic, busy, org}, "3", 0, renamed); err != nil {
					return err
				}
				v5, err := dualArtifact(h, ops, "out/catalog.json")
				if err != nil {
					return err
				}
				catalog, err := parse(v5)
				if err != nil {
					return err
				}
				if _, err := dualArtifact(h, ops, "out/README.md"); err != nil {
					return err
				}
				repos, err := field(catalog, "repos")
				if err != nil {
					return err
				}
				if !renamed {
					v6, err := field(catalog, "sources")
					if err != nil {
						return err
					}
					v7, err := field(v6, "dmb-net")
					if err != nil {
						return err
					}
					if err := require(rt.Equal(v7.AsString(), new("3 repos (1 errors)")), "wrong source summary"); err != nil {
						return err
					}
					v8, err := field(repos, "local/editor")
					if err != nil {
						return err
					}
					if err := count(v8, "stars", 400); err != nil {
						return err
					}
				} else {
					v6, v7 := repos.Get("local/editor")
					if err := require(rt.TryOK(v6, v7, rt.NotFound{}).Err != nil, "stale catalog entry"); err != nil {
						return err
					}
					entry, err := field(repos, "local/renamed")
					if err != nil {
						return err
					}
					if err := count(entry, "stars_first_seen", 400); err != nil {
						return err
					}
					if err := count(entry, "stars", 501); err != nil {
						return err
					}
					v8, err := field(entry, "pushed")
					if err != nil {
						return err
					}
					if err := require(rt.Equal(v8.AsString(), new("2026-09-12")), "wrong push date"); err != nil {
						return err
					}
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: trending loopback " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
