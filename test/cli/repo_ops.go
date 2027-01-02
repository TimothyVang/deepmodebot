package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type OpsPair struct {
	Candidate GitFixture
	Reference GitFixture
}

func writeJSON(h *Host, repo string, path, value string) error {
	full := join(repo, path)
	parent, err := rt.ParentPathIn(rt.HostFlavor(), full)
	if err != nil {
		return Failure{Message: "missing parent path"}
	}
	if err := h.Fs.MakeDirAll(parent); err != nil {
		return err
	}
	if err := h.Fs.WriteText(full, value); err != nil {
		return err
	}
	return nil
}

func seedOps(h *Host, repo string) error {
	if err := writeJSON(h, repo, "pr-list.json", "[{\"number\":42,\"title\":\"Index | heading\",\"author\":{\"login\":\"amy\"},\"files\":[{\"path\":\"src/a.rs\"},{\"path\":\"docs/notes.md\"}]},{\"number\":43,\"title\":\"Notes\\nlayout\",\"author\":{\"login\":\"lee\"},\"files\":[{\"path\":\"src/a.rs\"},{\"path\":\"tests/a.rs\"}]},{\"number\":44,\"title\":\"Theme\",\"author\":{\"login\":\"kim\"},\"files\":[{\"path\":\"css/site.css\"}]}]\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "issues.json", "[{\"number\":3,\"title\":\"Under review\",\"html_url\":\"https://github.com/acme/notes/issues/3\",\"labels\":[{\"name\":\"help wanted\"},{\"name\":\"docs\"},{\"name\":\"docs\"}]},{\"number\":2,\"title\":\"Improve | docs\",\"html_url\":\"https://github.com/acme/notes/issues/2\",\"labels\":[{\"name\":\"help wanted\"},{\"name\":\"docs\"},{\"name\":\"docs\"}],\"comments\":6,\"assignees\":[{\"login\":\"sam\"},{\"login\":\"lee\"}]}]\n[{\"number\":1,\"title\":\"Open task\",\"html_url\":\"https://github.com/acme/notes/issues/1\",\"labels\":[{\"name\":\"help wanted\"},{\"name\":\"docs\"},{\"name\":\"docs\"}]},{\"number\":98,\"title\":\"Skip pull\",\"pull_request\":{}}]"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "claims.json", "[{\"id\":1,\"user\":{\"login\":\"ALICE\"},\"created_at\":\"2026-01-01T00:00:00Z\",\"body\":\"<!-- deepmodebot:claim -->\\r\\nPlan: Update notes\\r\\nFiles: old.txt\\r\\nExpires: 2099-11-01\"},{\"id\":2,\"user\":{\"login\":\"alice\"},\"created_at\":\"2026-01-01T00:00:00Z\",\"body\":\"<!-- deepmodebot:claim -->\\r\\nPlan: Update notes\\r\\nFiles: ./src/a.rs, docs/, docs/\\r\\nExpires: 2099-11-01\"},{\"id\":3,\"user\":{\"login\":\"sam\"},\"created_at\":\"2026-01-01T00:00:00Z\",\"body\":\"<!-- deepmodebot:claim -->\\r\\nPlan: Update notes\\r\\nFiles: old.txt\\r\\nExpires: 2020-06-01\"},{\"id\":4,\"user\":{\"login\":\"bill\"},\"created_at\":\"2026-01-01T00:00:00Z\",\"body\":\"<!-- deepmodebot:claim -->\\r\\nPlan: Update notes\\r\\nFiles: later.txt\\r\\nExpires: 2099-11-01\"},{\"id\":5,\"user\":{\"login\":\"Bill\"},\"created_at\":\"2026-01-02T00:00:00Z\",\"body\":\"<!-- deepmodebot:unclaim -->\"},{\"id\":6,\"user\":{\"login\":\"bob\"},\"created_at\":\"2026-01-01T00:00:00Z\",\"body\":\"<!-- deepmodebot:claim -->\\r\\nPlan: Update notes\\r\\nFiles: unknown\\r\\nExpires: 2026-02-30\"}]\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "pulls.json", "[{\"number\":42,\"html_url\":\"https://github.com/acme/notes/pull/42\",\"user\":{\"login\":\"amy\"},\"body\":\"Closes #3\"}]\n"); err != nil {
		return err
	}
	if err := writeJSON(h, repo, "existing.json", "[{\"id\":102,\"body\":\"<!-- deepmodebot:overlap -->\\nOld note\"}]\n"); err != nil {
		return err
	}
	return nil
}

func setupOps(h *Host, base string, label, program string) (OpsPair, error) {
	var locals []GitFixture
	for _, side := range []string{"candidate", "reference"} {
		v, err := fixture(h, base, label+"-"+side)
		if err != nil {
			return OpsPair{}, err
		}
		local, err := gitFixture(h, v)
		if err != nil {
			return OpsPair{}, err
		}
		v2, err := gitOutput(h, local, []string{"remote"})
		if err != nil {
			return OpsPair{}, err
		}
		if err := require(v2 == "", "unexpected remote for repository operations"); err != nil {
			return OpsPair{}, err
		}
		gh := join(local.Repo, "gh"+sys.ExeSuffix)
		if err := stageWorker(h, program, gh); err != nil {
			return OpsPair{}, err
		}
		local.Env = isolatedEnv(h, base, local.Home, local.Repo)
		local.Env = append(local.Env, "DMB_REPO_OPS_FIXTURE=offline")
		v3, err := isolatedRun(h, gh, []string{"--fixture-probe"}, local.Repo, local.Env, 15000000000)
		if err != nil {
			return OpsPair{}, err
		}
		v4, err := success(v3)
		if err != nil {
			return OpsPair{}, err
		}
		if err := require(rt.Trim(v4) == "offline-repo-ops-v1", "wrong repo operations fixture"); err != nil {
			return OpsPair{}, err
		}
		if err := seedOps(h, local.Repo); err != nil {
			return OpsPair{}, err
		}
		locals = append(locals, local)
	}
	return OpsPair{Candidate: rt.Clone(locals[0]), Reference: rt.Clone(locals[1])}, nil
}

func compareEngineOutput(a, b jsonx.Value, candidateEngine string) error {
	for _, side := range []struct {
		name, engine string
		doc          jsonx.Value
	}{{"candidate", candidateEngine, a}, {"reference", "rust-tokio", b}} {
		value, err := field(side.doc, "engine")
		if err != nil {
			return err
		}
		if !rt.Equal(value.AsString(), &side.engine) {
			return Failure{Message: side.name + " engine: expected " + side.engine + ", got " + jsonx.Encode(value)}
		}
	}
	keys := a.Keys()
	other := b.Keys()
	if err := require(len(keys) == len(other), "different field counts"); err != nil {
		return err
	}
	for i := range len(keys) {
		k := keys[i]
		if k != "engine" {
			v3, err := field(a, k)
			if err != nil {
				return err
			}
			v4, err := field(b, k)
			if err != nil {
				return err
			}
			if err := require(equivalent(v3, v4), "different field "+k); err != nil {
				return err
			}
		}
	}
	return nil
}

func dualRun(h *Host, pair Pair, ops OpsPair, args []string, status byte) (Ran, error) {
	b, err := inputRun(h, ops.Reference, pair.Reference, args, "", 30000000000)
	if err != nil {
		return Ran{}, err
	}
	a, err := inputRun(h, ops.Candidate, pair.Candidate, args, "", 30000000000)
	if err != nil {
		return Ran{}, err
	}
	label := jsonx.Encode(args)
	if err := require(a.Status == status && b.Status == status, label+" expected "+strconv.Itoa(int(status))+", got "+strconv.Itoa(int(a.Status))+" and "+strconv.Itoa(int(b.Status))+": "+a.Err+" "+b.Err+" "+a.Out+" "+b.Out); err != nil {
		return Ran{}, err
	}
	if err := require(a.Err == b.Err, label+" stderr mismatch: "+a.Err+" vs "+b.Err); err != nil {
		return Ran{}, err
	}
	if slices.Contains(args, "--json") && !(rt.Trim(a.Out) == "") {
		actual, err := parse(a.Out)
		if err != nil {
			return Ran{}, err
		}
		expected, err := parse(b.Out)
		if err != nil {
			return Ran{}, err
		}
		if args[0] == "pr-overlap" && args[1] == "--json" {
			if err := compareEngineOutput(actual, expected, "go"); err != nil {
				return Ran{}, err
			}
		} else if err := require(equivalent(actual, expected), label+" JSON mismatch: "+a.Out+" vs "+b.Out); err != nil {
			return Ran{}, err
		}
	} else if err := same(label, a, b); err != nil {
		return Ran{}, err
	}
	return a, nil
}

func dualArtifact(h *Host, ops OpsPair, path string) (string, error) {
	a, err := h.Fs.ReadText(join(ops.Candidate.Repo, path))
	if err != nil {
		return "", Failure{Message: "missing candidate " + path}
	}
	b, err := h.Fs.ReadText(join(ops.Reference.Repo, path))
	if err != nil {
		return "", Failure{Message: "missing reference " + path}
	}
	if strings.HasSuffix(path, ".json") {
		v, err := parse(a)
		if err != nil {
			return "", err
		}
		v2, err := parse(b)
		if err != nil {
			return "", err
		}
		if err := require(equivalent(v, v2), "artifact mismatch: "+path); err != nil {
			return "", err
		}
	} else if err := require(a == b, "artifact mismatch: "+path); err != nil {
		return "", err
	}
	return a, nil
}

func overlapCase(h *Host, pair Pair, base, program string) error {
	ops, err := setupOps(h, base, "overlap", program)
	if err != nil {
		return err
	}
	v, err := dualRun(h, pair, ops, []string{"pr-overlap", "claims", "--repo", "acme/notes", "--json"}, 0)
	if err != nil {
		return err
	}
	claims, err := parse(v.Out)
	if err != nil {
		return err
	}
	claimRows, err := arrayOf(claims)
	if err != nil {
		return err
	}
	ok := len(claimRows) == 1
	if ok {
		v2, err := field(claimRows[0], "author")
		if err != nil {
			return err
		}
		ok = rt.Equal(v2.AsString(), new("alice"))
	}
	if err := require(ok, "wrong claim author"); err != nil {
		return err
	}
	v3, err := field(claimRows[0], "files")
	if err != nil {
		return err
	}
	v4, err := parse(`["src/a.rs","docs/"]`)
	if err != nil {
		return err
	}
	if err := require(equivalent(v3, v4), "wrong claim files"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"dev", "pr-overlap", "claims", "--repo", "acme/notes"}, 0); err != nil {
		return err
	}
	v5, err := dualRun(h, pair, ops, []string{"pr-overlap", "check", "--repo", "acme/notes", "--files", "./src//, docs\\notes.md", "--json"}, 3)
	if err != nil {
		return err
	}
	v6, err := parse(v5.Out)
	if err != nil {
		return err
	}
	hits, err := arrayOf(v6)
	if err != nil {
		return err
	}
	if err := require(len(hits) == 3, "wrong overlap hit count"); err != nil {
		return err
	}
	if err := count(hits[0], "number", 42); err != nil {
		return err
	}
	if err := count(hits[1], "number", 43); err != nil {
		return err
	}
	if err := count(hits[2], "number", 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "check", "--repo", "acme/notes", "--files", "src/a.rs", "--exclude-pr", "#42", "--exclude-issue", "2"}, 3); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "check", "--repo", "acme/notes", "--files", "docs/", "--exclude-pr", "42", "--exclude-issue", "#2", "--json"}, 0); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "check", "--repo", "acme/notes", "--files", "assets/"}, 0); err != nil {
		return err
	}
	v7, err := dualRun(h, pair, ops, []string{"pr-overlap", "--json"}, 0)
	if err != nil {
		return err
	}
	doc, err := parse(v7.Out)
	if err != nil {
		return err
	}
	v8, err := field(doc, "open_prs")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8.AsInt64(), new(int64(3))), "wrong overlap count"); err != nil {
		return err
	}
	v9, err := field(doc, "overlaps")
	if err != nil {
		return err
	}
	v10, err := arrayOf(v9)
	if err != nil {
		return err
	}
	if err := require(len(v10) == 1, "wrong pair count"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: repo operations overlap\n")); err != nil {
		return err
	}
	return nil
}

