package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mediadetect/detect"
)

const extOrigin = "chrome-extension://" + ExtensionID

// browserPost sends body to the browser port with the given Origin (and the
// extension header unless noHeader).
func browserPost(t *testing.T, base, path, origin string, noHeader bool, body any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", base+path, bytes.NewReader(b))
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if !noHeader {
		req.Header.Set("X-Fetchly-Extension", "1")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var m map[string]any
	json.Unmarshal(raw, &m)
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("%s answered with CORS headers", path)
	}
	return resp.StatusCode, m
}

func TestBrowserPortOnlyServesTheExtension(t *testing.T) {
	e := newEnv(t)
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()

	cases := []struct {
		name     string
		origin   string
		noHeader bool
		want     int
	}{
		{"a web page", "https://evil.example", false, http.StatusForbidden},
		{"another extension", "chrome-extension://abcdefghijklmnopabcdefghijklmnop", false, http.StatusForbidden},
		{"no origin", "", false, http.StatusForbidden},
		{"our extension without the header", extOrigin, true, http.StatusForbidden},
		{"our extension", extOrigin, false, http.StatusOK},
	}
	for _, c := range cases {
		if code, _ := browserPost(t, bp.URL, "/browser/v1/hello", c.origin, c.noHeader, map[string]any{}); code != c.want {
			t.Errorf("%s: status %d, want %d", c.name, code, c.want)
		}
	}
	// GET (a page's <img> or link) is never served.
	req, _ := http.NewRequest("GET", bp.URL+"/browser/v1/hello", nil)
	req.Header.Set("Origin", extOrigin)
	req.Header.Set("X-Fetchly-Extension", "1")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET answered %v %v", resp.StatusCode, err)
	}
	// A rebound DNS name is refused.
	req, _ = http.NewRequest("POST", bp.URL+"/browser/v1/hello", strings.NewReader("{}"))
	req.Host = "evil.example"
	req.Header.Set("Origin", extOrigin)
	req.Header.Set("X-Fetchly-Extension", "1")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign Host answered %v %v", resp.StatusCode, err)
	}
}

func TestBrowserHandsAFileToTheWindow(t *testing.T) {
	e := newEnv(t)
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	clip := e.media.URL + "/clip.mp4"
	send := map[string]any{
		"kind": "media", "page_url": e.media.URL + "/page", "page_title": "My Clip",
		"items": []map[string]any{{"url": clip, "mime": "video/mp4", "size": len(e.data),
			"headers": map[string]string{"Cookie": "sid=abc", "Referer": e.media.URL + "/page"}}},
	}

	// No window open: the extension is told so.
	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, send); code != http.StatusServiceUnavailable || errCode(m) != "no_window" {
		t.Fatalf("no window: status %d %v", code, m)
	}

	sub := e.srv.hub.subscribe() // the window
	defer e.srv.hub.unsubscribe(sub)
	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, send); code != http.StatusAccepted {
		t.Fatalf("send: status %d %v", code, m)
	}
	var ev map[string]string
	select {
	case x := <-sub.ch:
		if x.name != "browser" {
			t.Fatalf("event %q, want browser", x.name)
		}
		json.Unmarshal(x.data, &ev)
	case <-time.After(2 * time.Second):
		t.Fatal("the window was not told")
	}
	if ev["kind"] != "media" || ev["title"] != "My Clip" || ev["id"] == "" {
		t.Fatalf("event %v", ev)
	}

	// The window scans it (once) and downloads it with the browser's cookie.
	code, m, raw := e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil)
	if code != http.StatusOK {
		t.Fatalf("scan: %d %s", code, raw)
	}
	if items, _ := m["items"].([]any); len(items) == 0 {
		t.Fatalf("scan found nothing: %s", raw)
	}
	if code, _, _ := e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil); code != http.StatusNotFound {
		t.Errorf("second scan of the same handoff: %d, want 404", code)
	}
	code, d, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": m["scan_id"], "select": "1"})
	if code != http.StatusAccepted && code != http.StatusOK && code != http.StatusCreated {
		t.Fatalf("download: %d %s", code, raw)
	}
	e.waitState(d["id"].(string), "completed")
	e.mu.Lock()
	defer e.mu.Unlock()
	found := false
	for _, c := range e.cookies {
		found = found || c == "sid=abc"
	}
	if !found {
		t.Errorf("the browser's cookie was not sent: %q", e.cookies)
	}
}

func TestBrowserRefusesWhatCannotBeFetched(t *testing.T) {
	e := newEnv(t)
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	sub := e.srv.hub.subscribe()
	defer e.srv.hub.unsubscribe(sub)
	for name, send := range map[string]map[string]any{
		"blob link": {"kind": "media", "page_url": "https://site.example/", "items": []map[string]any{{"url": "blob:https://site.example/1"}}},
		"no items":  {"kind": "download", "page_url": "https://site.example/"},
		"bad kind":  {"kind": "run", "page_url": "https://site.example/"},
		"file page": {"kind": "page", "page_url": "file:///C:/Windows/win.ini"},
	} {
		if code, _ := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, send); code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, code)
		}
	}
}

