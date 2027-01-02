package dmb

import (
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
)

func httpRunArgs(id string, doc jsonx.Value) jsonx.Value {
	prompt := streamString(doc, []string{"prompt"})
	if prompt == "" {
		input, _ := doc.Get("input")
		v, _ := input.Get("prompt")
		if found := v.AsString(); found != nil {
			prompt = *found
		} else {
			v2, _ := input.Get("query")
			if found2 := v2.AsString(); found2 != nil {
				prompt = *found2
			} else {
				v3, _ := input.Get("messages")
				if v3.IsList() {
					items := v3.Items()
					if len(items) > 0 {
						prompt = streamString(items[len(items)-1], []string{"content"})
					}
				}
			}
		}
	}
	config, _ := doc.Get("config")
	options, _ := config.Get("configurable")
	harness := streamString(doc, []string{"harness"})
	model := streamString(doc, []string{"model"})
	if harness == "" {
		harness = streamString(options, []string{"harness"})
	}
	if model == "" {
		model = streamString(options, []string{"model"})
	}
	force := mcpBool(doc, "force_code_gates")
	raw := "{\"thread_id\":" + jsonx.Encode(id) + ",\"prompt\":" + jsonx.Encode(prompt) + ",\"harness\":" + jsonx.Encode(harness) + ",\"model\":" + jsonx.Encode(model) + ",\"force_code_gates\":" + strconv.FormatBool(force) + "}"
	v, err := jsonx.Parse(raw)
	if err != nil {
		v = jsonx.Value{}
	}
	return v
}
