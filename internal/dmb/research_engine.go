package dmb

import (
	"math"
	"slices"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func rhSources(cat ResearchCatalog, preset, csv string, university bool) ([]string, error) {
	if !(rt.Trim(csv) == "") {
		var valid []string
		for _, row := range cat.Sources {
			if row.Adapter != nil && !slices.Contains(valid, *row.Adapter) {
				valid = append(valid, *row.Adapter)
			}
		}
		rt.Sort(valid)
		var names []string
		for _, raw := range rt.Split(csv, ",") {
			name := rt.AsciiLower(rt.Trim(raw))
			if name == "" {
				continue
			}
			if !slices.Contains(valid, name) {
				return nil, UsageError{Message: "unknown adapter `" + name + "` (valid live adapters: " + strings.Join(valid, ", ") + ")"}
			}
			names = append(names, name)
		}
		return names, nil
	}
	var selected string
	if !(rt.Trim(preset) == "") {
		selected = rt.Trim(preset)
	} else if university {
		selected = "university"
	} else {
		selected = "academic"
	}
	v, ok := cat.Presets.GetClone(rt.AsciiLower(selected))
	if !ok {
		return nil, UsageError{Message: "unknown preset `" + selected + "` (run `dmb net sources --json` to list presets)"}
	}
	return v, nil
}

func rhOutput(h *Host, ctx RhContext, batch RhBatches, sources []string, cache *string, guard bool, preset, reason string, start int, ranked bool) jsonx.Value {
	var empty []jsonx.Value
	var safe []jsonx.Value
	var quarantined []jsonx.Value
	if guard {
		safe, quarantined = rhQuarantine(batch.Hits)
	} else {
		safe, quarantined = slices.Clone(batch.Hits), empty
	}
	var v string
	if ranked {
		v = ctx.Query
	} else {
		v = ""
	}
	hits := rhMerge(safe, ctx.PeerReviewed, ctx.Since, v)
	peer := 0
	retracted := 0
	for _, hit := range hits {
		if mcpBool(hit, "peer_reviewed") {
			peer++
		}
		if mcpBool(hit, "retracted") {
			retracted++
		}
	}
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("engine", cockpitStr(runtimeName))
	fields.Insert("query", cockpitStr(ctx.Query))
	fields.Insert("sources_requested", modelList(sources))
	fields.Insert("sources_succeeded", modelList(batch.Succeeded))
	fields.Insert("hits", tourRows(hits))
	if ranked {
		fields.Insert("ranking", cockpitStr("coverage-title-rrf-diversity"))
	}
	fields.Insert("total_hits", cockpitNum(len(hits)))
	fields.Insert("peer_reviewed_hits", cockpitNum(peer))
	fields.Insert("retracted_hits", cockpitNum(retracted))
	rhOptional(&fields, "preset", preset)
	rhOptional(&fields, "route_reason", reason)
	rhOptional(&fields, "university", ctx.UniversityQuery)
	if !(len(batch.Resolved) == 0) {
		fields.Insert("resolved_universities", tourRows(batch.Resolved))
	}
	if !(len(batch.Errors) == 0) {
		fields.Insert("source_errors", tourRows(batch.Errors))
	}
	if !(len(batch.Warnings) == 0) {
		fields.Insert("warnings", modelList(batch.Warnings))
	}
	if cache != nil {
		fields.Insert("cache_enabled", jsonx.Bool(true))
		fields.Insert("cache_path", cockpitStr(*cache))
	}
	if !(len(batch.Cached) == 0) {
		fields.Insert("cache_hits", cockpitNum(len(batch.Cached)))
		fields.Insert("cached_sources", modelList(batch.Cached))
	}
	if batch.Misses > 0 {
		fields.Insert("cache_misses", cockpitNum(batch.Misses))
	}
	if guard {
		fields.Insert("guard_enabled", jsonx.Bool(true))
		if !(len(batch.Hits) == 0) {
			fields.Insert("guard_scanned", cockpitNum(len(batch.Hits)))
		}
		if !(len(quarantined) == 0) {
			fields.Insert("guard_quarantined", cockpitNum(len(quarantined)))
			fields.Insert("quarantined_hits", tourRows(quarantined))
		}
	}
	elapsed := (h.Clock.Now() - start) / 1000000
	if elapsed > 0 {
		fields.Insert("elapsed_ms", cockpitNum(elapsed))
	}
	return rulesObj(fields)
}

func rhUsage(ranked bool) string {
	var command string
	if ranked {
		command = "dmb research search"
	} else {
		command = "dmb-net research"
	}
	var reading string
	if ranked {
		reading = " [--read]"
	} else {
		reading = ""
	}
	return "Usage: " + command + " --query \"terms\" [--preset PRESET] [--sources LIST] [--university NAME] [--peer-reviewed] [--since YEAR] [--limit N] [--auto-route] [--no-cache] [--cache-ttl SECONDS] [--cache-dir PATH] [--no-guard] [--json] [--api-base URL]" + reading + "\n"
}

func rhReadMode(opts rt.Map[string, string], ranked bool) (bool, error) {
	if optionValue(opts, "read") != "true" {
		return false, nil
	}
	if !ranked || optionValue(opts, "no-guard") == "true" || !(optionValue(opts, "api-base") == "") {
		return false, UsageError{Message: "--read requires guarded dmb research search with standard providers"}
	}
	return true, nil
}

func rhSince(opts rt.Map[string, string]) (*uint32, error) {
	year := rt.Trim(optionValue(opts, "since"))
	if year == "" {
		return nil, nil
	}
	v, err := rt.ParseUint(year, uint32(math.MaxUint32))
	if err != nil {
		return nil, UsageError{Message: "invalid --since year: " + simDebug(year)}
	}
	return new(v), nil
}

func researchExecute(h *Host, args []string, ranked bool) (string, error) {
	opts, err := netFlags(args, []string{"query", "preset", "sources", "university", "since", "limit", "api-base", "cache-ttl", "cache-dir"}, []string{"json", "peer-reviewed", "auto-route", "no-cache", "no-guard", "read"})
	if err != nil {
		return "", err
	}
	if optionValue(opts, "help") == "true" {
		return rhUsage(ranked), nil
	}
	reading, err := rhReadMode(opts, ranked)
	if err != nil {
		return "", err
	}
	query := rt.Trim(optionValue(opts, "query"))
	university := rt.Trim(optionValue(opts, "university"))
	if query == "" {
		query = university
	}
	if query == "" {
		return "", UsageError{Message: "provide --query (and/or --university)"}
	}
	preset := optionValue(opts, "preset")
	csv := optionValue(opts, "sources")
	cat, err := loadCatalog(h)
	if err != nil {
		return "", err
	}
	reason := ""
	var sources []string
	if optionValue(opts, "auto-route") == "true" && csv == "" && preset == "" {
		route := routeQuery(query, cat)
		reason = route.Reason
		sources = route.Sources
	} else {
		v, err := rhSources(cat, preset, csv, !(university == ""))
		if err != nil {
			return "", err
		}
		sources = v
	}
	noCache := optionValue(opts, "no-cache") == "true"
	v2, ok := opts.Get("cache-ttl")
	if !ok {
		v2 = "86400"
	}
	ttl, err := rt.ParseCount(v2)
	if err != nil {
		return "", UsageError{Message: "invalid --cache-ttl"}
	}
	if !noCache && ttl == 0 {
		return "", UsageError{Message: "--cache-ttl must be greater than zero"}
	}
	since, err := rhSince(opts)
	if err != nil {
		return "", err
	}
	raw, ok2 := opts.Get("limit")
	if !ok2 {
		raw = "125"
	}
	limit, err := rt.ParseCount(raw)
	if err != nil {
		return "", UsageError{Message: "invalid integer value " + simDebug(raw) + " for flag --limit"}
	}
	base := optionValue(opts, "api-base")
	if !(base == "") {
		if _, err := netValidateEgressURL(h, base); err != nil {
			return "", err
		}
	}
	start := h.Clock.Now()
	var cache *string
	if !noCache {
		v3, v4 := opts.Get("cache-dir")
		dir := rt.TryOK(v3, v4, rt.NotFound{}).Option()
		cache = new(netCachePath(h, dir))
	}
	ctx := RhContext{
		Query:           query,
		Limit:           max(1, limit),
		PeerReviewed:    optionValue(opts, "peer-reviewed") == "true",
		Since:           since,
		APIBase:         base,
		UniversityQuery: university,
		InstitutionIds:  []string{},
	}
	batch := rhBatches(h, ctx, sources, cache, ttl)
	out := rhOutput(h, ctx, batch, sources, cache, optionValue(opts, "no-guard") != "true", preset, reason, start, ranked)
	if reading {
		return jsonx.Encode(rhInvestigate(h, out)) + "\n", nil
	}
	if optionValue(opts, "json") == "true" {
		return prettyJSON(orderedJSON(out)) + "\n", nil
	}
	return rhText(out), nil
}