// A download the browser was about to make is listed by the name the browser
// gave it, whatever kind of file it is (page scans list media only).
func TestBrowserDownloadIsListedByItsName(t *testing.T) {
	e := newEnv(t)
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	sub := e.srv.hub.subscribe()
	defer e.srv.hub.unsubscribe(sub)
	send := map[string]any{
		"kind": "download", "page_url": e.media.URL + "/page",
		"items": []map[string]any{{"url": e.media.URL + "/clip.mp4?id=5", "mime": "application/octet-stream", "filename": `C:\Users\me\Downloads\Annual Report.pdf`}},
	}
	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, send); code != http.StatusAccepted {
		t.Fatalf("send: %d %v", code, m)
	}
	var ev map[string]string
	json.Unmarshal((<-sub.ch).data, &ev)
	code, m, raw := e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil)
	if code != http.StatusOK {
		t.Fatalf("scan: %d %s", code, raw)
	}
	items, _ := m["items"].([]any)
	found := false
	for _, x := range items {
		it := x.(map[string]any)
		if it["kind"] == "document" && it["title"] == "Annual Report" {
			found = true
		}
	}
	if !found {
		t.Errorf("no document titled Annual Report: %s", raw)
	}
}

// A browser download is checked before the browser lets go of it: Fetchly asks for it
// with the browser's headers, and a link that works only in the browser is refused (so
// the extension gives the download back to the browser). What the server says names it.
func TestBrowserDownloadIsCheckedFirst(t *testing.T) {
	e := newEnv(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/get":
			if r.Header.Get("Cookie") != "sid=abc" || r.Header.Get("Range") != "bytes=0-0" {
				http.Error(w, "no", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/pdf")
			w.Header().Set("Content-Disposition", `attachment; filename="x.pdf"; filename*=UTF-8''R%C3%A9sum%C3%A9%202026.pdf`)
			w.Header().Set("Content-Range", "bytes 0-0/12345")
			w.WriteHeader(http.StatusPartialContent)
			w.Write([]byte("%"))
		case "/login":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte("<html>Sign in</html>"))
		case "/posted":
			http.Error(w, "use POST", http.StatusMethodNotAllowed)
		}
	}))
	defer site.Close()
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	sub := e.srv.hub.subscribe()
	defer e.srv.hub.unsubscribe(sub)
	dl := func(url, mime string, headers map[string]string) map[string]any {
		return map[string]any{"kind": "download", "page_url": site.URL + "/page",
			"items": []map[string]any{{"url": url, "mime": mime, "headers": headers}}}
	}

	for name, send := range map[string]map[string]any{
		"without the browser's cookie": dl(site.URL+"/get", "application/pdf", nil),
		"a sign-in page for a file":    dl(site.URL+"/login", "application/pdf", map[string]string{"Cookie": "sid=abc"}),
		"a link only a form can get":   dl(site.URL+"/posted", "", nil),
	} {
		if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, send); code != http.StatusUnprocessableEntity || errCode(m) != "not_fetchable" {
			t.Errorf("%s: %d %v, want 422 not_fetchable", name, code, m)
		}
	}
	select {
	case x := <-sub.ch:
		t.Fatalf("a refused download reached the window: %s", x.data)
	default:
	}

	// A web page the browser itself was saving is fine.
	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, dl(site.URL+"/login", "text/html", nil)); code != http.StatusAccepted {
		t.Errorf("saving a page: %d %v", code, m)
	} else {
		<-sub.ch
	}

	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, dl(site.URL+"/get", "", map[string]string{"Cookie": "sid=abc"})); code != http.StatusAccepted {
		t.Fatalf("send: %d %v", code, m)
	}
	var ev map[string]string
	json.Unmarshal((<-sub.ch).data, &ev)
	code, m, raw := e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil)
	if code != http.StatusOK {
		t.Fatalf("scan: %d %s", code, raw)
	}
	items, _ := m["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items: %s", raw)
	}
	it := items[0].(map[string]any)
	if it["kind"] != "document" || it["title"] != "Résumé 2026" || !strings.Contains(string(raw), "12345") {
		t.Errorf("not named, typed and sized from the server's answer: %s", raw)
	}
}

