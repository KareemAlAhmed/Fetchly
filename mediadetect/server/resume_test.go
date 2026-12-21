package server

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediadetect/download"
)

// slowDownload starts a download of the test clip in small, slow chunks and
// returns its id once some bytes have arrived.
func (e *env) slowDownload() string {
	e.t.Helper()
	old := download.ChunkSize
	download.ChunkSize = 32 << 10
	e.t.Cleanup(func() { download.ChunkSize = old })
	e.mu.Lock()
	e.delay = 60 * time.Millisecond
	e.mu.Unlock()

	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	code, dm, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best", "conns": 1})
	if code != 202 {
		e.t.Fatalf("create: %d %s", code, raw)
	}
	id := dm["id"].(string)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, j, _ := e.do("GET", "/v1/downloads/"+id, nil)
		if d, _ := j["overall_done"].(float64); d > 0 {
			return id
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("no bytes arrived")
	return ""
}

func (e *env) fast() {
	e.mu.Lock()
	e.delay = 0
	e.mu.Unlock()
}

func (e *env) files() []string {
	ents, _ := os.ReadDir(e.outDir)
	var names []string
	for _, f := range ents {
		names = append(names, f.Name())
	}
	return names
}

func (e *env) checkOutput(j map[string]any) {
	e.t.Helper()
	got, err := os.ReadFile(j["output"].(string))
	if err != nil {
		e.t.Fatal(err)
	}
	if !bytes.Equal(got, e.data) {
		e.t.Fatal("saved file differs from the source")
	}
	if names := e.files(); len(names) != 1 {
		e.t.Fatalf("want only the saved file, found %v", names)
	}
}

func TestPauseResume(t *testing.T) {
	e := newEnv(t)
	id := e.slowDownload()

	if code, _, raw := e.do("POST", "/v1/downloads/"+id+"/pause", nil); code != 202 {
		t.Fatalf("pause: %d %s", code, raw)
	}
	j := e.waitState(id, "paused", "completed", "failed", "cancelled")
	if j["state"] != "paused" || j["can_resume"] != true {
		t.Fatalf("after pause: state %v can_resume %v", j["state"], j["can_resume"])
	}
	if j["overall_done"].(float64) <= 0 {
		t.Error("paused download shows no progress")
	}
	if len(e.files()) == 0 {
		t.Fatal("pause threw the partial file away")
	}
	if code, m, _ := e.do("POST", "/v1/downloads/"+id+"/pause", nil); code != 409 || errCode(m) != "job_not_running" {
		t.Errorf("second pause: %d %v", code, m)
	}

	e.fast()
	if code, _, raw := e.do("POST", "/v1/downloads/"+id+"/resume", nil); code != 202 {
		t.Fatalf("resume: %d %s", code, raw)
	}
	j = e.waitState(id, "completed", "failed", "cancelled")
	if j["state"] != "completed" {
		t.Fatalf("state %v: %v", j["state"], j["error"])
	}
	e.checkOutput(j)
	if code, m, _ := e.do("POST", "/v1/downloads/"+id+"/resume", nil); code != 409 || errCode(m) != "job_not_resumable" {
		t.Errorf("resume of a completed download: %d %v", code, m)
	}
}

func TestCancelPausedRemovesTemps(t *testing.T) {
	e := newEnv(t)
	id := e.slowDownload()
	e.do("POST", "/v1/downloads/"+id+"/pause", nil)
	e.waitState(id, "paused")

	if code, _, raw := e.do("POST", "/v1/downloads/"+id+"/cancel", nil); code != 202 {
		t.Fatalf("cancel: %d %s", code, raw)
	}
	if j := e.waitState(id, "cancelled"); j["can_resume"] != false {
		t.Error("a cancelled download claims it can resume")
	}
	if names := e.files(); len(names) != 0 {
		t.Fatalf("temp files left behind: %v", names)
	}
}

func TestDeletePausedRemovesTemps(t *testing.T) {
	e := newEnv(t)
	id := e.slowDownload()
	e.do("POST", "/v1/downloads/"+id+"/pause", nil)
	e.waitState(id, "paused")
	if code, _, raw := e.do("DELETE", "/v1/downloads/"+id, nil); code != 204 {
		t.Fatalf("delete: %d %s", code, raw)
	}
	if names := e.files(); len(names) != 0 {
		t.Fatalf("temp files left behind: %v", names)
	}
}

func TestDownloadsSurviveRestart(t *testing.T) {
	stateDir := t.TempDir()
	e := newEnv(t, func(c *Config) { c.StateDir = stateDir })

	// One finished download, and one still running when the engine stops.
	e.fast()
	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	_, dm, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best"})
	doneID := dm["id"].(string)
	first := e.waitState(doneID, "completed", "failed")
	if first["state"] != "completed" {
		t.Fatalf("first download: %v", first["error"])
	}
	firstOut := first["output"].(string)
	pausedID := e.slowDownload()
	e.do("POST", "/v1/downloads/"+pausedID+"/pause", nil)
	e.waitState(pausedID, "paused")
	id := e.slowDownload()

	e.restart()
	e.fast()

	if j := e.waitState(doneID, "completed"); j["output"] != firstOut {
		t.Errorf("completed download lost its output: %v", j["output"])
	}
	// The download that was running when the engine stopped carries on by itself.
	j := e.waitState(id, "completed", "failed")
	if j["state"] != "completed" {
		t.Fatalf("interrupted download: %v %v", j["state"], j["error"])
	}
	got, _ := os.ReadFile(j["output"].(string))
	if !bytes.Equal(got, e.data) {
		t.Fatal("continued file differs from the source")
	}
	// The paused one stays paused, with its progress.
	p := e.waitState(pausedID, "paused")
	if p["can_resume"] != true || p["overall_done"].(float64) <= 0 {
		t.Fatalf("restored paused download: can_resume %v done %v", p["can_resume"], p["overall_done"])
	}

	// A new download must not take the paused one's file name.
	_, m, _ = e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	_, dm, _ = e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best"})
	third := e.waitState(dm["id"].(string), "completed", "failed")
	if third["output"] == firstOut || third["output"] == j["output"] {
		t.Fatal("new download overwrote an earlier one")
	}
	if third["file_name"] == p["file_name"] {
		t.Fatalf("new download reused the paused download's name %v", p["file_name"])
	}

	if code, _, raw := e.do("POST", "/v1/downloads/"+pausedID+"/resume", nil); code != 202 {
		t.Fatalf("resume: %d %s", code, raw)
	}
	p = e.waitState(pausedID, "completed", "failed")
	if p["state"] != "completed" {
		t.Fatalf("resumed download: %v", p["error"])
	}
	got, _ = os.ReadFile(p["output"].(string))
	if !bytes.Equal(got, e.data) {
		t.Fatal("resumed file differs from the source")
	}
	if fi, err := os.Stat(filepath.Join(stateDir, jobsFile)); err != nil {
		t.Fatal(err)
	} else if fi.Size() == 0 {
		t.Fatal("empty jobs file")
	}
	if names := e.files(); len(names) != 4 {
		t.Fatalf("want 4 saved files and no temps, found %v", names)
	}
}

func TestDamagedJobsFileIsSetAside(t *testing.T) {
	stateDir := t.TempDir()
	os.WriteFile(filepath.Join(stateDir, jobsFile), []byte("{not json"), 0o600)
	e := newEnv(t, func(c *Config) { c.StateDir = stateDir })
	if _, m, _ := e.do("GET", "/v1/downloads", nil); len(m["downloads"].([]any)) != 0 {
		t.Fatal("expected an empty list")
	}
	if _, err := os.Stat(filepath.Join(stateDir, jobsFile+".bad")); err != nil {
		t.Fatal("damaged file not kept aside")
	}
}
