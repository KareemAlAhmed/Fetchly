package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mediadetect/detect"
	"mediadetect/download"
	"mediadetect/plugins"
)

type env struct {
	t      *testing.T
	api    *httptest.Server
	srv    *Server
	media  *httptest.Server
	data   []byte
	outDir string
	cfg    Config

	mu      sync.Mutex
	cookies []string // Cookie headers the media server saw
	delay   time.Duration
	sig     string // when set, /clip.mp4 needs ?sig=<this> (a signed link) and /page links to it
	gone    bool   // /page no longer has the video
	dead    string // links signed with this answer 503: the server behind them stopped serving
	served  int64  // body bytes of ranged clip requests, leaving out the probe
}

func newEnv(t *testing.T, mods ...func(*Config)) *env {
	oldDelay, oldStall := download.RetryDelay, download.StallAfter
	download.RetryDelay = 5 * time.Millisecond // failures in these tests should not take half a minute
	download.StallAfter = 500 * time.Millisecond
	t.Cleanup(func() { download.RetryDelay, download.StallAfter = oldDelay, oldStall })
	t.Helper()
	e := &env{t: t, outDir: t.TempDir()}
	e.data = make([]byte, 600<<10)
	rand.Read(e.data)

	mux := http.NewServeMux()
	mux.HandleFunc("/clip.mp4", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		e.cookies = append(e.cookies, r.Header.Get("Cookie"))
		d := e.delay
		sig, dead := e.sig, e.dead
		e.mu.Unlock()
		if dead != "" && r.URL.Query().Get("sig") == dead {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		if sig != "" && r.URL.Query().Get("sig") != sig {
			http.Error(w, "link expired", http.StatusForbidden)
			return
		}
		if d > 0 && r.Header.Get("Range") != "bytes=0-0" {
			time.Sleep(d)
		}
		w.Header().Set("Content-Type", "video/mp4")
		cw := &countWriter{ResponseWriter: w}
		http.ServeContent(cw, r, "clip.mp4", time.Time{}, bytes.NewReader(e.data))
		if rg := r.Header.Get("Range"); rg != "" && rg != "bytes=0-0" {
			e.mu.Lock()
			e.served += cw.n
			e.mu.Unlock()
		}
	})
	mux.HandleFunc("/page", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		e.mu.Lock()
		sig, gone := e.sig, e.gone
		e.mu.Unlock()
		src := "/clip.mp4"
		if sig != "" {
			src += "?sig=" + sig
		}
		if gone {
			fmt.Fprint(w, `<html><title>My Clip</title><p>removed</p></html>`)
			return
		}
		fmt.Fprintf(w, `<html><title>My Clip</title><video src="%s"></video></html>`, src)
	})
	e.media = httptest.NewServer(mux)
	t.Cleanup(e.media.Close)

	e.cfg = Config{
		Token: "secret", DefaultOutDir: e.outDir, Conns: 1,
		Detectors: []detect.Detector{plugins.Sniffed{}, plugins.HTMLTags{}, plugins.Direct{}},
	}
	for _, m := range mods {
		m(&e.cfg)
	}
	e.start()
	return e
}

// start runs a server with e.cfg (again, for restart tests).
func (e *env) start() {
	t := e.t
	srv, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	api := httptest.NewServer(srv.Handler())
	e.srv, e.api = srv, api
	t.Cleanup(func() { api.Close(); srv.Close() })
}

// restart stops the engine the way the app does at exit, and starts a new one.
func (e *env) restart() {
	e.api.Close()
	e.srv.Close()
	e.start()
}

func (e *env) do(method, path string, body any, mod ...func(*http.Request)) (int, map[string]any, string) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.api.URL+path, rd)
	req.Header.Set("Authorization", "Bearer secret")
	for _, m := range mod {
		m(req)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	json.Unmarshal(raw, &m)
	return resp.StatusCode, m, string(raw)
}

func errCode(m map[string]any) string {
	if em, ok := m["error"].(map[string]any); ok {
		s, _ := em["code"].(string)
		return s
	}
	return ""
}

