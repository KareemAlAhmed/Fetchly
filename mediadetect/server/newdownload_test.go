package server

import (
	"net/http"
	"path/filepath"
	"testing"
)

func (e *env) scanPage(t *testing.T) string {
	t.Helper()
	code, m, raw := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page"})
	if code != http.StatusOK {
		t.Fatalf("scan: %d %s", code, raw)
	}
	return m["scan_id"].(string)
}

func TestPlanSaysWhatADownloadWouldBe(t *testing.T) {
	e := newEnv(t)
	id := e.scanPage(t)
	code, m, raw := e.do("POST", "/v1/plan", map[string]any{"scan_id": id, "select": "1"})
	if code != http.StatusOK {
		t.Fatalf("plan: %d %s", code, raw)
	}
	if m["name"] != "My Clip.mp4" || m["ext"] != "mp4" || m["kind"] != "video" || m["size"].(float64) != float64(len(e.data)) || m["size_known"] != true {
		t.Errorf("plan %s", raw)
	}
}

func TestDownloadWithAChosenName(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct{ name, want string }{
		{"Holiday 2026.mp4", "Holiday 2026.mp4"},
		{"Holiday: part 2", "Holiday_ part 2.mp4"},
		{"notes.txt", "notes.txt.mp4"},
	} {
		code, d, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": e.scanPage(t), "select": "1", "name": c.name})
		if code != http.StatusAccepted {
			t.Fatalf("%q: %d %s", c.name, code, raw)
		}
		v := e.waitState(d["id"].(string), "completed")
		if got := filepath.Base(v["output"].(string)); got != c.want {
			t.Errorf("name %q saved as %q, want %q", c.name, got, c.want)
		}
	}
	if code, m, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": e.scanPage(t), "select": "1", "name": " ... "}); code != http.StatusBadRequest || errCode(m) != "bad_name" {
		t.Errorf("an empty name: %d %v", code, m)
	}
}

func TestDownloadLaterWaitsForResume(t *testing.T) {
	e := newEnv(t)
	code, d, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": e.scanPage(t), "select": "1", "paused": true})
	if code != http.StatusAccepted || d["state"] != "paused" {
		t.Fatalf("paused download: %d %s", code, raw)
	}
	id := d["id"].(string)
	if _, v, _ := e.do("GET", "/v1/downloads/"+id, nil); v["state"] != "paused" || v["can_resume"] != true {
		t.Fatalf("before resume: %v", v)
	}
	if code, _, raw := e.do("POST", "/v1/downloads/"+id+"/resume", nil); code != http.StatusAccepted {
		t.Fatalf("resume: %d %s", code, raw)
	}
	e.waitState(id, "completed")
}
