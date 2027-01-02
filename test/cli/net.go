package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

type NetSession struct {
	Exe     string
	Repo    string
	Env     []string
	Records []Ran
	JSON    []bool
}

func invokeNet(h *Host, session *NetSession, args []string, status byte, standalone bool) (string, error) {
	env := slices.Clone(session.Env)
	var v string
	if standalone {
		v = "DMB_INVOKED_AS=dmb-net"
	} else {
		v = "DMB_INVOKED_AS=dmb"
	}
	env = append(env, v)
	result, err := isolatedRun(h, session.Exe, args, session.Repo, env, 30000000000)
	if err != nil {
		return "", err
	}
	if err := require(result.Status == status, "net "+jsonx.Encode(args)+" returned "+strconv.Itoa(int(result.Status))+": "+result.Err+" "+result.Out); err != nil {
		return "", err
	}
	text := result.Out
	session.JSON = append(session.JSON, slices.Contains(args, "--json") && !(text == ""))
	session.Records = append(session.Records, result)
	return text, nil
}

func netGuard(h *Host, session *NetSession) error {
	version, err := invokeNet(h, session, []string{"--version"}, 0, true)
	if err != nil {
		return err
	}
	if err := require(strings.HasPrefix(version, "dmb-net ") && len(version) > 8 && rt.IsASCIIDigit(version[8]), "wrong standalone version"); err != nil {
		return err
	}
	if _, err := invokeNet(h, session, []string{"net", "guard", "--help"}, 0, false); err != nil {
		return err
	}
	clean, err := invokeNet(h, session, []string{"guard", "--text", "Sample abstract", "--json"}, 0, true)
	if err != nil {
		return err
	}
	v, err := parse(clean)
	if err != nil {
		return err
	}
	v2, err := parse("[]")
	if err != nil {
		return err
	}
	if err := require(equivalent(v, v2), "unexpected guard finding"); err != nil {
		return err
	}
	marked := "Sample \x1b[31mred\x1b[0m text"
	report, err := invokeNet(h, session, []string{"research", "guard", "--text", marked, "--strict", "--json"}, 1, false)
	if err != nil {
		return err
	}
	v3, err := parse(report)
	if err != nil {
		return err
	}
	if !v3.IsList() {
		return Failure{Message: "expected guard findings"}
	}
	items := v3.Items()
	if err := require(len(items) > 0, "missing finding"); err != nil {
		return err
	}
	v4, err := field(items[0], "rules")
	if err != nil {
		return err
	}
	if !v4.IsList() {
		return Failure{Message: "missing guard rules"}
	}
	rules := v4.Items()
	found := false
	for i := range len(rules) {
		if rt.Equal(rules[i].AsString(), new("control-escape-sequence")) {
			found = true
		}
	}
	if err := require(found, "missing control escape sequence rule"); err != nil {
		return err
	}
	abstracts := join(session.Repo, "abstracts")
	if err := h.Fs.MakeDirAll(abstracts); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(abstracts, "clean.txt"), "Plain text"); err != nil {
		return err
	}
	if err := h.Fs.WriteText(join(abstracts, "color.txt"), marked); err != nil {
		return err
	}
	if err := h.Fs.Write(join(session.Repo, "binary"), []byte{0, 255, 0, 4}); err != nil {
		return err
	}
	v5, err := invokeNet(h, session, []string{"net", "guard", "abstracts", "--json"}, 0, false)
	if err != nil {
		return err
	}
	if _, err := parse(v5); err != nil {
		return err
	}
	if _, err := invokeNet(h, session, []string{"guard", "--path", "binary", "--strict"}, 1, true); err != nil {
		return err
	}
	invalid := [][]string{[]string{"net", "guard"}, []string{"net", "guard", "--text"}, []string{"net", "guard", "--unknown"}, []string{"net", "guard", "--text", "ok", "abstracts"}, []string{"net", "guard", "a", "b"}}
	for _, args := range invalid {
		if _, err := invokeNet(h, session, args, 1, false); err != nil {
			return err
		}
	}
	return nil
}

