package dmb

import (
	"testing"

	"github.com/TimothyVang/deepmodebot/internal/rt"
)

func Test_Scrape_MetadataRequestsStayOnApprovedHostsWithLocalAccessOptIn(t *testing.T) {
	v, err := ytOrigin("https://www.youtube.com/watch?v=abc", false)
	if err != nil {
		t.Fatal(err)
	}
	if v != "www.youtube.com" {
		t.Fatal("assert failed: v != \"www.youtube.com\"")
	}
	v2, err := ytOrigin("http://[::1]:8010/tab", true)
	if err != nil {
		t.Fatal(err)
	}
	if v2 != "[::1]" {
		t.Fatal("assert failed: v2 != \"[::1]\"")
	}
	for _, url := range []string{"http://localhost/", "https://youtube.com.invalid/", "http://youtube.com/", "https://youtube.com@elsewhere.test/", "https://youtube.com:65536/"} {
		if rt.Try(ytOrigin(url, false)).Err == nil {
			t.Fatal("assert failed: rt.Try(ytOrigin(url, false)).Err == nil")
		}
	}
}
