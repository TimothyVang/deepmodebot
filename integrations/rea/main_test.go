package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLocalArtifact(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "approved")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside.bin")
	if err := os.WriteFile(outside, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"../outside.bin", outside, "https://example.invalid/artifact", ".", "missing.bin", "artifact.exe:stream"} {
		if path, err := localArtifact(root, name); err == nil {
			t.Errorf("accepted %q as %q", name, path)
		}
	}
	t.Run("escaping symlink", func(t *testing.T) {
		if err := os.Symlink(outside, filepath.Join(root, "link.bin")); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
		if path, err := localArtifact(root, "link.bin"); err == nil {
			t.Fatalf("accepted escaping link as %q", path)
		}
	})
}

func TestLiveMCP(t *testing.T) {
	entry := os.Getenv("DMB_TEST_REA_ENTRY")
	if entry == "" {
		t.Skip("set DMB_TEST_REA_ENTRY to run with the real REA provider")
	}
	root := t.TempDir()
	name := "build & report.exe"
	src := filepath.Join(root, "fixture.go")
	if err := os.WriteFile(src, []byte("package main\nimport \"fmt\"\nfunc main(){ fmt.Println(\"metadata fixture\") }\n"), 0600); err != nil {
		t.Fatal(err)
	}
	fixture := exec.Command("go", "build", "-o", filepath.Join(root, name), src)
	fixture.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := fixture.CombinedOutput(); err != nil {
		t.Fatalf("build artifact: %v\n%s", err, out)
	}
	call := func(tool, path string) message {
		return message{"name": tool, "arguments": message{"path": path}}
	}
	var input bytes.Buffer
	enc := json.NewEncoder(&input)
	send := func(id int, method string, params any) {
		req := message{"jsonrpc": "2.0", "method": method}
		if id != 0 {
			req["id"] = id
		}
		if params != nil {
			req["params"] = params
		}
		if err := enc.Encode(req); err != nil {
			t.Fatal(err)
		}
	}
	send(1, "initialize", message{"protocolVersion": "2025-06-18", "capabilities": message{}, "clientInfo": message{"name": "live-test", "version": "1"}})
	send(0, "notifications/initialized", nil)
	send(2, "tools/list", nil)
	send(3, "tools/call", call("inspect_go_binary", name))
	send(4, "tools/call", call("inspect_pe_imports", name))
	send(5, "tools/call", call("inspect_native_exports", name))
	send(6, "tools/call", call("inspect_go_binary", "../outside.exe"))
	send(7, "tools/call", call("inspect_go_binary", "https://example.invalid/artifact"))
	send(8, "tools/call", call("inspect_go_binary", "."))
	send(9, "tools/call", message{"name": "inspect_go_binary", "arguments": message{"path": name, "flag": "--help"}})
	send(10, "tools/call", call("open_binary", name))
	send(11, "tools/call", call("inspect_go_binary", "fixture.go"))

	cmd := exec.Command("go", "run", ".", "-root", root, "-rea-entry", entry)
	cmd.Stdin = &input
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("launch MCP server: %v\n%s", err, &stderr)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	type response struct {
		ID     int
		Result struct {
			ProtocolVersion string
			Tools           []tool
			IsError         bool
			Content         []struct{ Text string }
		}
		Error struct{ Code int }
	}
	next := func(id int) response {
		var r response
		if err := dec.Decode(&r); err != nil || r.ID != id {
			t.Fatalf("response %d: id=%d err=%v", id, r.ID, err)
		}
		return r
	}
	if got := next(1).Result.ProtocolVersion; got != "2025-06-18" {
		t.Fatalf("unexpected negotiated protocol %q", got)
	}
	var names []string
	for _, t := range next(2).Result.Tools {
		names = append(names, t.Name)
	}
	if want := []string{"inspect_go_binary", "inspect_pe_imports", "inspect_native_exports"}; !slices.Equal(names, want) {
		t.Fatalf("tools/list = %v, want %v", names, want)
	}
	for i, want := range []struct{ operation, field string }{
		{"inspect_go_binary", "build_info"}, {"inspect_pe_imports", "imports"}, {"inspect_native_exports", "exports"},
	} {
		r := next(3 + i)
		if r.Result.IsError || len(r.Result.Content) != 1 {
			t.Fatalf("%s: %+v", want.operation, r)
		}
		prefix, body, found := strings.Cut(r.Result.Content[0].Text, "\n")
		var evidence struct {
			OK   bool
			Data struct {
				Operation string
				Result    map[string]json.RawMessage `json:"normalized_result"`
			}
		}
		if !found || !strings.Contains(prefix, "Untrusted") || json.Unmarshal([]byte(body), &evidence) != nil ||
			!evidence.OK || evidence.Data.Operation != want.operation || evidence.Data.Result[want.field] == nil {
			t.Fatalf("invalid %s evidence: %.500s", want.operation, body)
		}
		if want.field == "build_info" && !bytes.Contains(evidence.Data.Result[want.field], []byte("command-line-arguments")) {
			t.Fatalf("Go build info does not identify the fixture: %s", evidence.Data.Result[want.field])
		}
		if want.field == "imports" && !strings.Contains(strings.ToLower(string(evidence.Data.Result[want.field])), "kernel32.dll") {
			t.Fatalf("PE imports do not identify kernel32: %.500s", evidence.Data.Result[want.field])
		}
		t.Logf("%s: verified %s in real REA evidence", want.operation, want.field)
	}
	for _, id := range []int{6, 7, 8} {
		if r := next(id); !r.Result.IsError {
			t.Fatalf("unsafe path in request %d was accepted: %+v", id, r)
		}
	}
	for _, id := range []int{9, 10} {
		if r := next(id); r.Error.Code != -32602 {
			t.Fatalf("unsupported request %d was accepted: %+v", id, r)
		}
	}
	if r := next(11); !r.Result.IsError {
		t.Fatalf("provider failure was not surfaced: %+v", r)
	}
	if err := dec.Decode(new(json.RawMessage)); err != io.EOF {
		t.Fatalf("unexpected extra response: %v", err)
	}
}
