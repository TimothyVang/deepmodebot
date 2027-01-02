package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func otlpPayload(h *Host, db int, span jsonx.Value) (TracePayload, error) {
	var attributes rt.Map[string, jsonx.Value]
	for _, row := range rulesRows(span, "attributes") {
		if found := hookString(row, "key"); found != nil {
			v, _ := row.Get("value")
			attributes.Insert(*found, v)
		}
	}
	id := boardDisplay(span, "spanId", "")
	if id == "" {
		v, err := liveID(db)
		if err != nil {
			return TracePayload{}, err
		}
		id = v
	}
	trace := boardDisplay(span, "traceId", "")
	if trace == "" {
		trace = id
	}
	now := cockpitStr(traceIso(h.Clock.Wall()))
	return TracePayload{
		ID:          id,
		TraceID:     trace,
		ParentRunID: boardDisplay(span, "parentSpanId", ""),
		Name:        boardDisplay(span, "name", "otel.span"),
		SessionName: "otel",
		RunType:     "chain",
		StartTime:   now,
		EndTime:     now,
		Tags:        []string{"otel"},
		Extra:       rulesObj(attributes),
		Inputs:      jsonx.Value{},
		Outputs:     jsonx.Value{},
	}, nil
}

func httpOtlp(h *Host, server StudioMcp, req HttpRequest) (HttpResponse, error) {
	if req.Method != "POST" {
		return HttpResponse{Status: 405, ContentType: ""}, nil
	}
	if len(req.Body) > 16777216 {
		return httpError(400, "length limit exceeded"), nil
	}
	doc, err := jsonx.Parse(req.Body)
	if err != nil {
		errValue := err.(jsonx.Bad)
		return httpError(400, guardJSONError(req.Body, errValue)), nil
	}
	count := 0
	if found := doc.Lookup("resourceSpans"); found != nil && found.IsList() {
		resources := found.Items()
		for r := range len(resources) {
			found2 := resources[r].Lookup("scopeSpans")
			if found2 == nil {
				continue
			}
			if !found2.IsList() {
				continue
			}
			scopes := found2.Items()
			for s := range len(scopes) {
				found3 := scopes[s].Lookup("spans")
				if found3 == nil {
					continue
				}
				if !found3.IsList() {
					continue
				}
				spans := found3.Items()
				for i := range len(spans) {
					item, err := otlpPayload(h, server.DB, spans[i])
					if err != nil {
						return HttpResponse{}, err
					}
					// The Rust endpoint counts submitted spans even when a single upsert fails.
					count++
					_, _ = traceStore(h, server.DB, item, "otel")
				}
			}
		}
	}
	return httpJSON(200, "{\"ingested\":"+strconv.Itoa(count)+",\"partialSuccess\":{}}"), nil
}