func commentCase(h *Host, pair Pair, base, program string) error {
	ops, err := setupOps(h, base, "comment", program)
	if err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "comment", "--repo", "acme/notes", "--pr", "44"}, 0); err != nil {
		return err
	}
	for _, repo := range []string{ops.Candidate.Repo, ops.Reference.Repo} {
		v, err := h.Fs.Exists(join(repo, "comment.txt"))
		if err != nil {
			return err
		}
		if err := require(!v, "unnecessary comment"); err != nil {
			return err
		}
	}
	for _, item := range []rt.Tuple2[string, string]{rt.Tuple2[string, string]{A: "43", B: "POST repos/acme/notes/issues/43/comments"}, rt.Tuple2[string, string]{A: "#42", B: "PATCH repos/acme/notes/issues/comments/102"}} {
		if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "comment", "--repo", "acme/notes", "--pr", item.A}, 0); err != nil {
			return err
		}
		data, err := dualArtifact(h, ops, "comment.txt")
		if err != nil {
			return err
		}
		end, ok := rt.Find(data, "\n")
		if !ok {
			return Failure{Message: "missing comment payload"}
		}
		if err := require(data[:end] == item.B, "wrong comment endpoint"); err != nil {
			return err
		}
		v, err := parse(data[end+1:])
		if err != nil {
			return err
		}
		v2, err := field(v, "body")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(rt.Or(v2.AsString(), ""), "deepmodebot:overlap"), "wrong comment body"); err != nil {
			return err
		}
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "comment", "--repo", "acme/notes", "--pr", "42", "--exclude-pr", "43", "--exclude-issue", "2"}, 0); err != nil {
		return err
	}
	v, err := dualArtifact(h, ops, "comment.txt")
	if err != nil {
		return err
	}
	if err := require(strings.Contains(v, "No overlap now"), "comment exclusion failed"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: repo operations comments\n")); err != nil {
		return err
	}
	return nil
}

