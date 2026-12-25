package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mediadetect/detect"
)

// ---------- the browser port ----------
//
// Fetchly's browser extension talks to the engine on a fixed loopback port
// (DefaultBrowserAddr), not on the main API: that one has a random port and a
// secret token the extension cannot know. The browser port does one thing:
// it hands what the user picked in the browser (a media file the page loaded,
// the page itself, a download the browser was about to make) to the Fetchly
// window, which opens its download dialog with it. It can also start a scan
// of a page ahead of time (prefetch.go), whose result only the window sees. It
// starts no download on its own and returns nothing about the user's downloads.
//
// Web pages must not be able to use it, so every request must:
//   - be a POST with a loopback Host (no DNS rebinding);
//   - carry X-Fetchly-Extension: 1, a header a web page can send cross-origin
//     only after a CORS preflight, which this port never approves;
//   - come from Origin chrome-extension://<an allowed id>, which a page
//     cannot fake. The id is fixed by the "key" in the extension's manifest.
// No CORS headers are ever sent.

// DefaultBrowserAddr is where the extension finds the engine. Not XDM's 8597,
// so both can be installed.
const DefaultBrowserAddr = "127.0.0.1:9614"

// ExtensionID is the id of Fetchly's own extension (from the key in its manifest).
const ExtensionID = "lmhffmjgjabmlbeefkjaahaibeglklgh"

// browserItem is one request the page made (or a link on it, or a download).
type browserItem struct {
	URL      string            `json:"url"`
	MIME     string            `json:"mime"`
	Size     int64             `json:"size"`
	Headers  map[string]string `json:"headers"` // Cookie, Referer, User-Agent as the browser sent them
	Filename string            `json:"filename"`
}

// browserSend is POST /browser/v1/send.
type browserSend struct {
	// Kind: "media" (files from the popup's list), "page" (the whole page: all
	// formats), "links" (links grabbed from the page) or "download" (a download
	// the browser was about to make).
	Kind      string        `json:"kind"`
	PageURL   string        `json:"page_url"`
	PageTitle string        `json:"page_title"`
	PageBody  string        `json:"page_body"`
	Items     []browserItem `json:"items"`
	// Cookies: the browser's cookies for the page's site, sent with a whole page, so
	// yt-dlp can use the login for videos that need one. Dropped when the user turned
	// browser logins off.
	Cookies []detect.Cookie `json:"cookies"`
}

// handoff is a browserSend waiting for the Fetchly window to scan it.
type handoff struct {
	req     scanRequest
	title   string
	kind    string
	created time.Time
}

type handoffs struct {
	mu sync.Mutex
	m  map[string]*handoff
}

const (
	handoffTTL = 10 * time.Minute
	maxHandoff = 32
)

func (h *handoffs) add(x *handoff) string {
	b := make([]byte, 12)
	rand.Read(b)
	id := hex.EncodeToString(b)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.m == nil {
		h.m = map[string]*handoff{}
	}
	var oldest string
	for k, v := range h.m {
		if time.Since(v.created) > handoffTTL {
			delete(h.m, k)
		} else if oldest == "" || v.created.Before(h.m[oldest].created) {
			oldest = k
		}
	}
	if len(h.m) >= maxHandoff && oldest != "" {
		delete(h.m, oldest)
	}
	h.m[id] = x
	return id
}

// take returns and forgets the handoff (each is scanned once).
func (h *handoffs) take(id string) *handoff {
	h.mu.Lock()
	defer h.mu.Unlock()
	x := h.m[id]
	delete(h.m, id)
	if x != nil && time.Since(x.created) > handoffTTL {
		return nil
	}
	return x
}

// BrowserHandler is the browser port's handler.
func (s *Server) BrowserHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /browser/v1/hello", s.handleBrowserHello)
	mux.HandleFunc("POST /browser/v1/send", s.handleBrowserSend)
	mux.HandleFunc("POST /browser/v1/prefetch", s.handleBrowserPrefetch)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, newErr(http.StatusNotFound, "not_found", "no such endpoint"))
	})
	guarded := s.browserGuard(mux)
	allowed := s.allowedOrigins()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The bridge is a WebSocket: a GET, and a browser sends no headers of its own
		// on one. Origin still keeps web pages out; the pairing code keeps out programs.
		if r.URL.Path == "/browser/v1/bridge" {
			if !loopbackHost(r.Host) || r.Method != http.MethodGet || !allowed[r.Header.Get("Origin")] {
				writeErr(w, newErr(http.StatusForbidden, "forbidden_origin", "only Fetchly's browser extension may use this port"))
				return
			}
			s.handleBridge(w, r)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

func (s *Server) allowedOrigins() map[string]bool {
	allowed := map[string]bool{"chrome-extension://" + ExtensionID: true}
	for _, id := range s.cfg.ExtraExtensionIDs {
		allowed["chrome-extension://"+id] = true
	}
	return allowed
}

func (s *Server) browserGuard(next http.Handler) http.Handler {
	allowed := s.allowedOrigins()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case !loopbackHost(r.Host):
			writeErr(w, newErr(http.StatusForbidden, "forbidden_host", "requests must use a loopback host name"))
		case r.Method != http.MethodPost:
			writeErr(w, newErr(http.StatusMethodNotAllowed, "post_only", "only POST is accepted"))
		case r.Header.Get("X-Fetchly-Extension") != "1" || !allowed[r.Header.Get("Origin")]:
			writeErr(w, newErr(http.StatusForbidden, "forbidden_origin", "only Fetchly's browser extension may use this port"))
		default:
			next.ServeHTTP(w, r)
		}
	})
}

