package dmb

import (
	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func relayTool(name, description string, properties jsonx.Value, required []string) jsonx.Value {
	schema := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("object")}, rt.Tuple2[string, jsonx.Value]{A: "properties", B: properties}})
	if !(len(required) == 0) {
		schema = tourPut(schema, "required", modelList(required))
	}
	return cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "name", B: cockpitStr("demo_app_" + name)}, rt.Tuple2[string, jsonx.Value]{A: "description", B: cockpitStr(description)}, rt.Tuple2[string, jsonx.Value]{A: "inputSchema", B: schema}})
}

func relayTools(modern bool) jsonx.Value {
	stringValue := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("string")}})
	integer := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("integer")}})
	actions := modelList([]string{"click", "fill", "press", "select", "check", "uncheck", "scroll", "invoke"})
	act := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: stringValue}, rt.Tuple2[string, jsonx.Value]{A: "revision", B: integer}, rt.Tuple2[string, jsonx.Value]{A: "id", B: integer}, rt.Tuple2[string, jsonx.Value]{A: "op", B: tourPut(stringValue, "enum", actions)}, rt.Tuple2[string, jsonx.Value]{A: "value", B: stringValue}, rt.Tuple2[string, jsonx.Value]{A: "key", B: stringValue}})
	wait := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: stringValue}, rt.Tuple2[string, jsonx.Value]{A: "textContains", B: stringValue}, rt.Tuple2[string, jsonx.Value]{A: "timeoutMs", B: integer}})
	tools := tourRows([]jsonx.Value{relayTool("targets", "List attachable demo-app targets.", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "filter", B: stringValue}}), []string{}), relayTool("observe", "Observe structured interactive elements with ephemeral IDs.", cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "targetId", B: stringValue}, rt.Tuple2[string, jsonx.Value]{A: "includeText", B: cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "type", B: cockpitStr("boolean")}})}}), []string{"targetId"}), relayTool("act", "Act on an element in the observed revision.", act, []string{"targetId", "revision", "id", "op"}), relayTool("wait", "Wait for target text/state predicate.", wait, []string{"targetId", "textContains"})})
	fields := []rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "tools", B: tools}}
	if modern {
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "ttlMs", B: cockpitNum(300000)})
		fields = append(fields, rt.Tuple2[string, jsonx.Value]{A: "cacheScope", B: cockpitStr("global")})
	}
	return cockpitObject(fields)
}
