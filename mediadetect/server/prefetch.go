package server

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// ---------- scans started ahead of time ----------
//
// Looking a YouTube video up takes yt-dlp several seconds, most of it YouTube's
// own servers answering. The extension's popup asks for that lookup as soon as
// it opens on a video page (POST /browser/v1/prefetch), while the user is still
// reading the list; the scan of the hand-off that follows, or of the same link
// pasted into the window, then takes the result, waiting for it if it is still
// running, instead of starting over.

const (
	prefetchTTL      = 4 * time.Minute // well inside the scan's own life (an hour) and the links' (hours)
	maxPrefetches    = 8
	maxPrefetchesRun = 2 // at most this many yt-dlp lookups at once for prefetches
)

type prefetch struct {
	done    chan struct{} // closed when the scan ended
	sc      *scan
	err     *apiError
	started time.Time
}

type prefetches struct {
	mu sync.Mutex
	m  map[string]*prefetch
}

// start begins a scan of url unless one is fresh or running; false when too many run.
func (p *prefetches) start(url string, run func(ctx context.Context) (*scan, *apiError), ctx context.Context) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string]*prefetch{}
	}
	running := 0
	for k, v := range p.m {
		select {
		case <-v.done:
			if time.Since(v.started) > prefetchTTL || v.err != nil {
				delete(p.m, k)
			}
		default:
			running++
		}
	}
	if _, ok := p.m[url]; ok {
		return true // fresh or running already
	}
	if running >= maxPrefetchesRun || len(p.m) >= maxPrefetches {
		return false
	}
	x := &prefetch{done: make(chan struct{}), started: time.Now()}
	p.m[url] = x
	go func() {
		defer close(x.done)
		x.sc, x.err = run(ctx)
	}()
	return true
}

// get returns the prefetch of url, if one is running or fresh.
func (p *prefetches) get(url string) *prefetch {
	p.mu.Lock()
	defer p.mu.Unlock()
	x := p.m[url]
	if x == nil || time.Since(x.started) > prefetchTTL {
		return nil
	}
	return x
}

// handleBrowserPrefetch is POST /browser/v1/prefetch {"page_url": ...}: scan
// this page now, a hand-off of it will follow soon. Answers at once.
func (s *Server) handleBrowserPrefetch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		PageURL string `json:"page_url"`
	}
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	u, e := parseHTTPURL(req.PageURL)
	if e != nil {
		writeErr(w, e)
		return
	}
	url := u.String()
	ok := s.prefetched.start(url, func(ctx context.Context) (*scan, *apiError) {
		return s.doScan(ctx, scanRequest{URL: url})
	}, s.baseCtx)
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": ok})
}

// prefetchedScan is the result of a prefetch that stands for req (a plain scan of
// the same address), waiting for it while it runs; nil when there is none, it
// failed, or ctx ended first.
func (s *Server) prefetchedScan(ctx context.Context, req scanRequest) *scan {
	if req.Page != nil || req.ShowImages || (req.Probe != nil && !*req.Probe) {
		return nil // a different scan than the prefetch ran
	}
	u, e := parseHTTPURL(req.URL)
	if e != nil {
		return nil
	}
	x := s.prefetched.get(u.String())
	if x == nil {
		return nil
	}
	select {
	case <-x.done:
	case <-ctx.Done():
		return nil
	}
	if x.err != nil || x.sc == nil {
		return nil
	}
	if len(req.cookies) > 0 && len(x.sc.rows) == 0 {
		return nil // found nothing without a login; this hand-off brings one
	}
	if s.scans.get(x.sc.id) == nil {
		return nil // expired from the store meanwhile
	}
	s.logf("[scan] %s: already looked up from the browser's popup", redact(u.String()))
	return x.sc
}
