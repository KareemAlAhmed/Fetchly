package server

import (
	"testing"
	"time"

	"mediadetect/download"
)

// slowEnv is an env whose downloads take about a second each.
func slowEnv(t *testing.T, maxActive int) *env {
	e := newEnv(t, func(c *Config) { c.MaxActive = maxActive })
	old := download.ChunkSize
	download.ChunkSize = 32 << 10
	t.Cleanup(func() { download.ChunkSize = old })
	e.mu.Lock()
	e.delay = 40 * time.Millisecond
	e.mu.Unlock()
	return e
}

// add queues a download of the test clip and returns its id.
func (e *env) add() string {
	e.t.Helper()
	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	code, dm, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best", "conns": 1})
	if code != 202 {
		e.t.Fatalf("create: %d %s", code, raw)
	}
	return dm["id"].(string)
}

func (e *env) state(id string) string {
	e.t.Helper()
	_, m, _ := e.do("GET", "/v1/downloads/"+id, nil)
	s, _ := m["state"].(string)
	return s
}

func (e *env) countRunning() int {
	_, m, _ := e.do("GET", "/v1/downloads", nil)
	n := 0
	for _, d := range m["downloads"].([]any) {
		if d.(map[string]any)["state"] == "running" {
			n++
		}
	}
	return n
}

func TestQueueRunsOneAtATime(t *testing.T) {
	e := slowEnv(t, 1)
	a, b, c := e.add(), e.add(), e.add()

	if s := e.state(a); s != "running" {
		t.Fatalf("first download: %s, want running", s)
	}
	for _, id := range []string{b, c} {
		j := e.waitState(id, "queued")
		if j["can_resume"] != false || j["indeterminate"] != false {
			t.Errorf("queued view: %v", j)
		}
	}

	// Taking b out of the queue lets c go next.
	if code, _, raw := e.do("POST", "/v1/downloads/"+b+"/pause", nil); code != 202 {
		t.Fatalf("pause queued: %d %s", code, raw)
	}
	e.waitState(b, "paused")

	deadline := time.Now().Add(10 * time.Second)
	for e.state(c) == "queued" && time.Now().Before(deadline) {
		if n := e.countRunning(); n > 1 {
			t.Fatalf("%d downloads running with a limit of 1", n)
		}
		time.Sleep(15 * time.Millisecond)
	}
	if s := e.state(a); s != "completed" {
		t.Fatalf("c started while a was %s", s)
	}
	if j := e.waitState(c, "completed", "failed"); j["state"] != "completed" {
		t.Fatalf("c: %v", j["error"])
	}
	if s := e.state(b); s != "paused" {
		t.Fatalf("paused download started by itself: %s", s)
	}

	// Resuming b queues it, and with a free slot it runs at once.
	if code, _, raw := e.do("POST", "/v1/downloads/"+b+"/resume", nil); code != 202 {
		t.Fatalf("resume: %d %s", code, raw)
	}
	if j := e.waitState(b, "completed", "failed"); j["state"] != "completed" {
		t.Fatalf("b: %v", j["error"])
	}
}

func TestRaisingTheLimitStartsQueued(t *testing.T) {
	e := slowEnv(t, 1)
	a, b := e.add(), e.add()
	e.waitState(b, "queued")

	for _, bad := range []int{0, 17} {
		if code, m, _ := e.do("PUT", "/v1/settings", map[string]any{"max_active": bad}); code != 400 || errCode(m) != "bad_max_active" {
			t.Errorf("max_active %d: %d %v", bad, code, m)
		}
	}
	code, m, raw := e.do("PUT", "/v1/settings", map[string]any{"max_active": 2})
	if code != 200 || m["max_active"].(float64) != 2 {
		t.Fatalf("put settings: %d %s", code, raw)
	}
	if s := e.state(b); s != "running" && s != "completed" {
		t.Fatalf("b is %s after raising the limit", s)
	}
	if _, m, _ := e.do("GET", "/v1/settings", nil); m["max_active"].(float64) != 2 {
		t.Errorf("get settings: %v", m)
	}
	e.waitState(a, "completed")
	e.waitState(b, "completed")
}