func (e *env) waitState(id string, want ...string) map[string]any {
	e.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, m, _ := e.do("GET", "/v1/downloads/"+id, nil)
		st, _ := m["state"].(string)
		for _, w := range want {
			if st == w {
				return m
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("download %s never reached %v", id, want)
	return nil
}

func TestAuthAndGuard(t *testing.T) {
	e := newEnv(t)

	if code, m, _ := e.do("GET", "/v1/health", nil, func(r *http.Request) { r.Header.Del("Authorization") }); code != 401 || errCode(m) != "unauthorized" {
		t.Errorf("no token: %d %v", code, m)
	}
	if code, _, _ := e.do("GET", "/v1/health", nil, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }); code != 401 {
		t.Errorf("wrong token: %d", code)
	}
	if code, m, _ := e.do("GET", "/v1/health", nil, func(r *http.Request) { r.Host = "evil.example" }); code != 403 || errCode(m) != "forbidden_host" {
		t.Errorf("bad host: %d %v", code, m)
	}
	if code, m, _ := e.do("GET", "/v1/health", nil, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }); code != 403 || errCode(m) != "forbidden_origin" {
		t.Errorf("origin: %d %v", code, m)
	}
	// Every endpoint is guarded, including unknown paths and the event stream.
	for _, p := range []string{"/v1/downloads", "/v1/events", "/nope"} {
		if code, _, _ := e.do("GET", p, nil, func(r *http.Request) { r.Header.Del("Authorization") }); code != 401 {
			t.Errorf("%s without token: %d", p, code)
		}
	}
	code, m, _ := e.do("GET", "/v1/health", nil)
	if code != 200 || m["ok"] != true {
		t.Errorf("health: %d %v", code, m)
	}
}

func TestScanDownloadFlow(t *testing.T) {
	e := newEnv(t)

	code, m, raw := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page"})
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	if strings.Contains(raw, "clip.mp4") { // the page URL the caller sent is echoed; the media URL must not be
		t.Errorf("scan response leaks the media URL: %s", raw)
	}
	if m["count"].(float64) < 1 {
		t.Fatalf("nothing found: %s", raw)
	}
	scanID := m["scan_id"].(string)

	code, m, raw = e.do("POST", "/v1/downloads", map[string]any{"scan_id": scanID, "select": "best"})
	if code != 202 {
		t.Fatalf("download: %d %s", code, raw)
	}
	id := m["id"].(string)
	done := e.waitState(id, "completed", "failed")
	if done["state"] != "completed" {
		t.Fatalf("job: %v", done)
	}
	out := done["output"].(string)
	got, err := os.ReadFile(out)
	if err != nil || !bytes.Equal(got, e.data) {
		t.Fatalf("output wrong: err=%v len=%d", err, len(got))
	}
	if filepath.Dir(out) != e.outDir || !strings.HasPrefix(filepath.Base(out), "My Clip") {
		t.Errorf("unexpected output path %s", out)
	}
	if done["size"].(float64) != float64(len(e.data)) {
		t.Errorf("size %v", done["size"])
	}
	if done["overall_total"].(float64) != float64(len(e.data)) || done["overall_done"] != done["overall_total"] || done["percent"].(float64) != 100 {
		t.Errorf("completed totals wrong: %v", done)
	}

	_, list, _ := e.do("GET", "/v1/downloads", nil)
	if n := len(list["downloads"].([]any)); n != 1 {
		t.Errorf("list has %d jobs", n)
	}
	if code, _, _ := e.do("DELETE", "/v1/downloads/"+id, nil); code != 204 {
		t.Errorf("delete: %d", code)
	}
	if code, m, _ := e.do("GET", "/v1/downloads/"+id, nil); code != 404 || errCode(m) != "job_not_found" {
		t.Errorf("after delete: %d %v", code, m)
	}
}

func TestObservedPageKeepsCookiesOnServer(t *testing.T) {
	e := newEnv(t)
	body := map[string]any{
		"url":   "https://site.example/watch",
		"probe": false,
		"page": map[string]any{
			"body": "<title>Watch</title>", "content_type": "text/html",
			"observed": []map[string]any{{
				"url": e.media.URL + "/clip.mp4", "mime": "video/mp4", "size": len(e.data),
				"headers": map[string]string{"Cookie": "sid=abc123"},
			}},
		},
	}
	code, m, raw := e.do("POST", "/v1/scan", body)
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	if strings.Contains(raw, "abc123") || strings.Contains(raw, "sid=") {
		t.Errorf("cookie leaked to the UI: %s", raw)
	}
	_, dm, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "1"})
	e.waitState(dm["id"].(string), "completed")

	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.cookies) == 0 {
		t.Fatal("media server saw no requests")
	}
	for _, c := range e.cookies {
		if c != "sid=abc123" {
			t.Errorf("download did not replay the cookie, got %q", c)
		}
	}
}

