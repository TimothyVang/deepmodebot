package dmb

import (
	"strings"
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_HTTPBridge_StudioMCPDiscoveryRespectsSourceOrderAndOmitsEnvironmentValuesAndRecursiveServers(t *testing.T) {
	h := &Host{}
	h.Fs = sys.NewMemFs()
	if err := h.Fs.MakeDirAll("/home/.omp/agent"); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.omp/agent/mcp.json", `{"mcpServers":{"demo":{"command":"demo-a","env":{"EXAMPLE":"hidden"}},"skip":{"command":"DMB-Studio.exe"}}}`); err != nil {
		t.Fatal(err)
	}
	if err := h.Fs.WriteText("/home/.claude.json", `{"mcpServers":{"demo":{"command":"demo-b"},"deepmode-studio":{"command":"dmb"},"empty":{"url":"example"}}}`); err != nil {
		t.Fatal(err)
	}
	configs := bridgeDiscover(h, "/home")
	if configs.Len() != 1 {
		t.Fatal("assert failed: configs.Len() != 1")
	}
	v, ok := configs.GetClone("demo")
	if !ok {
		t.Fatal(rt.NotFound{})
	}
	v2, ok2 := v.Env.Get("EXAMPLE")
	if !ok2 {
		t.Fatal(rt.NotFound{})
	}
	if v2 != "hidden" {
		t.Fatal("assert failed: v2 != \"hidden\"")
	}
	body := bridgeList(configs)
	if !(!strings.Contains(body, "hidden") && strings.Contains(body, "demo-a") && strings.Contains(body, "omp")) {
		t.Fatal("assert failed: !(!strings.Contains(body, \"hidden\") && strings.Contains(body, \"demo-a\") && strings.Contains(body, \"omp\"))")
	}
}
