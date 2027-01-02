package dmb

import (
	"strconv"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func wfRead(h *Host, path string) ([]byte, error) {
	v, err := h.Fs.Read(path)
	if err != nil {
		failure := err.(sys.IoError)
		return nil, UsageError{Message: path + ": " + gateMapError(failure.Kind)}
	}
	return v, nil
}

func wfParse(bytesValue []byte, name string) (jsonx.Value, error) {
	text, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: name + ": invalid UTF-8"}
	}
	v, err := jsonx.Parse(text)
	if err != nil {
		bad := err.(jsonx.Bad)
		return jsonx.Value{}, UsageError{Message: name + ": " + guardJSONError(text, bad)}
	}
	return v, nil
}

func wfLoad(h *Host, path string) (jsonx.Value, error) {
	v, err := wfRead(h, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := wfParse(v, path)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func wfDigest(value jsonx.Value) string {
	return wfHashAscii(orderedJSON(value))
}

func wfValidID(id string) bool {
	if id == "" || len(id) > 64 || strings.HasPrefix(id, "-") {
		return false
	}
	for _, c := range []byte(id) {
		if !(c >= 97 && c <= 122) && !(c >= 48 && c <= 57) && c != 45 {
			return false
		}
	}
	return true
}

type WfCheckSchema struct {
	ID     string `json:"id,required"`
	Passed *bool  `json:"passed"`
}

type WfScenarioSchema struct {
	ID           string          `json:"id,required"`
	Runner       string          `json:"runner,required"`
	Manifest     *string         `json:"manifest"`
	Seed         *string         `json:"seed"`
	Prompts      []string        `json:"prompts"`
	Instructions *string         `json:"instructions"`
	Checks       []WfCheckSchema `json:"checks"`
	Artifacts    []string        `json:"artifacts"`
}

func wfSuite(h *Host, here string) (rt.Map[string, jsonx.Value], error) {
	path := nativeJoin(here, "scenarios.json")
	doc, err := wfLoad(h, path)
	if err != nil {
		return rt.Map[string, jsonx.Value]{}, err
	}
	v, _ := doc.Get("scenarios")
	if !v.IsList() {
		return rt.Map[string, jsonx.Value]{}, UsageError{Message: path + ": expected scenarios array"}
	}
	items := v.Items()
	var suite rt.Map[string, jsonx.Value]
	for i := range len(items) {
		raw := items[i].Encode()
		scenario, err := jsonx.Decode[WfScenarioSchema](raw)
		if err != nil {
			errValue := err.(jsonx.Bad)
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: guardJSONError(raw, errValue)}
		}
		if suite.Has(scenario.ID) {
			return rt.Map[string, jsonx.Value]{}, UsageError{Message: "duplicate scenario ID: " + scenario.ID}
		}
		suite.Insert(scenario.ID, items[i])
	}
	return suite, nil
}

func wfAction(h *Host, root, sub string, args []string) (bool, jsonx.Value, error) {
	if sub == "workflows-prepare" {
		v, err := workflowPrepare(h, root, args)
		if err != nil {
			return false, jsonx.Value{}, err
		}
		return true, v, nil
	}
	if sub == "workflows-capture" {
		v, v2, err := workflowCapture(h, root, args)
		if err != nil {
			return false, jsonx.Value{}, err
		}
		return v, v2, nil
	}
	if sub == "workflows-report" {
		v3, err := workflowReport(h, root)
		if err != nil {
			return false, jsonx.Value{}, err
		}
		return true, v3, nil
	}
	pair := (len(args) == 2 || len(args) == 4) && args[0] == "--id"
	if sub == "workflows-probe" {
		if !pair || len(args) == 4 && args[2] != "--output-name" {
			return false, jsonx.Value{}, UsageError{Message: "expected --id ID [--output-name NAME]"}
		}
		v5 := args[1]
		v4, ok := rt.At(args, 3)
		if !ok {
			v4 = "artifact-checks"
		}
		v6, v7, err := workflowProbe(h, root, v5, v4)
		if err != nil {
			return false, jsonx.Value{}, err
		}
		return v6, v7, nil
	}
	if !pair || len(args) == 4 && args[2] != "--assessment" {
		return false, jsonx.Value{}, UsageError{Message: "expected --id ID [--assessment FILE]"}
	}
	v8, v9 := rt.At(args, 3)
	file := rt.TryOK(v8, v9, rt.NotFound{}).Option()
	v10, v11, err := workflowCollect(h, root, args[1], file)
	if err != nil {
		return false, jsonx.Value{}, err
	}
	return v10, v11, nil
}

func wfRun(h *Host, root, sub string, args []string) (bool, string, error) {
	if sub == "workflows-refresh" {
		v, err := workflowRefresh(h, root, args)
		if err != nil {
			return false, "", err
		}
		return true, v, nil
	}
	if sub == "workflows-check-live" {
		v, v2, err := workflowCheckLive(h, root, args)
		if err != nil {
			return false, "", err
		}
		return v, v2, nil
	}
	if sub == "workflows-validate" {
		count, err := workflowValidate(h, root)
		if err != nil {
			return false, "", err
		}
		return true, strconv.Itoa(count) + " upstream items accounted for; evidence references valid\n", nil
	}
	success, doc, err := wfAction(h, root, sub, args)
	if err != nil {
		return false, "", err
	}
	return success, prettyJSON(orderedJSON(doc)) + "\n", nil
}

func wfCommand(h *Host, root, sub string, args []string) (int32, string, string) {
	if (sub == "workflows-report" || sub == "workflows-validate") && !(len(args) == 0) {
		return 2, "", "verify-control " + sub + ": unexpected arguments\n"
	}
	success, text, err := wfRun(h, root, sub, args)
	if err != nil {
		failure := err.(UsageError)
		return 2, "", "error: " + failure.Message + "\n"
	}
	var code int32
	if success {
		code = 0
	} else {
		code = 1
	}
	return code, text, ""
}