func TestCancelCleansUp(t *testing.T) {
	old := download.ChunkSize
	download.ChunkSize = 32 << 10
	t.Cleanup(func() { download.ChunkSize = old })

	e := newEnv(t)
	e.delay = 80 * time.Millisecond

	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	_, dm, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best", "conns": 1})
	id := dm["id"].(string)

	// Wait until some bytes have arrived, then cancel.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		_, j, _ := e.do("GET", "/v1/downloads/"+id, nil)
		if j["done"].(float64) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if code, _, raw := e.do("POST", "/v1/downloads/"+id+"/cancel", nil); code != 202 {
		t.Fatalf("cancel: %d %s", code, raw)
	}
	j := e.waitState(id, "cancelled", "completed", "failed")
	if j["state"] != "cancelled" {
		t.Fatalf("state %v", j["state"])
	}
	if code, m, _ := e.do("POST", "/v1/downloads/"+id+"/cancel", nil); code != 409 || errCode(m) != "job_not_running" {
		t.Errorf("second cancel: %d %v", code, m)
	}
	if files, _ := os.ReadDir(e.outDir); len(files) != 0 {
		var names []string
		for _, f := range files {
			names = append(names, f.Name())
		}
		t.Errorf("temp files left behind: %v", names)
	}
}

func TestRequestValidation(t *testing.T) {
	e := newEnv(t)
	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	sid := m["scan_id"]

	cases := []struct {
		name string
		path string
		body any
		code int
		err  string
	}{
		{"bad url", "/v1/scan", map[string]any{"url": "file:///etc/passwd"}, 400, "bad_url"},
		{"empty url", "/v1/scan", map[string]any{}, 400, "bad_url"},
		{"unknown scan", "/v1/downloads", map[string]any{"scan_id": "zzz", "select": "best"}, 404, "scan_not_found"},
		{"relative out_dir", "/v1/downloads", map[string]any{"scan_id": sid, "select": "best", "out_dir": "../x"}, 400, "bad_out_dir"},
		{"bad selection", "/v1/downloads", map[string]any{"scan_id": sid, "select": "99"}, 400, "bad_selection"},
		{"bad engine", "/v1/downloads", map[string]any{"scan_id": sid, "select": "best", "engine": "x"}, 400, "bad_engine"},
		{"bad conns", "/v1/downloads", map[string]any{"scan_id": sid, "select": "best", "conns": 99}, 400, "bad_conns"},
	}
	for _, c := range cases {
		code, m, raw := e.do("POST", c.path, c.body)
		if code != c.code || errCode(m) != c.err {
			t.Errorf("%s: got %d %s, want %d %s", c.name, code, raw, c.code, c.err)
		}
	}
	if code, m, _ := e.do("POST", "/v1/scan", nil, func(r *http.Request) { r.Body = io.NopCloser(strings.NewReader("{oops")) }); code != 400 || errCode(m) != "bad_request" {
		t.Errorf("bad json: %d %v", code, m)
	}
}

func TestErrorsNeverContainURLs(t *testing.T) {
	e := newEnv(t)
	// A page whose media link is dead at download time: the failure message
	// comes from Go's HTTP errors, which embed the URL.
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL + "/gone.mp4"
	dead.Close()
	body := map[string]any{
		"url": "https://site.example/", "probe": false,
		"page": map[string]any{"body": "<title>x</title>", "observed": []map[string]any{{"url": deadURL, "mime": "video/mp4"}}},
	}
	_, m, _ := e.do("POST", "/v1/scan", body)
	_, dm, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "1"})
	j := e.waitState(dm["id"].(string), "failed", "completed")
	if j["state"] != "failed" {
		t.Fatalf("expected failure, got %v", j["state"])
	}
	raw, _ := json.Marshal(j)
	if strings.Contains(string(raw), "http://") || strings.Contains(string(raw), "gone.mp4") {
		t.Errorf("job leaks a URL: %s", raw)
	}
	if errCode(j) != "download_failed" {
		t.Errorf("error code %q", errCode(j))
	}
}

