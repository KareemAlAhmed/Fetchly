package server

import (
	"fmt"
	"strings"
	"testing"

	"mediadetect/detect"
)

// The proxy is set with PUT /v1/settings, shown without its password, refused
// when it is not a proxy address, and a dead one is named in the error.
func TestProxySetting(t *testing.T) {
	e := slowEnv(t, 1)
	defer detect.SetProxy("")

	for _, bad := range []string{"ftp://h:21", "proxy.lan", "http://h:99999"} {
		if code, m, _ := e.do("PUT", "/v1/settings", map[string]any{"proxy": bad}); code != 400 || errCode(m) != "bad_proxy" {
			t.Errorf("proxy %q: %d %v", bad, code, m)
		}
	}
	code, m, raw := e.do("PUT", "/v1/settings", map[string]any{"proxy": "socks5://me:secret@10.0.0.2:1080"})
	if code != 200 || m["proxy"] != "socks5://me@10.0.0.2:1080" || strings.Contains(raw, "secret") {
		t.Fatalf("put proxy: %d %s", code, raw)
	}
	if _, _, raw := e.do("GET", "/v1/settings", nil); strings.Contains(raw, "secret") {
		t.Errorf("settings show the password: %s", raw)
	}
	if detect.Proxy() == nil || detect.Proxy().String() != "socks5://me:secret@10.0.0.2:1080" {
		t.Errorf("engine proxy %v", detect.Proxy())
	}
	// Leaving it out keeps it.
	if _, m, _ := e.do("PUT", "/v1/settings", map[string]any{"max_active": 2}); m["proxy"] != "socks5://me@10.0.0.2:1080" {
		t.Errorf("proxy dropped: %v", m)
	}

	// Nothing listens on port 1: the scan of a site (not this computer) says the proxy failed.
	e.do("PUT", "/v1/settings", map[string]any{"proxy": "http://127.0.0.1:1"})
	code, m, raw = e.do("POST", "/v1/scan", map[string]any{"url": "http://media.test/page", "probe": false})
	said := fmt.Sprint(m["error"], m["warnings"])
	if !strings.Contains(said, "Could not get through the proxy 127.0.0.1:1") {
		t.Errorf("dead proxy: %d %s", code, raw)
	}

	if _, m, _ := e.do("PUT", "/v1/settings", map[string]any{"proxy": ""}); m["proxy"] != "" || detect.Proxy() != nil {
		t.Errorf("turning it off: %v", m)
	}
}
