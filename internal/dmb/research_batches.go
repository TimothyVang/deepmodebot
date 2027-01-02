package dmb

import (
	"time"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

type RhBatches struct {
	Resolved  []jsonx.Value
	Hits      []jsonx.Value
	Errors    []jsonx.Value
	Succeeded []string
	Cached    []string
	Misses    int
	Warnings  []string
}

type RhUniversity struct {
	Query      string `json:"query,required"`
	OpenalexID string `json:"openalex_id,required"`
	Name       string `json:"name,required"`
	Ror        string `json:"ror"`
}

func rhUniversityJSON(item RhUniversity) jsonx.Value {
	var fields rt.Map[string, jsonx.Value]
	fields.Insert("query", cockpitStr(item.Query))
	fields.Insert("openalex_id", cockpitStr(item.OpenalexID))
	fields.Insert("name", cockpitStr(item.Name))
	rhOptional(&fields, "ror", item.Ror)
	return rulesObj(fields)
}

func rhUniversity(h *Host, ctx RhContext, name string, cache *string, warnings *[]string) *jsonx.Value {
	key := ctx.APIBase + ":" + name
	if cache != nil {
		subject := rt.Try(netCacheGetInstitution(h, *cache, key))
		if subject.Err == nil && subject.Value != nil {
			if result := rt.Try(jsonx.Decode[RhUniversity](subject.Value.Encode())); result.Err == nil {
				return new(rhUniversityJSON(result.Value))
			}
			*warnings = append(*warnings, "institution cache read: invalid university")
		} else if subject.Err == nil && subject.Value == nil {

		} else {
			e := subject.Err.(DbError)
			*warnings = append(*warnings, "institution cache read: "+e.Message)
		}
	}
	url := rhEndpoint(ctx, "https://api.openalex.org", "/institutions?search="+trendingForm(name)+"&per-page=1")
	value, err := rhGet(h, url)
	if err != nil {
		return nil
	}
	found := rhParseOpenalexInstitutionID(value)
	if found == nil {
		return nil
	}
	result := rhUniversityJSON(RhUniversity{Query: name, OpenalexID: found.A, Name: found.B, Ror: found.C})
	if cache != nil {
		if result2 := rt.TryUnit(netCachePutInstitution(h, *cache, key, result)); result2.Err != nil {
			e := result2.Err.(DbError)
			*warnings = append(*warnings, "institution cache write: "+e.Message)
		}
	}
	return new(result)
}

func rhSourceKey(ctx RhContext, source string) string {
	key := ctx.APIBase + ":" + rt.AsciiLower(rt.Trim(ctx.UniversityQuery)) + ":" + source
	return netCacheKey(key, ctx.Query, ctx.Limit, ctx.PeerReviewed, ctx.Since, ctx.InstitutionIds)
}

func rhCachedHits(payload jsonx.Value) ([]jsonx.Value, error) {
	rows, err := jsonx.Decode[[]RhHit](payload.Encode())
	if err != nil {
		return nil, DbError{Message: "invalid research hits"}
	}
	var hits []jsonx.Value
	for _, row := range rows {
		if rt.Or(row.Year, 0) > 4294967295 {
			return nil, DbError{Message: "invalid research year"}
		}
		hits = append(hits, rhHit(row))
	}
	return hits, nil
}

func rhCachedBatch(h *Host, path, key string) (*[]jsonx.Value, error) {
	v, err := netCacheGet(h, path, key)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	v2, err := rhCachedHits(*v)
	if err != nil {
		return nil, err
	}
	return new(v2), nil
}

type RhBatch struct {
	Hits  []jsonx.Value
	Error *string
}

func rhLiveBatch(h *Host, ctx RhContext, source string, env sys.EnvMap) (RhBatch, error) {
	return rt.WithTimeout(time.Duration(18)*time.Second, func() (RhBatch, error) {
		{
			h := h.Clone()
			h.Env = sys.EnvOf(env)
			subject := rt.Try(rhFetch(h, source, ctx))
			if subject.Err == nil {
				return RhBatch{Hits: subject.Value}, nil
			}
			e := subject.Err.(UsageError)
			return RhBatch{Error: new(e.Message)}, nil
		}
	})
}

func rhCollectBatches(sources []string, rows rt.Map[int, RhBatch], out *RhBatches) {
	for i := range len(sources) {
		row, ok := rows.GetClone(i)
		if !ok {
			row = RhBatch{Error: new("source task returned no result")}
		}
		if row.Error != nil {
			out.Errors = append(out.Errors, cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "source", B: cockpitStr(sources[i])}, rt.Tuple2[string, jsonx.Value]{A: "error", B: cockpitStr(*row.Error)}}))
		} else {
			out.Succeeded = append(out.Succeeded, sources[i])
			for _, hit := range row.Hits {
				out.Hits = append(out.Hits, hit)
			}
		}
	}
}

func rhBatches(h *Host, ctx RhContext, sources []string, cache *string, ttl int) RhBatches {
	out := RhBatches{}
	query := rt.Clone(ctx)
	query.InstitutionIds = []string{}
	var seen rt.Set[string]
	for _, part := range rt.Split(ctx.UniversityQuery, ",") {
		name := rt.Trim(part)
		key := rt.AsciiLower(name)
		if name == "" || seen.Has(key) {
			continue
		}
		seen.Insert(key)
		if found := rhUniversity(h, ctx, name, cache, &out.Warnings); found != nil {
			query.InstitutionIds = append(query.InstitutionIds, boardDisplay(*found, "openalex_id", ""))
			out.Resolved = append(out.Resolved, *found)
		}
	}
	// Index by request position so cache hits and live responses stay interleaved.
	var rows rt.Map[int, RhBatch]
	var live []int
	for i := range len(sources) {
		source := sources[i]
		if cache != nil {
			subject := rt.Try(rhCachedBatch(h, *cache, rhSourceKey(query, source)))
			if subject.Err == nil && subject.Value != nil {
				rows.Insert(i, RhBatch{Hits: *subject.Value})
				out.Cached = append(out.Cached, source)
				continue
			}
			rhCacheWarning(&out, source, subject)
			out.Misses++
		}
		live = append(live, i)
	}
	env := h.Env.Snapshot()
	fresh := rt.ForN(h.Tasks, len(live), 6, func(i int) RhBatch {
		v, err := rhLiveBatch(h, query, sources[live[i]], env)
		if err != nil {
			v = RhBatch{Error: new("timed out after 18s")}
		}
		return v
	})
	for j := range len(fresh) {
		i := live[j]
		source := sources[i]
		if cache != nil && fresh[j].Error == nil {
			entry := NetCacheEntry{Key: rhSourceKey(query, source), Source: source, Query: query.Query, Payload: tourRows(fresh[j].Hits).Encode()}
			if result := rt.TryUnit(netCachePut(h, *cache, entry, ttl)); result.Err != nil {
				e := result.Err.(DbError)
				out.Warnings = append(out.Warnings, "cache write ["+source+"]: "+e.Message)
			}
		}
		rows.Insert(i, rt.Clone(fresh[j]))
	}
	rhCollectBatches(sources, rows, &out)
	return out
}

func rhCacheWarning(out *RhBatches, source string, subject rt.Result[*[]jsonx.Value, error]) {
	if subject.Err == nil && subject.Value == nil {

	} else {
		e := subject.Err.(DbError)
		out.Warnings = append(out.Warnings, "cache read ["+source+"]: "+e.Message)
	}
}
