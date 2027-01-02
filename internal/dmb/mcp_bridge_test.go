package dmb

import (
	"slices"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_McpBridge_MCPBridgeScrubsInheritedCredentialsAndOverlaysExplicitConfiguration(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	h.Env.Set("DMB_STUDIO_TOKEN", "discard")
	h.Env.Set("GITHUB_TOKEN", "discard")
	h.Env.Set("EXAMPLE", "old")
	h.Env.Set("OTHER", "keep")
	cfg, err := jsonx.Decode[BridgeServer](`{"env":{"EXAMPLE":"new"}} `)
	if err != nil {
		t.Fatal(err)
	}
	vars, err := bridgeEnv(h, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !(slices.Contains(vars, "EXAMPLE=new") && slices.Contains(vars, "OTHER=keep")) {
		t.Fatal("assert failed: !(slices.Contains(vars, \"EXAMPLE=new\") && slices.Contains(vars, \"OTHER=keep\"))")
	}
	if !(!slices.Contains(vars, "EXAMPLE=old") && !slices.Contains(vars, "DMB_STUDIO_TOKEN=discard") && !slices.Contains(vars, "GITHUB_TOKEN=discard")) {
		t.Fatal("assert failed: !(!slices.Contains(vars, \"EXAMPLE=old\") && !slices.Contains(vars, \"DMB_STUDIO_TOKEN=discard\") && !slices.Contains(vars, \"GITHUB_TOKEN=discard\"))")
	}
}

func Test_McpBridge_MCPBridgeFramesTheInitializedNotificationAndCallInTheNegotiatedFormat(t *testing.T) {
	initial, err := jsonx.Parse(bridgeInitialize())
	if err != nil {
		t.Fatal(err)
	}
	if bridgeID(initial) != "1" {
		t.Fatal("assert failed: bridgeID(initial) != \"1\"")
	}
	v, ok := initial.Get("method")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	if !rt.Equal(v.AsString(), new("initialize")) {
		t.Fatal("assert failed: !rt.Equal(v.AsString(), new(\"initialize\"))")
	}
	v2, err := jsonx.Parse(`{"id":"2"}`)
	if err != nil {
		t.Fatal(err)
	}
	if bridgeID(v2) != "2" {
		t.Fatal("assert failed: bridgeID(v2) != \"2\"")
	}
	for _, headers := range []bool{true, false} {
		reader := FrameReader{Chunk: []byte(nil)}
		v3, err := jsonx.Parse(`{"name":"example"}`)
		if err != nil {
			t.Fatal(err)
		}
		reader.Chunk = append(reader.Chunk, []byte(bridgeStdioRequest("tools/call", v3, headers))...)
		state := FrameState{Data: []byte(nil)}
		v4, err := consumeFrame(&reader, &state, false, maxStdioFrameBytes)
		if err != nil {
			t.Fatal(err)
		}
		if v4 == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		if v4.Headers != headers {
			t.Fatal("assert failed: v4.Headers != headers")
		}
		v5, err := jsonx.Parse(v4.Raw)
		if err != nil {
			t.Fatal(err)
		}
		v6, ok2 := v5.Get("method")
		if !ok2 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v6.AsString(), new("notifications/initialized")) {
			t.Fatal("assert failed: !rt.Equal(v6.AsString(), new(\"notifications/initialized\"))")
		}
		state = FrameState{Data: []byte(nil)}
		v7, err := consumeFrame(&reader, &state, false, maxStdioFrameBytes)
		if err != nil {
			t.Fatal(err)
		}
		if v7 == nil {
			if !false {
				t.Fatal("assert failed: !false")
			}
			return
		}
		call, err := jsonx.Parse(v7.Raw)
		if err != nil {
			t.Fatal(err)
		}
		if !(v7.Headers == headers && bridgeID(call) == "2") {
			t.Fatal("assert failed: !(v7.Headers == headers && bridgeID(call) == \"2\")")
		}
		v8, ok3 := call.Get("params")
		if !ok3 {
			t.Fatal(rt.NotFound{})
		}
		v9, ok4 := v8.Get("name")
		if !ok4 {
			t.Fatal(rt.NotFound{})
		}
		if !rt.Equal(v9.AsString(), new("example")) {
			t.Fatal("assert failed: !rt.Equal(v9.AsString(), new(\"example\"))")
		}
		if reader.Offset != len(reader.Chunk) {
			t.Fatal("assert failed: reader.Offset != len(reader.Chunk)")
		}
	}
}