func TestEventsStream(t *testing.T) {
	e := newEnv(t)

	req, _ := http.NewRequest("GET", e.api.URL+"/v1/events", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}

	type ev struct{ name, data string }
	events := make(chan ev, 64)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		var cur ev
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				cur.name = line[7:]
			case strings.HasPrefix(line, "data: "):
				cur.data = line[6:]
			case line == "":
				if cur.name != "" {
					events <- cur
				}
				cur = ev{}
			}
		}
		close(events)
	}()
	next := func() ev {
		select {
		case v := <-events:
			return v
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for an event")
			return ev{}
		}
	}

	if first := next(); first.name != "snapshot" {
		t.Fatalf("first event %q, want snapshot", first.name)
	}
	_, m, _ := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "best"})

	var sawStart, sawDone bool
	for !sawDone {
		v := next()
		if v.name != "job" && v.name != "progress" {
			continue
		}
		var j map[string]any
		json.Unmarshal([]byte(v.data), &j)
		switch j["state"] {
		case "running":
			sawStart = true
		case "completed":
			sawDone = true
		case "failed":
			t.Fatalf("failed: %s", v.data)
		}
	}
	if !sawStart {
		t.Error("never saw the running state")
	}

	// A late subscriber starts from a snapshot that already contains the finished job.
	req2, _ := http.NewRequest("GET", e.api.URL+"/v1/events", nil)
	req2.Header.Set("Authorization", "Bearer secret")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	buf := make([]byte, 4096)
	n, _ := resp2.Body.Read(buf)
	if s := string(buf[:n]); !strings.Contains(s, "event: snapshot") || !strings.Contains(s, `"completed"`) {
		t.Errorf("late snapshot: %s", s)
	}
}

func TestSlowSubscriberGetsResync(t *testing.T) {
	h := newHub()
	sub := h.subscribe()
	for i := 0; i < 300; i++ { // far more than the buffer, with nobody reading
		h.publish("progress", map[string]int{"i": i})
	}
	if !sub.lagged.Load() {
		t.Fatal("subscriber should be marked lagged")
	}
	if len(sub.ch) != cap(sub.ch) {
		t.Errorf("buffer should be full, has %d", len(sub.ch))
	}
}

func TestListenRefusesNonLoopback(t *testing.T) {
	for _, a := range []string{"0.0.0.0:0", "192.168.1.5:0", "example.com:80"} {
		if ln, err := Listen(a); err == nil {
			ln.Close()
			t.Errorf("Listen(%q) should be refused", a)
		}
	}
	for _, a := range []string{"", "127.0.0.1:0", "localhost:0", "[::1]:0"} {
		ln, err := Listen(a)
		if err != nil {
			if a == "[::1]:0" {
				continue // no IPv6 on this machine
			}
			t.Errorf("Listen(%q): %v", a, err)
			continue
		}
		ln.Close()
	}
}

func TestShutdownEndpointStopsServe(t *testing.T) {
	srv, err := New(Config{Token: "t", DefaultOutDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	ln, _ := Listen("")
	done := make(chan error, 1)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	go func() { done <- srv.Serve(ctx, ln) }()

	req, _ := http.NewRequest("POST", "http://"+ln.Addr().String()+"/v1/shutdown", nil)
	req.Header.Set("Authorization", "Bearer t")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop")
	}
}

func TestRedact(t *testing.T) {
	in := `Get "https://cdn.example/v/abc?sig=SECRET&exp=1": dial tcp: refused; also http://x.y/z`
	out := redact(in)
	if strings.Contains(out, "SECRET") || strings.Contains(out, "cdn.example") || strings.Contains(out, "x.y") {
		t.Errorf("not redacted: %s", out)
	}
	if !strings.Contains(out, "dial tcp: refused") {
		t.Errorf("lost the useful part: %s", out)
	}
}

func TestOneStepDownloadReportsSpeedAndPercent(t *testing.T) {
	old := download.ChunkSize
	download.ChunkSize = 32 << 10
	t.Cleanup(func() { download.ChunkSize = old })

	e := newEnv(t)
	e.delay = 40 * time.Millisecond

	// Just a link: no separate scan call, no select.
	code, m, raw := e.do("POST", "/v1/downloads", map[string]any{"url": e.media.URL + "/page"})
	if code != 202 {
		t.Fatalf("download: %d %s", code, raw)
	}
	if m["state"] != "running" || m["file_name"] == "" || m["last_try"] == nil {
		t.Errorf("first view incomplete: %v", m)
	}
	id := m["id"].(string)

	var sawSpeed, sawMid bool
	var lastPct float64
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		_, j, _ := e.do("GET", "/v1/downloads/"+id, nil)
		pct := j["percent"].(float64)
		if pct < lastPct {
			t.Fatalf("percent went backwards: %v -> %v", lastPct, pct)
		}
		lastPct = pct
		if j["state"] == "running" {
			if j["speed"].(float64) > 0 {
				sawSpeed = true
			}
			if pct > 0 && pct < 100 && j["overall_total"].(float64) == float64(len(e.data)) {
				sawMid = true
			}
		}
		if j["state"] == "completed" {
			if pct != 100 || j["done"] == nil {
				t.Errorf("completed view: %v", j)
			}
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !sawSpeed {
		t.Error("never saw a non-zero speed while running")
	}
	if !sawMid {
		t.Error("never saw an in-between percent with a known total")
	}
}

func TestOneStepNothingFound(t *testing.T) {
	e := newEnv(t)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<html><title>no media</title></html>")
	}))
	defer plain.Close()
	code, m, raw := e.do("POST", "/v1/downloads", map[string]any{"url": plain.URL})
	if code != 422 || errCode(m) != "nothing_found" {
		t.Errorf("got %d %s", code, raw)
	}
}

