package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The activity log tells what happened and which action in the app asked for it.
func TestActivityLog(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "logs", "activity.log")
	e := newEnv(t, func(c *Config) { c.ActivityLog = logPath })

	sid := e.scanPage(t)
	post := func(method, path string, body any, action string) int {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(method, e.api.URL+path, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer secret")
		req.Header.Set("Content-Type", "application/json")
		if action != "" {
			req.Header.Set(originHeader, action)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.NewDecoder(resp.Body).Decode(&m)
		resp.Body.Close()
		if id, ok := m["id"].(string); ok {
			sid = id
		}
		return resp.StatusCode
	}
	if c := post("POST", "/v1/downloads", map[string]any{"scan_id": sid, "select": "1", "name": "Logged clip"}, "New download: Download (Enter key)"); c != http.StatusAccepted {
		t.Fatalf("create: %d", c)
	}
	id := sid
	e.waitState(id, "completed")
	post("DELETE", "/v1/downloads/"+id, nil, "")

	b, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	for _, want := range []string{
		"engine dev started",
		"scanned 127.0.0.1",
		"POST /v1/downloads, by: New download: Download (Enter key)",
		`added download ` + id + ` "Logged clip.mp4"`,
		`started download ` + id,
		`download ` + id + ` "Logged clip.mp4": completed`,
		"DELETE /v1/downloads/" + id + ", by: no action named",
		`removed download ` + id,
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q\n%s", want, log)
		}
	}
	if strings.Contains(log, "secret") || strings.Contains(log, "/clip.mp4") {
		t.Errorf("log holds a token or a full link:\n%s", log)
	}
}

func TestActivityLogRotates(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.log")
	a, err := openActivityLog(p)
	if err != nil {
		t.Fatal(err)
	}
	line := strings.Repeat("x", 1000)
	for i := 0; i < 2200; i++ {
		a.write(line)
	}
	a.close()
	cur, _ := os.Stat(p)
	old, err := os.Stat(p + ".old")
	if err != nil || old.Size() < activityMax || cur.Size() >= activityMax {
		t.Fatalf("rotation: old %v %v, current %d", old, err, cur.Size())
	}
}