func roadmapCase(h *Host, pair Pair, base, program string) error {
	ops, err := setupOps(h, base, "roadmap", program)
	if err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "acme/notes", "--out", "notes.md", "--today", "2026-11-15", "--check"}, 1); err != nil {
		return err
	}
	for _, repo := range []string{ops.Candidate.Repo, ops.Reference.Repo} {
		v, err := h.Fs.Exists(join(repo, "notes.md"))
		if err != nil {
			return err
		}
		if err := require(!v, "check wrote a roadmap"); err != nil {
			return err
		}
	}
	if _, err := dualRun(h, pair, ops, []string{"dev", "sync-roadmap", "--repo", "acme/notes", "--out", "notes.md", "--today", "2026-11-15"}, 0); err != nil {
		return err
	}
	md, err := dualArtifact(h, ops, "notes.md")
	if err != nil {
		return err
	}
	for _, text := range []string{"Open to claim", "Claimed", "In review", "@alice", "@amy", "@lee"} {
		if err := require(strings.Contains(md, text), "roadmap missing"); err != nil {
			return err
		}
	}
	if err := require(!strings.Contains(md, "Skip pull") && !strings.Contains(md, "@sam"), "roadmap excluded item"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "acme/notes", "--out", "notes.md", "--today", "2026-11-15", "--check"}, 0); err != nil {
		return err
	}
	if err := writeJSON(h, ops.Candidate.Repo, "notes.md", "stale\n"); err != nil {
		return err
	}
	if err := writeJSON(h, ops.Reference.Repo, "notes.md", "stale\n"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "acme/notes", "--out", "notes.md", "--today", "2026-11-15", "--check"}, 1); err != nil {
		return err
	}
	stale, err := dualArtifact(h, ops, "notes.md")
	if err != nil {
		return err
	}
	if err := require(stale == "stale\n", "stale roadmap changed"); err != nil {
		return err
	}
	if err := writeJSON(h, ops.Candidate.Repo, "issues.json", "[]\n"); err != nil {
		return err
	}
	if err := writeJSON(h, ops.Reference.Repo, "issues.json", "[]\n"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "acme/notes", "--out", "notes.md", "--today", "2026-11-15"}, 0); err != nil {
		return err
	}
	if _, err := dualArtifact(h, ops, "notes.md"); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: repo operations roadmap\n")); err != nil {
		return err
	}
	return nil
}

