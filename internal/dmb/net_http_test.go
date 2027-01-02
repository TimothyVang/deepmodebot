package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
	"github.com/TimothyVang/deepmodebot/internal/sys"
)

func Test_NetHTTP_ResearchRequestsConstrainHostsSchemesPortsAndResolvedIPs(t *testing.T) {
	h := &Host{}
	h.Env = sys.NewEnv()
	for _, url := range []string{"http://api.github.com", "https://api.github.com:444", "http://127.0.0.1", "https://user@github.com", "https://github.com.example"} {
		if rt.Try(netTarget(h, url)).Err == nil {
			t.Fatal("assert failed: rt.Try(netTarget(h, url)).Err == nil")
		}
	}
	v, err := netValidateEgressURL(h, "https://API.GITHUB.COM:443")
	if err != nil {
		t.Fatal(err)
	}
	if v != "https://api.github.com/" {
		t.Fatal("assert failed: v != \"https://api.github.com/\"")
	}
	h.Env.Set("DMB_ALLOW_LOCAL_API_BASE", "1")
	v2, err := netTarget(h, "http://[::1]:2000")
	if err != nil {
		t.Fatal(err)
	}
	if !v2.Local {
		t.Fatal("assert failed: !v2.Local")
	}
	for _, ip := range []string{"127.0.0.1", "100.64.0.2", "192.168.0.1", "169.254.1.2", "::1", "::ffff:127.0.0.1", "2001:db8::1"} {
		if netPublicIP(ip) {
			t.Fatal("assert failed: netPublicIP(ip)")
		}
	}
	if !(netPublicIP("8.8.8.8") && netPublicIP("2606:4700:4700::1111")) {
		t.Fatal("assert failed: !(netPublicIP(\"8.8.8.8\") && netPublicIP(\"2606:4700:4700::1111\"))")
	}
}
