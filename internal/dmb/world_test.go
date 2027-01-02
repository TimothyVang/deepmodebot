package dmb

import (
	"strings"
	"testing"
)

func Test_World_GoodSettingsAreReadAndGetTheirDefaults(t *testing.T) {
	settings, err := worldParse(`{"slots":2,"port":4100,"start":"serve {port}","ready":"http://127.0.0.1:{port}/up"}`)
	if err != nil {
		if !false {
			t.Fatal("assert failed: !false")
		}
		return
	}
	if !(settings.Slots == 2 && settings.Port == 4100 && settings.ReadySeconds == 60 && !settings.Live && settings.Reset == nil) {
		t.Fatal("assert failed: !(settings.Slots == 2 && settings.Port == 4100 && settings.ReadySeconds == 60 && !settings.Live && settings.Reset == nil)")
	}
}

func Test_World_SettingsThatCannotWorkAreRefusedWithTheReason(t *testing.T) {
	if worldRefusal(`{"slots":0,"port":4100,"start":"serve {port}"}`) != "slots must be at least 1" {
		t.Fatal("assert failed: worldRefusal(`{\"slots\":0,\"port\":4100,\"start\":\"serve {port}\"}`) != \"slots must be at least 1\"")
	}
	if !strings.HasPrefix(worldRefusal(`{"slots":1,"port":80,"start":"serve {port}"}`), "the ports") {
		t.Fatal("assert failed: !strings.HasPrefix(worldRefusal(`{\"slots\":1,\"port\":80,\"start\":\"serve {port}\"}`), \"the ports\")")
	}
	if !strings.HasPrefix(worldRefusal(`{"slots":2,"port":65535,"start":"serve {port}"}`), "the ports") {
		t.Fatal("assert failed: !strings.HasPrefix(worldRefusal(`{\"slots\":2,\"port\":65535,\"start\":\"serve {port}\"}`), \"the ports\")")
	}
	if !strings.HasPrefix(worldRefusal(`{"slots":2,"port":4100,"start":"serve"}`), "start must contain") {
		t.Fatal("assert failed: !strings.HasPrefix(worldRefusal(`{\"slots\":2,\"port\":4100,\"start\":\"serve\"}`), \"start must contain\")")
	}
	if !strings.HasPrefix(worldRefusal(`{"slots":1,"port":4100,"start":"serve","ready":"http://example.com/"}`), "ready must be") {
		t.Fatal("assert failed: !strings.HasPrefix(worldRefusal(`{\"slots\":1,\"port\":4100,\"start\":\"serve\",\"ready\":\"http://example.com/\"}`), \"ready must be\")")
	}
	if !strings.HasPrefix(worldRefusal(`{"slot":1,"port":4100,"start":"serve"}`), "unknown field `slot`") {
		t.Fatal("assert failed: !strings.HasPrefix(worldRefusal(`{\"slot\":1,\"port\":4100,\"start\":\"serve\"}`), \"unknown field `slot`\")")
	}
	if worldRefusal(`{"port":4100,"start":"serve"}`) != "missing field `slots`" {
		t.Fatal("assert failed: worldRefusal(`{\"port\":4100,\"start\":\"serve\"}`) != \"missing field `slots`\"")
	}
}

func Test_World_OnlyAddressesOnThisMachineAreProbed(t *testing.T) {
	found := worldAddress("http://localhost:4100/up?x=1")
	if !(found != nil && *found == "/up?x=1") {
		t.Fatal("assert failed: !(found != nil && *found == \"/up?x=1\")")
	}
	found2 := worldAddress("http://127.0.0.1:{port}")
	if !(found2 != nil && *found2 == "/") {
		t.Fatal("assert failed: !(found2 != nil && *found2 == \"/\")")
	}
	if !(worldAddress("https://127.0.0.1/") == nil && worldAddress("http://127.0.0.1.example.com/") == nil) {
		t.Fatal("assert failed: !(worldAddress(\"https://127.0.0.1/\") == nil && worldAddress(\"http://127.0.0.1.example.com/\") == nil)")
	}
}