func netCache(h *Host, session *NetSession) error {
	if _, err := invokeNet(h, session, []string{"net", "cache-stats", "--help"}, 0, false); err != nil {
		return err
	}
	if _, err := invokeNet(h, session, []string{"cache-stats", "--invalid"}, 1, true); err != nil {
		return err
	}
	statsValue := []string{"research", "cache-stats", "--json"}
	v, err := invokeNet(h, session, statsValue, 0, false)
	if err != nil {
		return err
	}
	blank, err := parse(v)
	if err != nil {
		return err
	}
	path := join(join(session.Repo, "cache"), "research-cache.db")
	v2, err := field(blank, "path")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v2.AsString(), new(path)), "wrong research cache path"); err != nil {
		return err
	}
	if err := count(blank, "total_entries", 0); err != nil {
		return err
	}
	if err := seed(path, "INSERT INTO research_cache VALUES ('past','example','history','[]',0,1,3),('future','other','plans','[]',0,4102444800,4);"); err != nil {
		return err
	}
	v3, err := invokeNet(h, session, []string{"cache-stats", "--cache-dir", path, "--json"}, 0, true)
	if err != nil {
		return err
	}
	populated, err := parse(v3)
	if err != nil {
		return err
	}
	if err := count(populated, "expired_entries", 1); err != nil {
		return err
	}
	if err := count(populated, "total_hits", 7); err != nil {
		return err
	}
	if _, err := invokeNet(h, session, []string{"net", "cache-stats", "--prune"}, 0, false); err != nil {
		return err
	}
	v4, err := invokeNet(h, session, statsValue, 0, false)
	if err != nil {
		return err
	}
	active, err := parse(v4)
	if err != nil {
		return err
	}
	v5, err := field(active, "by_source")
	if err != nil {
		return err
	}
	v6, err := parse("{\"other\":1}")
	if err != nil {
		return err
	}
	if err := require(equivalent(v5, v6), "wrong cache sources after pruning"); err != nil {
		return err
	}
	if err := count(active, "total_hits", 4); err != nil {
		return err
	}
	v7, err := invokeNet(h, session, []string{"net", "cache-stats", "--clear", "--json"}, 0, false)
	if err != nil {
		return err
	}
	cleared, err := parse(v7)
	if err != nil {
		return err
	}
	if err := require(equivalent(blank, cleared), "cache did not return to its initial state"); err != nil {
		return err
	}
	return nil
}

func net(h *Host, pair Pair, base string) error {
	bin, err := fixture(h, base, "bin")
	if err != nil {
		return err
	}
	for _, label := range []string{"guard", "cache"} {
		home, err := fixture(h, base, label)
		if err != nil {
			return err
		}
		repo, err := fixture(h, home, "repo")
		if err != nil {
			return err
		}
		if err := git(h, repo, []string{"init", "-q"}); err != nil {
			return err
		}
		env := isolatedEnv(h, base, home, bin)
		env = append(env, "DMB_RESEARCH_CACHE_DIR="+join(repo, "cache"))
		var expected []Ran
		// Each executable must run the entire sequence before the other can mutate the database.
		for _, exe := range []string{pair.Reference, pair.Candidate} {
			session := NetSession{Exe: exe, Repo: repo, Env: slices.Clone(env), Records: []Ran{}, JSON: []bool{}}
			if label == "guard" {
				if err := netGuard(h, &session); err != nil {
					return err
				}
			} else if err := netCache(h, &session); err != nil {
				return err
			}
			if exe == pair.Reference {
				expected = session.Records
				continue
			}
			if err := require(len(expected) == len(session.Records), "net "+label+" response count"); err != nil {
				return err
			}
			for i := range len(expected) {
				a := session.Records[i]
				b := expected[i]
				if session.JSON[i] {
					ok := a.Status == b.Status && a.Err == b.Err
					if ok {
						v, err := parse(a.Out)
						if err != nil {
							return err
						}
						v2, err := parse(b.Out)
						if err != nil {
							return err
						}
						ok = equivalent(v, v2)
					}
					if err := require(ok, "net "+label+" JSON mismatch at "+strconv.Itoa(i)); err != nil {
						return err
					}
				} else if err := same("net "+label+" "+strconv.Itoa(i), a, b); err != nil {
					return err
				}
			}
		}
		if err := h.Stdio.Write([]byte("ok: net " + label + "\n")); err != nil {
			return err
		}
	}
	return nil
}
