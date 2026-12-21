package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A stream sent from the popup has a name that says nothing (".../clip.mp4", an id):
// the download is named after the browser tab.
func TestHandoffIsNamedAfterTheTab(t *testing.T) {
	e := newEnv(t)
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	sub := e.srv.hub.subscribe()
	defer e.srv.hub.unsubscribe(sub)
	send := map[string]any{
		"kind": "media", "page_url": e.media.URL + "/page", "page_title": "Night walk in Cairo",
		"items": []map[string]any{{"url": e.media.URL + "/clip.mp4", "mime": "video/mp4", "size": len(e.data)}},
	}
	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, send); code != http.StatusAccepted {
		t.Fatalf("send: %d %v", code, m)
	}
	var ev map[string]string
	select {
	case x := <-sub.ch:
		json.Unmarshal(x.data, &ev)
	case <-time.After(2 * time.Second):
		t.Fatal("the window was not told")
	}
	code, m, raw := e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil)
	if code != http.StatusOK {
		t.Fatalf("scan: %d %s", code, raw)
	}
	items, _ := m["items"].([]any)
	if len(items) == 0 || items[0].(map[string]any)["title"] != "Night walk in Cairo" {
		t.Fatalf("item title: %s", raw)
	}
	_, d, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "1"})
	j := e.waitState(d["id"].(string), "completed")
	if got := filepath.Base(j["output"].(string)); !strings.HasPrefix(got, "Night walk in Cairo") {
		t.Errorf("saved as %q", got)
	}
}