func trendingHelpCase(h *Host, pair Pair, ops OpsPair) error {
	const start = "Usage:\n" +
		"dmb trending list [--out DIR] [--limit 20] [--json]\n" +
		"dmb trending search|find <terms...> [--out DIR] [--limit 20] [--no-refresh] [--json]\n" +
		"dmb trending expand <repo|terms...> [--prompt TEXT] [--out DIR] [--limit 5] [--offline] [--json]\n"
	const candidates = "dmb trending candidates <terms...> [--limit 20] [--json]\n"
	const update = "dmb trending update [--out DIR] [--topics t1,t2] [--orgs o1,o2] [--limit 10] [--api-base URL] [--offline]\n"
	const docs = "dmb trending docs [terms...] [--skill NAME] [--out DIR] [--limit 20] [--no-refresh] [--json]\n"
	const end = "dmb trending org <orgs...> [--limit 25] [--permissive-only] [--json]\n"
	args := []string{"trending", "--help"}
	b, err := inputRun(h, ops.Reference, pair.Reference, args, "", 30000000000)
	if err != nil {
		return err
	}
	if err := require(b.Status == 0 && b.Err == "" && b.Out == start+update+end, "unexpected frozen trending help: "+b.Err+b.Out); err != nil {
		return err
	}
	a, err := inputRun(h, ops.Candidate, pair.Candidate, args, "", 30000000000)
	if err != nil {
		return err
	}
	return require(a.Status == 0 && a.Err == "" && a.Out == start+candidates+update+docs+end, "unexpected current trending help: "+a.Err+a.Out)
}

