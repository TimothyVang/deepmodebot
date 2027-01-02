package dmb

import (
	"math"
	"strconv"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func relayValidate(port uint16, token string) error {
	if port == 0 || rt.Trim(token) == "" {
		return UsageError{Message: "Expected a loopback port and DMB_RELAY_TOKEN"}
	}
	for c := range rt.Chars(token) {
		if c < 32 || c == 127 {
			return UsageError{Message: "Invalid DMB_RELAY_TOKEN header"}
		}
	}
	return nil
}

func relayResponse(raw, token string) (jsonx.Value, error) {
	end, ok := rt.FindLast(raw, "\n")
	if !ok {
		return jsonx.Value{}, UsageError{Message: "Missing relay status"}
	}
	status, err := rt.ParseUint(raw[end+1:len(raw)], uint16(math.MaxUint16))
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "Invalid relay status"}
	}
	if status == 401 {
		return jsonx.Value{}, UsageError{Message: "Relay authorization failed"}
	}
	if status >= 300 && status < 400 {
		return jsonx.Value{}, UsageError{Message: "Relay HTTP " + strconv.Itoa(int(status))}
	}
	data, err := jsonx.Parse(raw[:end])
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "Invalid relay JSON"}
	}
	v, _ := data.Get("ok")
	found := v.AsBool()
	if found == nil {
		return jsonx.Value{}, UsageError{Message: "Invalid relay response"}
	}
	ok3 := *found
	if !ok3 {
		v2, _ := data.Get("error")
		detail := rt.Or(v2.AsString(), "Relay request failed")
		return jsonx.Value{}, UsageError{Message: rt.Replace(detail, token, "[redacted]")}
	}
	if status < 200 || status >= 300 {
		return jsonx.Value{}, UsageError{Message: "Relay HTTP " + strconv.Itoa(int(status))}
	}
	v3, ok5 := data.Get("result")
	if !ok5 {
		return jsonx.Value{}, UsageError{Message: "Missing relay result"}
	}
	return v3, nil
}

func relayRemote(h *Host, port uint16, token, op string, args jsonx.Value) (jsonx.Value, error) {
	if err := relayValidate(port, token); err != nil {
		return jsonx.Value{}, err
	}
	v, err := netCurl(h)
	if err != nil {
		return jsonx.Value{}, err
	}
	v2, err := relayRemoteCurl(h, v, port, token, op, args)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v2, nil
}

func relayRemoteCurl(h *Host, curl string, port uint16, token, op string, args jsonx.Value) (jsonx.Value, error) {
	if err := relayValidate(port, token); err != nil {
		return jsonx.Value{}, err
	}
	body := cockpitObject([]rt.Tuple2[string, jsonx.Value]{rt.Tuple2[string, jsonx.Value]{A: "op", B: cockpitStr(op)}, rt.Tuple2[string, jsonx.Value]{A: "args", B: args}})
	// Use stdin for both the credential and the JSON body, keeping them out of argv.
	header := jsonx.Encode("Authorization: Bearer " + token)
	payload := jsonx.Encode(body.Encode())
	config := "header = " + header + "\ndata-binary = " + payload + "\n"
	flags := []string{"-q", "--silent", "--globoff", "--proto", "=http", "--noproxy", "*", "--no-location", "--max-time", "65", "--max-filesize", "16777216", "--header", "Content-Type: application/json", "--config", "-", "--write-out", "\n%{http_code}", "http://127.0.0.1:" + strconv.Itoa(int(port)) + "/rpc"}
	bytesValue, err := ghbPipe(h, curl, flags, config, 16777220, 65000, "relay")
	if err != nil {
		return jsonx.Value{}, err
	}
	raw, err := rt.Text(bytesValue)
	if err != nil {
		return jsonx.Value{}, UsageError{Message: "Invalid relay response"}
	}
	v, err := relayResponse(raw, token)
	if err != nil {
		return jsonx.Value{}, err
	}
	return v, nil
}