func TestCancelAndDeleteQueued(t *testing.T) {
	e := slowEnv(t, 1)
	a, b, c := e.add(), e.add(), e.add()
	e.waitState(b, "queued")

	if code, _, raw := e.do("POST", "/v1/downloads/"+b+"/cancel", nil); code != 202 {
		t.Fatalf("cancel queued: %d %s", code, raw)
	}
	e.waitState(b, "cancelled")
	if code, _, raw := e.do("DELETE", "/v1/downloads/"+c, nil); code != 204 {
		t.Fatalf("delete queued: %d %s", code, raw)
	}
	if code, _, _ := e.do("GET", "/v1/downloads/"+c, nil); code != 404 {
		t.Fatal("deleted download still listed")
	}
	if code, m, _ := e.do("DELETE", "/v1/downloads/"+a, nil); code != 409 || errCode(m) != "job_active" {
		t.Errorf("delete running: %d %v", code, m)
	}
	e.waitState(a, "completed")
	if names := e.files(); len(names) != 1 {
		t.Fatalf("want only a's file, found %v", names)
	}
}

// speed_limit is set on its own, without touching max_active, and is checked.
func TestSpeedLimitSetting(t *testing.T) {
	e := slowEnv(t, 1)
	defer download.SpeedLimit.Set(0)

	for _, bad := range []int64{-1, 100} {
		if code, m, _ := e.do("PUT", "/v1/settings", map[string]any{"speed_limit": bad}); code != 400 || errCode(m) != "bad_speed_limit" {
			t.Errorf("speed_limit %d: %d %v", bad, code, m)
		}
	}
	code, m, raw := e.do("PUT", "/v1/settings", map[string]any{"speed_limit": 300 << 10})
	if code != 200 || m["speed_limit"].(float64) != 300<<10 || m["max_active"].(float64) != 1 {
		t.Fatalf("put settings: %d %s", code, raw)
	}
	if download.SpeedLimit.Get() != 300<<10 {
		t.Errorf("engine limit is %d", download.SpeedLimit.Get())
	}
	if _, m, _ := e.do("PUT", "/v1/settings", map[string]any{"speed_limit": 0}); m["speed_limit"].(float64) != 0 {
		t.Errorf("turning it off: %v", m)
	}
}

// The schedule's stop pauses what runs and marks it; its start resumes those and
// the "Download later" ones, but not a download the user paused by hand.
func TestScheduleStartsAndStopsTheQueue(t *testing.T) {
	e := slowEnv(t, 1)
	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	code, dm, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best", "conns": 1, "paused": true})
	if code != 202 || dm["later"] != true {
		t.Fatalf("download later: %d %s", code, raw)
	}
	later := dm["id"].(string)
	byHand := e.add()
	e.do("POST", "/v1/downloads/"+byHand+"/pause", nil)
	e.waitState(byHand, "paused")
	running := e.add()
	e.waitState(running, "running")

	if _, m, _ := e.do("POST", "/v1/queue/stop", nil); m["stopped"].(float64) != 1 {
		t.Fatalf("stop: %v", m)
	}
	e.waitState(running, "paused")
	if _, m, _ := e.do("GET", "/v1/downloads/"+running, nil); m["later"] != true {
		t.Errorf("a download the schedule stopped is not marked: %v", m)
	}
	if _, m, _ := e.do("GET", "/v1/downloads/"+byHand, nil); m["later"] == true {
		t.Errorf("a download paused by hand is marked: %v", m)
	}

	if _, m, _ := e.do("POST", "/v1/queue/start", nil); m["started"].(float64) != 2 {
		t.Fatalf("start: %v", m)
	}
	e.waitState(later, "completed")
	e.waitState(running, "completed")
	if s := e.state(byHand); s != "paused" {
		t.Errorf("the download paused by hand is %s", s)
	}
}