func errorsCase(h *Host, pair Pair, base, program string) error {
	ops, err := setupOps(h, base, "errors", program)
	if err != nil {
		return err
	}
	for _, cmd := range []string{"sync-roadmap", "pr-overlap"} {
		if _, err := dualRun(h, pair, ops, []string{cmd, "--help"}, 0); err != nil {
			return err
		}
	}
	if err := trendingHelpCase(h, pair, ops); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "check", "--repo", "acme/notes"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "claims", "--repo", "invalid"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "comment", "--repo", "acme/notes"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--unknown"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "invalid"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "acme/notes", "--today", "2026-02-30"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "find", "--no-refresh"}, 2); err != nil {
		return err
	}
	i := len(ops.Candidate.Env) - 1
	j := len(ops.Reference.Env) - 1
	ops.Candidate.Env[i] = "DMB_REPO_OPS_FIXTURE=error"
	ops.Reference.Env[j] = "DMB_REPO_OPS_FIXTURE=error"
	if _, err := dualRun(h, pair, ops, []string{"sync-roadmap", "--repo", "acme/notes"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "claims", "--repo", "acme/notes"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"pr-overlap", "check", "--repo", "acme/notes", "--files", "src/"}, 2); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: repo operations errors\n")); err != nil {
		return err
	}
	return nil
}

