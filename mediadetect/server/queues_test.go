package server

import (
	"testing"
	"time"
)

// addTo queues a download of the test clip in queue q and returns its id.
func (e *env) addTo(q string) string {
	e.t.Helper()
	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	code, dm, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best", "conns": 1, "queue": q})
	if code != 202 {
		e.t.Fatalf("create in %q: %d %s", q, code, raw)
	}
	if dm["queue"] != q && !(q == "" && dm["queue"] == "main") {
		e.t.Fatalf("created in queue %v, want %q", dm["queue"], q)
	}
	return dm["id"].(string)
}

func (e *env) newQueue(name string, max int) string {
	e.t.Helper()
	code, m, raw := e.do("POST", "/v1/queues", map[string]any{"name": name, "max": max})
	if code != 201 {
		e.t.Fatalf("create queue: %d %s", code, raw)
	}
	if m["running"] != false || m["max"].(float64) != float64(max) {
		e.t.Fatalf("new queue: %v", m)
	}
	return m["id"].(string)
}

func (e *env) queueByID(id string) map[string]any {
	e.t.Helper()
	_, m, _ := e.do("GET", "/v1/queues", nil)
	for _, q := range m["queues"].([]any) {
		if q.(map[string]any)["id"] == id {
			return q.(map[string]any)
		}
	}
	return nil
}

func TestQueueStartsInOrderWithItsOwnLimit(t *testing.T) {
	e := slowEnv(t, 1)
	q := e.newQueue("  Night   list ", 2)
	if got := e.queueByID(q)["name"]; got != "Night list" {
		t.Errorf("name %q", got)
	}
	a, b, c := e.addTo(q), e.addTo(q), e.addTo(q)

	// A stopped queue holds its downloads.
	time.Sleep(100 * time.Millisecond)
	for _, id := range []string{a, b, c} {
		if s := e.state(id); s != "queued" {
			t.Fatalf("%s is %s in a stopped queue", id, s)
		}
	}
	// The main queue is not held up by it, and its own limit is separate.
	m := e.add()
	if s := e.state(m); s != "running" {
		t.Fatalf("main download: %s", s)
	}

	if code, v, raw := e.do("POST", "/v1/queues/"+q+"/start", nil); code != 200 || v["running"] != true {
		t.Fatalf("start: %d %s", code, raw)
	}
	// Two at once, the first two added; c waits for a slot.
	if e.state(a) != "running" || e.state(b) != "running" {
		t.Fatalf("a %s, b %s after start", e.state(a), e.state(b))
	}
	if s := e.state(c); s != "queued" {
		t.Fatalf("c is %s with a limit of 2", s)
	}
	deadline := time.Now().Add(15 * time.Second)
	for e.state(c) == "queued" && time.Now().Before(deadline) {
		if v := e.queueByID(q); v["active"].(float64) > 2 {
			t.Fatalf("%v running with a limit of 2", v["active"])
		}
		time.Sleep(15 * time.Millisecond)
	}
	if e.state(a) != "completed" && e.state(b) != "completed" {
		t.Fatal("c started before a slot was free")
	}
	for _, id := range []string{a, b, c, m} {
		if j := e.waitState(id, "completed", "failed"); j["state"] != "completed" {
			t.Fatalf("%s: %v", id, j["error"])
		}
	}
}

func TestStoppingAQueueSendsItsDownloadsBack(t *testing.T) {
	e := slowEnv(t, 1)
	q := e.newQueue("Q", 1)
	e.do("POST", "/v1/queues/"+q+"/start", nil)
	a, b := e.addTo(q), e.addTo(q)
	e.waitState(a, "running")

	if code, _, raw := e.do("POST", "/v1/queues/"+q+"/stop", nil); code != 200 {
		t.Fatalf("stop: %d %s", code, raw)
	}
	e.waitState(a, "queued")
	time.Sleep(100 * time.Millisecond)
	if e.state(a) != "queued" || e.state(b) != "queued" {
		t.Fatalf("after stop: a %s, b %s", e.state(a), e.state(b))
	}
	// Start again: a keeps its place at the front.
	e.do("POST", "/v1/queues/"+q+"/start", nil)
	if e.state(a) != "running" || e.state(b) != "queued" {
		t.Fatalf("after restart: a %s, b %s", e.state(a), e.state(b))
	}
	e.waitState(b, "completed")
	if s := e.state(a); s != "completed" {
		t.Fatalf("a: %s", s)
	}
}

