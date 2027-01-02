package dmb

import (
	"encoding/hex"
	"strings"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func ledgerUnhex(hexValue string) []byte {
	v, _ := rt.HexDecode(hexValue)
	return v
}

func ledgerReceiptPayload(job jsonx.Value, legacy bool) string {
	var fields rt.Map[string, jsonx.Value]
	for _, key := range []string{"host", "job_id", "endpoint"} {
		v, _ := job.Get(key)
		fields.Insert(key, v)
	}
	for _, key2 := range []string{"comfy_prompt_ids", "model_checkpoints", "raw_spark_outputs"} {
		value, _ := job.Get(key2)
		var v jsonx.Value
		if value.IsList() {
			v = value
		} else {
			v2, err := jsonx.Parse("[]")
			if err != nil {
				v2 = jsonx.Value{}
			}
			v = v2
		}
		fields.Insert(key2, v)
	}
	fields.Insert("studio_runner", jsonx.String(boardDisplay(job, "studio_runner", "")))
	if !legacy {
		v, ok := job.Get("producer")
		if !ok {
			v2, _ := job.Get("host")
			v = v2
		}
		fields.Insert("producer", v)
		fields.Insert("slug", jsonx.String(boardDisplay(job, "slug", "")))
		v3, ok3 := job.Get("input_refs_sha256")
		if !ok3 {
			v4, err := jsonx.Parse("{}")
			if err != nil {
				v4 = jsonx.Value{}
			}
			v3 = v4
		}
		fields.Insert("input_refs_sha256", v3)
	}
	v2, err := jsonx.Parse(jsonx.Encode(fields))
	if err != nil {
		v2 = jsonx.Value{}
	}
	return orderedJSON(v2)
}

func ledgerVerdictPayload(slug string, artifact, transcript string, renders, refs rt.Map[string, string], verdict string) string {
	body := "{\"artifact_sha256\":" + jsonx.Encode(rt.AsciiLower(artifact)) + ",\"refs_sha256\":" + jsonx.Encode(refs) + ",\"renders_sha256\":" + jsonx.Encode(renders) + ",\"slug\":" + jsonx.Encode(slug) + ",\"transcript_sha256\":" + jsonx.Encode(rt.AsciiLower(transcript)) + ",\"verdict\":" + jsonx.Encode(verdict) + "}"
	v, err := jsonx.Parse(body)
	if err != nil {
		v = jsonx.Value{}
	}
	return orderedJSON(v)
}

// Preflight the encoding at contract creation. The standard verifier checks
// prime-order membership and canonical signatures on every use.
func ledgerValidKey(hexValue string) bool {
	bytesValue := ledgerUnhex(hexValue)
	if len(bytesValue) != 32 {
		return false
	}
	bytesValue[31] = bytesValue[31] & 127
	y := hex.EncodeToString(bytesValue)
	if y == "0000000000000000000000000000000000000000000000000000000000000000" || y == "0100000000000000000000000000000000000000000000000000000000000000" || y == "26e8958fc2b227b045c3f489f2ef98f0d5dfac05d3c63339b13802886d53fc05" || y == "c7176a703d4dd84fba3c0b760d10670f2a2053fa2c39ccc64ec7fd7792ac037a" {
		return false
	}
	return bytesValue[0] < 236 || !strings.HasSuffix(y, "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff7f")
}

func ledgerVerify(key string, message, signature string) bool {
	bytesValue := ledgerUnhex(key)
	sig := ledgerUnhex(signature)
	if len(bytesValue) != 32 || len(sig) != 64 {
		return false
	}
	pk := make([]byte, 32)
	for i := range 32 {
		pk[i] = bytesValue[i]
	}
	return rt.Ed25519Verify(pk, []byte(message), sig) == true
}

func ledgerSign(seed []byte, message string) (string, error) {
	if len(seed) != 32 {
		return "", DbError{Message: "expected a 32-byte seed"}
	}
	sig := rt.Ed25519Sign(seed, rulesBytes(message))
	return hex.EncodeToString(sig), nil
}
