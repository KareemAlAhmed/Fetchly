package server

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// A file of the same name already in the folder: a number, a replacement, or a question.
func TestOnExists(t *testing.T) {
	e := newEnv(t)
	old := filepath.Join(e.outDir, "Clip.mp4")
	if err := os.WriteFile(old, []byte("old file"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := func(mode string) (int, map[string]any) {
		code, m, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": e.scanPage(t), "select": "1", "name": "Clip", "on_exists": mode})
		return code, m
	}

	if code, m := start("ask"); code != http.StatusConflict || errCode(m) != "file_exists" {
		t.Fatalf("ask: %d %v, want 409 file_exists", code, m)
	}
	if code, m := start("sometimes"); code != http.StatusBadRequest || errCode(m) != "bad_on_exists" {
		t.Fatalf("bad mode: %d %v", code, m)
	}

	code, m := start("rename")
	if code != http.StatusAccepted {
		t.Fatalf("rename: %d %v", code, m)
	}
	j := e.waitState(m["id"].(string), "completed")
	if got := filepath.Base(j["output"].(string)); got != "Clip (1).mp4" {
		t.Errorf("rename saved as %q", got)
	}
	if b, _ := os.ReadFile(old); string(b) != "old file" {
		t.Error("rename touched the old file")
	}

	code, m = start("overwrite")
	if code != http.StatusAccepted {
		t.Fatalf("overwrite: %d %v", code, m)
	}
	j = e.waitState(m["id"].(string), "completed")
	if j["output"] != old || j["name"] != "Clip.mp4" {
		t.Errorf("overwrite: output %v name %v, want %s", j["output"], j["name"], old)
	}
	if b, _ := os.ReadFile(old); !bytes.Equal(b, e.data) {
		t.Error("overwrite left the old content")
	}
	if _, err := os.Stat(filepath.Join(e.outDir, "Clip (2).mp4")); !os.IsNotExist(err) {
		t.Error("overwrite left the numbered copy behind")
	}

	// The old file came from a download still in the list: overwrite replaces it all the same.
	code, m = start("overwrite")
	if code != http.StatusAccepted {
		t.Fatalf("overwrite again: %d %v", code, m)
	}
	if j = e.waitState(m["id"].(string), "completed"); j["output"] != old {
		t.Errorf("second overwrite saved as %v", j["output"])
	}

	// Nothing there yet: ask just downloads.
	os.Remove(old)
	os.Remove(filepath.Join(e.outDir, "Clip (1).mp4"))
	e.do("DELETE", "/v1/downloads", nil)
	if code, m := start("ask"); code != http.StatusAccepted {
		t.Fatalf("ask with a free name: %d %v", code, m)
	}
}