func TestHasAudioFlag(t *testing.T) {
	body := func(items []detect.MediaItem) []itemView {
		sc := &scan{res: detect.TidyResult{Items: items}}
		raw, _ := json.Marshal(scanView(sc, time.Hour)["items"])
		var out []itemView
		json.Unmarshal(raw, &out)
		return out
	}
	got := body([]detect.MediaItem{
		{Kind: detect.KindVideo, Variants: []detect.Variant{{Label: "720p", VideoOnly: true}, {Label: "360p"}}},
		{Kind: detect.KindAudio, Variants: []detect.Variant{{Label: "130kbps"}}},
	})
	if got[0].Variants[0].HasAudio || !got[0].Variants[1].HasAudio || !got[1].Variants[0].HasAudio {
		t.Errorf("has_audio wrong: %+v", got)
	}
}

type failingDetector struct{}

func (failingDetector) Name() string  { return "fake" }
func (failingDetector) Priority() int { return 1 }
func (failingDetector) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	c.Log("[fake] failed: Get \"https://cdn.example/x?sig=SECRET\": boom")
	c.Log("[fake] all fine")
	return nil, nil
}

func TestScanReportsPluginProblemsAsWarnings(t *testing.T) {
	e := newEnv(t)
	e.srv.dets = append(e.srv.dets, failingDetector{})
	code, m, raw := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page", "probe": false})
	if code != 200 {
		t.Fatalf("scan: %d %s", code, raw)
	}
	ws, _ := m["warnings"].([]any)
	if len(ws) != 1 || !strings.Contains(ws[0].(string), "boom") {
		t.Fatalf("warnings: %v", m["warnings"])
	}
	if strings.Contains(raw, "SECRET") || strings.Contains(raw, "cdn.example") {
		t.Errorf("warning leaks a URL: %s", raw)
	}
}

func TestScanTTLIsConfigurable(t *testing.T) {
	srv, err := New(Config{Token: "t", DefaultOutDir: t.TempDir(), ScanTTL: 90 * time.Second, MaxScans: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	now := time.Now()
	srv.scans.nowFn = func() time.Time { return now }
	a := &scan{}
	srv.scans.add(a)
	if srv.scans.get(a.id) == nil {
		t.Fatal("fresh scan should exist")
	}
	now = now.Add(89 * time.Second)
	if srv.scans.get(a.id) == nil {
		t.Error("scan should still be valid just before the TTL")
	}
	now = now.Add(2 * time.Second)
	if srv.scans.get(a.id) != nil {
		t.Error("scan should have expired after 90s")
	}

	// MaxScans: the oldest is evicted first.
	b, c, d := &scan{}, &scan{}, &scan{}
	for _, s := range []*scan{b, c, d} {
		now = now.Add(time.Second)
		srv.scans.add(s)
	}
	if srv.scans.get(b.id) != nil || srv.scans.get(c.id) == nil || srv.scans.get(d.id) == nil {
		t.Error("with MaxScans=2 only the two newest should remain")
	}
}

type countWriter struct {
	http.ResponseWriter
	n int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}