func TestQueueRulesAndDelete(t *testing.T) {
	e := slowEnv(t, 1)
	// The main queue: renamable, not stoppable, not deletable, its limit is the setting.
	if code, m, _ := e.do("PATCH", "/v1/queues/main", map[string]any{"name": "Everything"}); code != 200 || m["name"] != "Everything" || m["builtin"] != true {
		t.Fatalf("rename main: %d %v", code, m)
	}
	for _, c := range []struct{ method, path string }{{"POST", "/v1/queues/main/stop"}, {"DELETE", "/v1/queues/main"}} {
		if code, m, _ := e.do(c.method, c.path, nil); code != 409 || errCode(m) != "builtin_queue" {
			t.Errorf("%s %s: %d %v", c.method, c.path, code, m)
		}
	}
	if code, m, _ := e.do("PATCH", "/v1/queues/main", map[string]any{"max": 4}); code != 409 {
		t.Errorf("main max: %d %v", code, m)
	}
	for _, body := range []map[string]any{{"name": "  "}, {"name": "x", "max": 0}, {"name": "x", "max": 17}} {
		if code, m, _ := e.do("POST", "/v1/queues", body); code != 400 {
			t.Errorf("create %v: %d %v", body, code, m)
		}
	}
	if code, m, _ := e.do("POST", "/v1/downloads", map[string]any{"url": e.media.URL + "/page", "queue": "nope"}); code != 400 || errCode(m) != "queue_not_found" {
		t.Errorf("unknown queue: %d %v", code, m)
	}
	if code, _, _ := e.do("PATCH", "/v1/queues/nope", map[string]any{"name": "x"}); code != 404 {
		t.Errorf("patch unknown: %d", code)
	}

	q := e.newQueue("Q", 1)
	if code, m, _ := e.do("PATCH", "/v1/queues/"+q, map[string]any{"name": "Renamed", "max": 3}); code != 200 || m["name"] != "Renamed" || m["max"].(float64) != 3 {
		t.Fatalf("patch: %d %v", code, m)
	}
	a := e.addTo(q)
	// Moving to another queue, and back.
	if code, m, _ := e.do("POST", "/v1/downloads/"+a+"/queue", map[string]any{"queue": "main"}); code != 200 || m["queue"] != "main" {
		t.Fatalf("move to main: %d %v", code, m)
	}
	e.waitState(a, "running", "completed") // main runs
	b := e.addTo(q)
	// Deleting the queue moves its downloads to the main one, where they run.
	if code, m, _ := e.do("DELETE", "/v1/queues/"+q, nil); code != 200 || m["moved"].(float64) != 1 {
		t.Fatalf("delete: %d %v", code, m)
	}
	if e.queueByID(q) != nil {
		t.Fatal("queue still listed")
	}
	e.waitState(b, "completed")
	_, m, _ := e.do("GET", "/v1/downloads/"+b, nil)
	if m["queue"] != "main" {
		t.Fatalf("b's queue: %v", m["queue"])
	}
}

func TestQueuesAreSaved(t *testing.T) {
	stateDir := t.TempDir()
	e := newEnv(t, func(c *Config) { c.StateDir = stateDir; c.MaxActive = 1 })
	q := e.newQueue("Kept", 2)
	e.do("PATCH", "/v1/queues/main", map[string]any{"name": "All"})
	e.do("POST", "/v1/queues/"+q+"/start", nil)
	e.do("POST", "/v1/queues/"+q+"/stop", nil)
	a := e.addTo(q)
	e.restart()

	v := e.queueByID(q)
	if v == nil || v["name"] != "Kept" || v["max"].(float64) != 2 || v["running"] != false || v["waiting"].(float64) != 1 {
		t.Fatalf("after restart: %v", v)
	}
	if e.queueByID("main")["name"] != "All" {
		t.Error("main's name not kept")
	}
	_, m, _ := e.do("GET", "/v1/downloads/"+a, nil)
	if m["queue"] != q || m["state"] != "queued" {
		t.Fatalf("download after restart: %v %v", m["queue"], m["state"])
	}
}