func (s *Server) handleBrowserHello(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"app": "Fetchly", "version": s.cfg.Version, "window": s.hub.count() > 0})
}

func (s *Server) handleBrowserSend(w http.ResponseWriter, r *http.Request) {
	var req browserSend
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	if s.hub.count() == 0 {
		s.note("browser sent %s from %s, but no Fetchly window is open", req.Kind, hostOf(req.PageURL))
		writeErr(w, newErr(http.StatusServiceUnavailable, "no_window", "the Fetchly window is not open"))
		return
	}
	if req.Kind == "download" {
		// The browser holds its own download until this answers: an error gives it back.
		for i := range req.Items {
			if _, e := parseHTTPURL(req.Items[i].URL); e != nil {
				continue
			}
			if err := probeDownload(r.Context(), &req.Items[i]); err != nil {
				s.note("browser download from %s left to the browser: %v", hostOf(req.Items[i].URL), err)
				writeErr(w, newErr(http.StatusUnprocessableEntity, "not_fetchable", err.Error()))
				return
			}
		}
	}
	sr, e := handoffScan(req)
	if e != nil {
		writeErr(w, e)
		return
	}
	if s.browserLogins.Load() {
		sr.cookies = req.Cookies
	}
	id := s.browser.add(&handoff{req: sr, title: req.PageTitle, kind: req.Kind, created: time.Now()})
	s.note("browser sent %s %s from %s (%q, %d item(s)); the window is asked to open it", id, req.Kind, hostOf(req.PageURL), req.PageTitle, len(req.Items))
	s.hub.publish("browser", map[string]string{"id": id, "url": sr.URL, "title": req.PageTitle, "kind": req.Kind})
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// handoffScan turns what the extension sent into the scan the window will run.
func handoffScan(req browserSend) (scanRequest, *apiError) {
	sr := scanRequest{URL: req.PageURL, title: req.PageTitle}
	switch req.Kind {
	case "page":
		// The whole page, all formats: the plugins (yt-dlp among them) look at
		// the address; the HTML and the requests seen help the others.
	case "media", "links", "download":
		if len(req.Items) == 0 {
			return sr, newErr(http.StatusBadRequest, "no_items", "nothing to download was sent")
		}
	default:
		return sr, newErr(http.StatusBadRequest, "bad_kind", "kind must be media, page, links or download")
	}
	if len(req.Items) > 500 {
		req.Items = req.Items[:500]
	}
	if sr.URL == "" && len(req.Items) > 0 {
		sr.URL = req.Items[0].URL // a download from no page (typed into the address bar)
	}
	if _, e := parseHTTPURL(sr.URL); e != nil {
		return sr, e
	}
	// With nothing from the browser but the address (a YouTube video), the
	// scan is the same as for a pasted link: the engine reads the page itself.
	if req.PageBody != "" || len(req.Items) > 0 {
		sr.Page = &struct {
			Body        string        `json:"body"`
			ContentType string        `json:"content_type"`
			Observed    []observedReq `json:"observed"`
		}{Body: req.PageBody, ContentType: "text/html"}
		for _, it := range req.Items {
			if _, e := parseHTTPURL(it.URL); e != nil {
				continue // blob:, data: and the like cannot be fetched again
			}
			sr.Page.Observed = append(sr.Page.Observed, observedReq{URL: it.URL, MIME: it.MIME, Size: it.Size, Headers: it.Headers,
				Wanted: req.Kind != "page", Name: baseName(it.Filename)})
		}
		if req.Kind != "page" && len(sr.Page.Observed) == 0 {
			return sr, newErr(http.StatusBadRequest, "no_items", "none of the links can be downloaded (blob: or data: links)")
		}
	}
	return sr, nil
}

// handleBrowserScan is POST /v1/browser/{id}/scan on the main API: the window
// scans what the extension handed over, once.
func (s *Server) handleBrowserScan(w http.ResponseWriter, r *http.Request) {
	x := s.browser.take(r.PathValue("id"))
	if x == nil {
		writeErr(w, newErr(http.StatusNotFound, "no_handoff", "that request from the browser is gone (taken already, or too old)"))
		return
	}
	sc := s.prefetchedScan(r.Context(), x.req) // the popup may have started it already
	if sc == nil {
		var e *apiError
		if sc, e = s.doScan(r.Context(), x.req); e != nil {
			if r.Context().Err() == nil {
				writeErr(w, e)
			}
			return
		}
	}
	writeJSON(w, http.StatusOK, scanView(sc, s.scans.ttl))
}

// ServeBrowser serves the browser port on ln until ctx ends or the server shuts down.
func (s *Server) ServeBrowser(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{Handler: s.BrowserHandler(), ReadHeaderTimeout: 10 * time.Second}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	case <-s.shutdownCh:
	}
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	srv.Shutdown(sctx)
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// baseName is the last part of a file name the browser or a server gave ("" for none),
// with %-escapes decoded: "My%20Song.mp3" (as many servers write it in Content-Disposition,
// and as it sits in a link) is "My Song.mp3".
func baseName(name string) string {
	name = strings.TrimSpace(name)
	if strings.Contains(name, "%") {
		if s, err := url.PathUnescape(name); err == nil && utf8.ValidString(s) {
			name = strings.TrimSpace(s)
		}
	}
	// After decoding: an escaped "/" (%2F) must not make a path.
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if name == "." || name == ".." {
		return ""
	}
	return name
}