func trendingCase(h *Host, pair Pair, base, program string) error {
	ops, err := setupOps(h, base, "trending", program)
	if err != nil {
		return err
	}
	rows := "{\"updated\":\"2026-11-24\",\"repos\":{\"local/notes\":{\"name\":\"local/notes\",\"url\":\"https://github.com/local/notes\",\"stars\":1234,\"description\":\"Markdown | notes\",\"language\":\"Rust\",\"license\":\"MIT\",\"topics\":[\"notes\",\"editing\"],\"last_seen\":\"2026-11-24\",\"seen_in\":[\"github-search\"]},\"local/editor\":{\"name\":\"local/editor\",\"url\":\"https://github.com/local/editor\",\"stars\":1234,\"description\":\"A rich text editor\",\"language\":\"Rust\",\"license\":\"MIT\",\"topics\":[\"notes\",\"editing\"],\"last_seen\":\"2026-11-24\",\"seen_in\":[\"github-search\"]},\"local/archive\":{\"name\":\"local/archive\",\"url\":\"https://github.com/local/archive\",\"stars\":73,\"description\":\"Historical notes\",\"language\":\"Rust\",\"license\":\"MIT\",\"topics\":[\"notes\",\"editing\"],\"last_seen\":\"2026-11-24\",\"seen_in\":[\"github-search\"],\"archived\":true}}}\n"
	if _, err := dualRun(h, pair, ops, []string{"trending", "list", "--out", "catalog", "--limit", "3", "--json"}, 0); err != nil {
		return err
	}
	if err := writeJSON(h, ops.Candidate.Repo, "catalog/catalog.json", rows); err != nil {
		return err
	}
	if err := writeJSON(h, ops.Reference.Repo, "catalog/catalog.json", rows); err != nil {
		return err
	}
	v, err := dualRun(h, pair, ops, []string{"trending", "list", "--out", "catalog", "--limit", "2", "--json"}, 0)
	if err != nil {
		return err
	}
	top, err := parse(v.Out)
	if err != nil {
		return err
	}
	v2, err := firstOf(top, "repos")
	if err != nil {
		return err
	}
	v3, err := field(v2, "name")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v3.AsString(), new("local/editor")), "wrong first repository"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"dev", "trending", "list", "--out", "catalog"}, 0); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "list", "--out", "catalog", "--limit", "0", "--json"}, 0); err != nil {
		return err
	}
	v4, err := dualRun(h, pair, ops, []string{"trending", "find", "--no-refresh", "--out", "catalog", "notes", "--json"}, 0)
	if err != nil {
		return err
	}
	found, err := parse(v4.Out)
	if err != nil {
		return err
	}
	v5, err := field(found, "count")
	if err != nil {
		return err
	}
	if err := require(rt.Or(v5.AsInt64(), 0) > 0, "search missed notes"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "search", "--no-refresh", "--out", "catalog", "Rust", "Markdown", "--limit", "1"}, 0); err != nil {
		return err
	}
	v6, err := dualRun(h, pair, ops, []string{"trending", "find", "--no-refresh", "--out", "catalog", "no-such-keyword", "--json"}, 0)
	if err != nil {
		return err
	}
	missingValue, err := parse(v6.Out)
	if err != nil {
		return err
	}
	if err := count(missingValue, "count", 0); err != nil {
		return err
	}
	v7, err := dualRun(h, pair, ops, []string{"trending", "expand", "--offline", "--out", "catalog", "local/notes", "--prompt", "Markdown editing", "--limit", "1", "--json"}, 0)
	if err != nil {
		return err
	}
	peers, err := parse(v7.Out)
	if err != nil {
		return err
	}
	v8, err := field(peers, "seed_source")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v8.AsString(), new("catalog")), "wrong catalog seed"); err != nil {
		return err
	}
	if err := count(peers, "count", 1); err != nil {
		return err
	}
	v9, err := firstOf(peers, "peers")
	if err != nil {
		return err
	}
	v10, err := field(v9, "url")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v10.AsString(), new("https://github.com/local/editor")), "wrong peer URL"); err != nil {
		return err
	}
	v11, err := dualRun(h, pair, ops, []string{"trending", "expand", "--offline", "--out", "catalog", "unknown/notes", "--json"}, 0)
	if err != nil {
		return err
	}
	unknown, err := parse(v11.Out)
	if err != nil {
		return err
	}
	v12, err := field(unknown, "seed_source")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v12.AsString(), new("name-only")), "wrong name seed"); err != nil {
		return err
	}
	v13, err := dualRun(h, pair, ops, []string{"trending", "expand", "--offline", "--out", "catalog", "editing", "notes", "--json"}, 0)
	if err != nil {
		return err
	}
	terms, err := parse(v13.Out)
	if err != nil {
		return err
	}
	v14, err := field(terms, "seed_source")
	if err != nil {
		return err
	}
	if err := require(rt.Equal(v14.AsString(), new("terms")), "wrong terms seed"); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "expand", "--offline", "--out", "catalog", "https://github.com/local/editor", "--prompt", "notes"}, 0); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "expand", "--offline", "--out", "catalog"}, 2); err != nil {
		return err
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "expand", "--offline", "--out", "catalog", "https://github.com/local"}, 2); err != nil {
		return err
	}
	for range 2 {
		if _, err := dualRun(h, pair, ops, []string{"trending", "update", "--offline", "--out", "catalog", "--topics", "notes", "--limit", "2"}, 0); err != nil {
			return err
		}
		v15, err := dualArtifact(h, ops, "catalog/catalog.json")
		if err != nil {
			return err
		}
		catalog, err := parse(v15)
		if err != nil {
			return err
		}
		v16, err := field(catalog, "repos")
		if err != nil {
			return err
		}
		if !v16.IsObject() {
			return Failure{Message: "missing catalog entries"}
		}
		keys := v16.Keys()
		if err := require(len(keys) > 3, "catalog did not grow"); err != nil {
			return err
		}
		v17, err := dualArtifact(h, ops, "catalog/README.md")
		if err != nil {
			return err
		}
		if err := require(strings.Contains(v17, "Generated by"), "missing catalog attribution"); err != nil {
			return err
		}
	}
	if _, err := dualRun(h, pair, ops, []string{"trending", "list", "--out", "catalog", "--limit", "4", "--json"}, 0); err != nil {
		return err
	}
	if err := h.Stdio.Write([]byte("ok: repo operations trending\n")); err != nil {
		return err
	}
	return nil
}

func repoOpsSuite(h *Host, pair Pair, base, program string) error {
	for _, exe := range []string{pair.Reference, pair.Candidate} {
		bin, err := rt.ParentPathIn(rt.HostFlavor(), exe)
		if err != nil {
			return Failure{Message: "invalid CLI path"}
		}
		v, err := h.Fs.Exists(join(bin, "gh"+sys.ExeSuffix))
		if err != nil {
			return err
		}
		if err := require(!v, "unexpected gh next to CLI"); err != nil {
			return err
		}
	}
	if err := overlapCase(h, pair, base, program); err != nil {
		return err
	}
	if err := commentCase(h, pair, base, program); err != nil {
		return err
	}
	if err := roadmapCase(h, pair, base, program); err != nil {
		return err
	}
	if err := errorsCase(h, pair, base, program); err != nil {
		return err
	}
	if err := trendingCase(h, pair, base, program); err != nil {
		return err
	}
	return nil
}