// The popup asks for a page to be looked up ahead of time; the hand-off that
// follows (and the same link pasted into the window) take that scan instead of
// running their own.
func TestBrowserPrefetchIsReusedByTheHandoff(t *testing.T) {
	e := newEnv(t)
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	page := e.media.URL + "/page"

	// Without a prefetch, every scan is a new one.
	_, a, _ := e.do("POST", "/v1/scan", map[string]any{"url": page})
	_, b, _ := e.do("POST", "/v1/scan", map[string]any{"url": page})
	if a["scan_id"] == b["scan_id"] {
		t.Fatal("two plain scans shared a scan id")
	}

	if code, m := browserPost(t, bp.URL, "/browser/v1/prefetch", extOrigin, false, map[string]any{"page_url": page}); code != http.StatusAccepted || m["ok"] != true {
		t.Fatalf("prefetch: %d %v", code, m)
	}
	// A web page cannot start one.
	if code, _ := browserPost(t, bp.URL, "/browser/v1/prefetch", "https://evil.example", false, map[string]any{"page_url": page}); code != http.StatusForbidden {
		t.Fatalf("prefetch from a web page: %d", code)
	}

	sub := e.srv.hub.subscribe() // the window
	defer e.srv.hub.unsubscribe(sub)
	if code, m := browserPost(t, bp.URL, "/browser/v1/send", extOrigin, false, map[string]any{"kind": "page", "page_url": page, "page_title": "My Clip"}); code != http.StatusAccepted {
		t.Fatalf("send: %d %v", code, m)
	}
	var ev map[string]string
	select {
	case x := <-sub.ch:
		json.Unmarshal(x.data, &ev)
	case <-time.After(2 * time.Second):
		t.Fatal("the window was not told")
	}
	code, h, raw := e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil)
	if code != http.StatusOK {
		t.Fatalf("hand-off scan: %d %s", code, raw)
	}
	_, p, _ := e.do("POST", "/v1/scan", map[string]any{"url": page})
	if h["scan_id"] == nil || h["scan_id"] != p["scan_id"] {
		t.Fatalf("hand-off scan %v and pasted scan %v are not the prefetched one", h["scan_id"], p["scan_id"])
	}
	if items, _ := h["items"].([]any); len(items) == 0 {
		t.Fatalf("the prefetched scan found nothing: %s", raw)
	}
}

// cookieSpy records the browser login each scan was given.
type cookieSpy struct {
	mu  *sync.Mutex
	got *[][]detect.Cookie
}

func (cookieSpy) Name() string  { return "spy" }
func (cookieSpy) Priority() int { return 1 }
func (s cookieSpy) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	s.mu.Lock()
	*s.got = append(*s.got, c.Cookies)
	s.mu.Unlock()
	return nil, nil
}

// The cookies the extension sends with a page reach the scan's plugins, unless the
// user turned browser logins off. Pasted links never get any.
func TestBrowserLoginGoesWithThePage(t *testing.T) {
	var mu sync.Mutex
	var got [][]detect.Cookie
	e := newEnv(t, func(c *Config) { c.Detectors = []detect.Detector{cookieSpy{&mu, &got}} })
	bp := httptest.NewServer(e.srv.BrowserHandler())
	defer bp.Close()
	sub := e.srv.hub.subscribe()
	defer e.srv.hub.unsubscribe(sub)

	page := e.media.URL + "/page"
	send := map[string]any{"kind": "page", "page_url": page, "page_title": "Members",
		"cookies": []map[string]any{{"domain": "127.0.0.1", "host_only": true, "path": "/", "name": "SID", "value": "s"}}}
	handOff := func() {
		t.Helper()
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
		e.do("POST", "/v1/browser/"+ev["id"]+"/scan", nil)
	}
	last := func() []detect.Cookie {
		mu.Lock()
		defer mu.Unlock()
		if len(got) == 0 {
			t.Fatal("no scan ran")
		}
		return got[len(got)-1]
	}

	handOff()
	if c := last(); len(c) != 1 || c[0].Name != "SID" || c[0].Value != "s" || !c[0].HostOnly {
		t.Fatalf("hand-off scan got cookies %+v", c)
	}
	e.do("POST", "/v1/scan", map[string]any{"url": page})
	if c := last(); c != nil {
		t.Fatalf("pasted link got cookies %+v", c)
	}
	if code, m, raw := e.do("PUT", "/v1/settings", map[string]any{"browser_logins": false}); code != 200 || m["browser_logins"] != false {
		t.Fatalf("turning logins off: %d %s", code, raw)
	}
	handOff()
	if c := last(); c != nil {
		t.Fatalf("with logins off the scan got cookies %+v", c)
	}
}

// Names arrive %-escaped from links and from many servers' Content-Disposition ("My%20Song.mp3"):
// they are shown and saved with their spaces. An escaped slash never makes a path.
func TestBaseNameDecodesEscapes(t *testing.T) {
	for in, want := range map[string]string{
		"My%20Song.mp3":                 "My Song.mp3",
		`C:\Users\me\Downloads\a b.zip`: "a b.zip",
		"R%C3%A9sum%C3%A9%202026.pdf":   "Résumé 2026.pdf",
		"100%.txt":                      "100%.txt", // not an escape: kept as it is
		"..%2F..%2Fevil.exe":            "evil.exe",
		"%FF%FE.bin":                    "%FF%FE.bin", // not UTF-8: kept
		"..":                            "",
	} {
		if got := baseName(in); got != want {
			t.Errorf("baseName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := dispositionName(`attachment; filename="Holiday%20Video%202026.mp4"`); got != "Holiday Video 2026.mp4" {
		t.Errorf("Content-Disposition name: %q", got)
	}
}
