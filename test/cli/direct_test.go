package main

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/jsonx"
	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Direct_DirectProviderPayloadsPreservePlainAndToolTurns(t *testing.T) {
	for _, api := range []string{"openai-completions", "openai-responses", "anthropic-messages", "google-generative-ai"} {
		plain, err := parse(directReply(api, false))
		if err != nil {
			t.Fatal(err)
		}
		tools, err := parse(directReply(api, true))
		if err != nil {
			t.Fatal(err)
		}
		var answer jsonx.Value
		var calls jsonx.Value
		switch api {
		case "openai-completions":
			v, err := firstOf(plain, "choices")
			if err != nil {
				t.Fatal(err)
			}
			msg, err := field(v, "message")
			if err != nil {
				t.Fatal(err)
			}
			v2, err := firstOf(tools, "choices")
			if err != nil {
				t.Fatal(err)
			}
			turn, err := field(v2, "message")
			if err != nil {
				t.Fatal(err)
			}
			v3, err := field(msg, "content")
			if err != nil {
				t.Fatal(err)
			}
			v4, err := field(turn, "tool_calls")
			if err != nil {
				t.Fatal(err)
			}
			answer, calls = v3, v4
		case "openai-responses":
			v5, err := firstOf(plain, "output")
			if err != nil {
				t.Fatal(err)
			}
			contentValue, err := firstOf(v5, "content")
			if err != nil {
				t.Fatal(err)
			}
			v6, err := field(contentValue, "text")
			if err != nil {
				t.Fatal(err)
			}
			v7, err := field(tools, "output")
			if err != nil {
				t.Fatal(err)
			}
			answer, calls = v6, v7
		case "anthropic-messages":
			v8, err := firstOf(plain, "content")
			if err != nil {
				t.Fatal(err)
			}
			v9, err := field(v8, "text")
			if err != nil {
				t.Fatal(err)
			}
			v10, err := field(tools, "content")
			if err != nil {
				t.Fatal(err)
			}
			answer, calls = v9, v10
		default:
			v11, err := firstOf(plain, "candidates")
			if err != nil {
				t.Fatal(err)
			}
			msg2, err := field(v11, "content")
			if err != nil {
				t.Fatal(err)
			}
			v12, err := firstOf(tools, "candidates")
			if err != nil {
				t.Fatal(err)
			}
			turn2, err := field(v12, "content")
			if err != nil {
				t.Fatal(err)
			}
			v13, err := firstOf(msg2, "parts")
			if err != nil {
				t.Fatal(err)
			}
			v14, err := field(v13, "text")
			if err != nil {
				t.Fatal(err)
			}
			v15, err := field(turn2, "parts")
			if err != nil {
				t.Fatal(err)
			}
			answer, calls = v14, v15
		}
		if !rt.Equal(answer.AsString(), new("Local answer.")) {
			t.Fatal("assert failed: !rt.Equal(answer.AsString(), new(\"Local answer.\"))")
		}
		entries, err := arrayOf(calls)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 4 {
			t.Fatal("assert failed: len(entries) != 4")
		}
		names := []string{"read_file", "glob", "grep", "read_file"}
		for i := range len(entries) {
			var call jsonx.Value
			switch api {
			case "openai-completions":
				v16, err := field(entries[i], "function")
				if err != nil {
					t.Fatal(err)
				}
				call = v16
			case "google-generative-ai":
				v17, err := field(entries[i], "functionCall")
				if err != nil {
					t.Fatal(err)
				}
				call = v17
			default:
				call = entries[i]
			}
			v18, err := field(call, "name")
			if err != nil {
				t.Fatal(err)
			}
			if !rt.Equal(v18.AsString(), new(names[i])) {
				t.Fatal("assert failed: !rt.Equal(v18.AsString(), new(names[i]))")
			}
		}
		expected := []string{"purple marker", "notes.txt", "notes.txt:2:purple marker", "ERROR: path ../outside-fixture.txt rejected: outside repository"}
		var request jsonx.Value
		if api == "openai-completions" {
			v16, err := parse(`{"messages":[{"role":"tool","content":"purple marker"},{"role":"tool","content":"notes.txt"},{"role":"tool","content":"notes.txt:2:purple marker"},{"role":"tool","content":"ERROR: path ../outside-fixture.txt rejected: outside repository"}]}`)
			if err != nil {
				t.Fatal(err)
			}
			request = v16
		} else if api == "openai-responses" {
			v16, err := parse(`{"input":[{"role":"system","content":"Read"},{"type":"function_call_output","output":"purple marker"},{"type":"function_call_output","output":"notes.txt"},{"type":"function_call_output","output":"notes.txt:2:purple marker"},{"type":"function_call_output","output":"ERROR: path ../outside-fixture.txt rejected: outside repository"}]}`)
			if err != nil {
				t.Fatal(err)
			}
			request = v16
		} else if api == "anthropic-messages" {
			v16, err := parse(`{"messages":[{"role":"user","content":"Read"},{"role":"user","content":[{"type":"tool_result","content":"purple marker"},{"type":"tool_result","content":"notes.txt"},{"type":"tool_result","content":"notes.txt:2:purple marker"},{"type":"tool_result","content":"ERROR: path ../outside-fixture.txt rejected: outside repository"}]}]}`)
			if err != nil {
				t.Fatal(err)
			}
			request = v16
		} else {
			v16, err := parse(`{"contents":[{"parts":[{"functionResponse":{"response":{"result":"purple marker"}}},{"functionResponse":{"response":{"result":"notes.txt"}}},{"functionResponse":{"response":{"result":"notes.txt:2:purple marker"}}},{"functionResponse":{"response":{"result":"ERROR: path ../outside-fixture.txt rejected: outside repository"}}}]}]}`)
			if err != nil {
				t.Fatal(err)
			}
			request = v16
		}
		v17, err := directOutputs(api, request)
		if err != nil {
			t.Fatal(err)
		}
		if !rt.Equal(v17, expected) {
			t.Fatal("assert failed: !rt.Equal(v17, expected)")
		}
	}
}
