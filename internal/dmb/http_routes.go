package dmb

import (
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func httpMcp(h *Host, server *StudioMcp, req HttpRequest) HttpResponse {
	if req.Method != "POST" {
		tools := studioTools()
		return httpJSON(200, `{"name":"deepmodebot-studio","protocol":"mcp-streamable-http",`+tools[1:len(tools)])
	}
	if len(req.Body) > 8388608 {
		return httpError(400, "length limit exceeded")
	}
	doc, err := jsonx.Parse(req.Body)
	if err != nil {
		bad := err.(jsonx.Bad)
		return httpError(400, guardJSONError(req.Body, bad))
	}
	method, ok := doc.Get("method")
	if !ok {
		return httpError(400, "missing field `method`")
	}
	if method.AsString() == nil {
		return httpError(400, "expected method string")
	}
	id, _ := doc.Get("id")
	if id.IsNull() && strings.HasPrefix(streamString(doc, []string{"method"}), "notifications/") {
		return HttpResponse{Status: 202, ContentType: ""}
	}
	return httpJSON(200, rt.Or(mcpDispatch(h, server, doc, id), "null"))
}

func httpLanding(h *Host, req HttpRequest) (HttpResponse, error) {
	if req.Method != "GET" {
		return HttpResponse{Status: 405, ContentType: ""}, nil
	}
	if req.Path == "/" || req.Path == "/index.html" {
		v, err := studioAsset(h, "index.html")
		if err != nil {
			return HttpResponse{}, err
		}
		return HttpResponse{ContentType: "text/html; charset=utf-8", Body: v, Status: 200}, nil
	}
	return httpJSON(200, `{"ok":true,"status":"ok","version":"`+dmbVersion+"\"}"), nil
}

func httpRoutes(h *Host, server *StudioMcp, req *HttpRequest, token string) (HttpResponse, error) {
	if req.Method == "HEAD" {
		req.Method = "GET"
	}
	if found := httpProviderLogin(h, server, *req); found != nil {
		return *found, nil
	}
	if req.Path == "/api/studio/config" {
		v, err := httpConfig(h, &server.Cfg, *req, token, server.DB)
		if err != nil {
			return HttpResponse{}, err
		}
		return v, nil
	}
	if req.Path == "/api/studio/rules/decide" {
		return httpDecide(h, *server, *req), nil
	}
	v2, err := httpBoxes(h, server, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v2 != nil {
		return *v2, nil
	}
	v3, err := httpRepo(h, *server, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v3 != nil {
		return *v3, nil
	}
	v4, err := dashboardRoute(h, server.DB, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v4 != nil {
		return *v4, nil
	}
	if req.Path == "/prompts" || req.Path == "/api/studio/prompts" {
		v5, err := httpPrompts(h, *server, *req)
		if err != nil {
			return HttpResponse{}, err
		}
		return v5, nil
	}
	if req.Path == "/api/analytics" || req.Path == "/api/studio/analytics" {
		if req.Method != "GET" {
			return HttpResponse{Status: 405, ContentType: ""}, nil
		}
		return httpJSON(200, jsonx.Encode(httpAnalytics(h, server.Cfg))), nil
	}
	if req.Path == "/api/studio/mcp/servers" {
		if req.Method != "GET" {
			return HttpResponse{Status: 405, ContentType: ""}, nil
		}
		return httpJSON(200, bridgeList(server.Bridge)), nil
	}
	if req.Path == "/mcp" {
		return httpMcp(h, server, *req), nil
	}
	if ciIn([]string{"/", "/index.html", "/health", "/ok"}, req.Path) {
		v6, err := httpLanding(h, *req)
		if err != nil {
			return HttpResponse{}, err
		}
		return v6, nil
	}
	if req.Path == "/v1/traces" {
		v7, err := httpOtlp(h, *server, *req)
		if err != nil {
			return HttpResponse{}, err
		}
		return v7, nil
	}
	if strings.HasPrefix(req.Path, "/api/v1/") {
		req.Path = req.Path[7:len(req.Path)]
	}
	v8, err := httpTraces(h, *server, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v8 != nil {
		return *v8, nil
	}
	v9, err := httpThreads(h, *server, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v9 != nil {
		if err := httpWorkspace(h, server, *req, *v9); err != nil {
			return HttpResponse{}, err
		}
		return *v9, nil
	}
	v10, err := httpStore(h, *server, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v10 != nil {
		return *v10, nil
	}
	v11, err := httpCatalog(h, *server, *req)
	if err != nil {
		return HttpResponse{}, err
	}
	if v11 != nil {
		return *v11, nil
	}
	return HttpResponse{Status: 404, ContentType: ""}, nil
}

func httpDispatch(h *Host, workers *[]HttpWorker, server *StudioMcp, req *HttpRequest, token string) *[]byte {
	head := req.Method == "HEAD"
	early, origin := httpAccess(*req, server.Cfg.BindAddr, token)
	if early != nil {
		return new(httpWire(*early, origin, head, false))
	}
	if strings.HasPrefix(req.Path, "/webhooks/") {
		return new(httpWire(httpWebhook(h, workers, server, *req), origin, head, false))
	}
	if req.Method == "POST" && ciIn([]string{"/api/v2/sandboxes/boxes", "/api/sandbox"}, req.Path) {
		response, err := proxyBoxCreate(h, workers, server, *req)
		if err != nil {
			switch failure := err.(type) {
			case DbError:
				response = httpError(500, failure.Message)
			}
		}
		return new(httpWire(response, origin, head, false))
	}
	before := len(*workers)
	scheduled, err := httpAsync(h, workers, *server, *req, origin)
	if err != nil {
		failure := err.(DbError)
		return new(httpWire(httpError(500, failure.Message), origin, head, false))
	}
	if scheduled != nil {
		if scheduled.Status == 202 && len(*workers) > before && (*workers)[len(*workers)-1].Mode != "async" {
			return nil
		}
		return new(httpWire(*scheduled, origin, head, false))
	}
	reply, err := httpRoutes(h, server, req, token)
	if err != nil {
		failure := err.(DbError)
		return new(httpWire(httpError(500, failure.Message), origin, head, false))
	}
	if req.Method == "DELETE" {
		proxyReconcile(h, workers, server)
	}
	return new(httpWire(reply, origin, head, false))
}
