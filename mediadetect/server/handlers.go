package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mediadetect/detect"
	"mediadetect/download"
)

const maxBody = 16 << 20 // a page's HTML can be large

func decode(w http.ResponseWriter, r *http.Request, v any) *apiError {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		return newErr(http.StatusBadRequest, "bad_request", "invalid JSON body: "+err.Error())
	}
	return nil
}

// ---------- settings ----------

const maxActiveLimit = 16

type settingsBody struct {
	MaxActive     int    `json:"max_active"`
	SpeedLimit    int64  `json:"speed_limit"`    // bytes per second for all downloads together; 0 = none
	BrowserLogins bool   `json:"browser_logins"` // use the browser's cookies sent with a page
	Proxy         string `json:"proxy"`          // scheme://[user@]host:port, without the password; "" = none
	Bridge        string `json:"bridge"`         // the paired browser: "off", "waiting" or "connected" (never the code)
}

// settingsPut: each field is optional; a missing one is left as it is.
type settingsPut struct {
	MaxActive     *int    `json:"max_active"`
	SpeedLimit    *int64  `json:"speed_limit"`
	BrowserLogins *bool   `json:"browser_logins"`
	Proxy         *string `json:"proxy"`   // "" = none; see detect.ParseProxy
	Pairing       *string `json:"pairing"` // the browser pairing code; "" = unpaired (see bridge.go)
}

func (s *Server) settings() settingsBody {
	return settingsBody{MaxActive: s.getMaxActive(), SpeedLimit: download.SpeedLimit.Get(), BrowserLogins: s.browserLogins.Load(), Proxy: detect.ProxyShown(), Bridge: s.bridgeStatus()}
}

func (s *Server) handleSettingsGet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.settings())
}

func (s *Server) handleSettingsPut(w http.ResponseWriter, r *http.Request) {
	var b settingsPut
	if e := decode(w, r, &b); e != nil {
		writeErr(w, e)
		return
	}
	if b.MaxActive != nil && (*b.MaxActive < 1 || *b.MaxActive > maxActiveLimit) {
		writeErr(w, newErr(http.StatusBadRequest, "bad_max_active", fmt.Sprintf("max_active must be between 1 and %d", maxActiveLimit)))
		return
	}
	if b.SpeedLimit != nil && *b.SpeedLimit != 0 && (*b.SpeedLimit < download.MinSpeedLimit) {
		writeErr(w, newErr(http.StatusBadRequest, "bad_speed_limit", fmt.Sprintf("speed_limit must be 0 (none) or at least %d bytes per second", download.MinSpeedLimit)))
		return
	}
	if b.Proxy != nil {
		if _, err := detect.ParseProxy(*b.Proxy); err != nil {
			writeErr(w, newErr(http.StatusBadRequest, "bad_proxy", err.Error()))
			return
		}
	}
	if b.Pairing != nil {
		if _, err := pairingKey(*b.Pairing); err != nil {
			writeErr(w, newErr(http.StatusBadRequest, "bad_pairing", err.Error()))
			return
		}
		s.SetPairing(*b.Pairing)
	}
	if b.MaxActive != nil {
		s.setMaxActive(*b.MaxActive)
	}
	if b.SpeedLimit != nil {
		download.SpeedLimit.Set(*b.SpeedLimit)
	}
	if b.BrowserLogins != nil {
		s.browserLogins.Store(*b.BrowserLogins)
	}
	if b.Proxy != nil {
		before := proxyString()
		detect.SetProxy(*b.Proxy) // checked above
		if proxyString() != before {
			s.noteProxy()
		}
	}
	writeJSON(w, http.StatusOK, s.settings())
}

// ---------- health ----------

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	tool := func(name, env, configured string) map[string]any {
		p := configured
		if p == "" {
			p, _ = detect.FindTool(name, env)
		}
		return map[string]any{"found": p != "", "path": p}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "api": 1, "version": s.cfg.Version,
		"tools": map[string]any{
			"ffmpeg": tool("ffmpeg", "FFMPEG_PATH", s.cfg.FFmpegPath),
			"yt-dlp": tool("yt-dlp", "YTDLP_PATH", s.cfg.YtDlpPath),
			"deno":   tool("deno", "DENO_PATH", detect.JSRuntime()), // yt-dlp's JavaScript runtime (YouTube)
		},
	})
}

// ---------- scan ----------

type observedReq struct {
	URL     string            `json:"url"`
	MIME    string            `json:"mime"`
	Size    int64             `json:"size"`
	Headers map[string]string `json:"headers"`
	Wanted  bool              `json:"wanted"` // the user picked it: list it whatever kind of file it is
	Name    string            `json:"name"`   // the file name the browser gave it
}

type scanRequest struct {
	URL        string `json:"url"`
	Probe      *bool  `json:"probe"` // default true: look up sizes, drop dead links
	ShowImages bool   `json:"show_images"`
	// Page lets a host that already loaded the page (a browser) hand over its
	// HTML and the requests it saw, so nothing is fetched again.
	Page *struct {
		Body        string        `json:"body"`
		ContentType string        `json:"content_type"`
		Observed    []observedReq `json:"observed"`
	} `json:"page"`
	// cookies: the browser's login for the page (from a hand-off, or kept by a
	// download for a fresh link). Never taken from the API.
	cookies []detect.Cookie
	// title: the browser tab's title (a hand-off); names what has no name of its own.
	title string
}

type variantView struct {
	N         int      `json:"n"`
	Label     string   `json:"label"`
	Protocol  string   `json:"protocol"`
	Format    string   `json:"format,omitempty"`
	Width     int      `json:"width,omitempty"`
	Height    int      `json:"height,omitempty"`
	FPS       int      `json:"fps,omitempty"`
	Codec     string   `json:"codec,omitempty"`
	Bitrate   int      `json:"bitrate,omitempty"`
	Size      int64    `json:"size,omitempty"`
	HasAudio  bool     `json:"has_audio"`
	VideoOnly bool     `json:"video_only,omitempty"`
	Alts      []string `json:"alts,omitempty"`
	Default   bool     `json:"default,omitempty"`
}

type itemView struct {
	Kind      detect.Kind       `json:"kind"`
	Title     string            `json:"title,omitempty"`
	Source    string            `json:"source"`
	Variants  []variantView     `json:"variants"`
	Subtitles []detect.Subtitle `json:"subtitles,omitempty"`
}

func parseHTTPURL(raw string) (*url.URL, *apiError) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, newErr(http.StatusBadRequest, "bad_url", "url must be an absolute http or https address")
	}
	return u, nil
}

// doScan runs a scan and stores the result. reqCtx is the caller's context
// (a client that disconnects cancels the scan).
func (s *Server) doScan(reqCtx context.Context, req scanRequest) (*scan, *apiError) {
	u, e := parseHTTPURL(req.URL)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(reqCtx, 90*time.Second)
	defer cancel()

	// A scanner per scan, so plugin diagnostics can be captured and reported
	// back as warnings instead of vanishing.
	var logMu sync.Mutex
	var warnings []string
	cl := *s.client
	cl.Logf = func(f string, a ...any) {
		line := redact(fmt.Sprintf(f, a...))
		s.logf("%s", line)
		low := strings.ToLower(line)
		if strings.Contains(low, "not found") || strings.Contains(low, "failed") || strings.Contains(low, "error") || strings.Contains(low, "refused") {
			logMu.Lock()
			if m, ok := proxyProblem(line); ok {
				line = m
			}
			warnings = append(warnings, line)
			logMu.Unlock()
		}
	}
	cl.Cookies = req.cookies
	scanner := detect.NewScanner(&cl, s.dets...)

	var items []detect.MediaItem
	var err error
	if req.Page != nil {
		page := &detect.Page{URL: u, Body: []byte(req.Page.Body), ContentType: req.Page.ContentType, Title: req.title}
		for _, o := range req.Page.Observed {
			page.Observed = append(page.Observed, detect.Request{URL: o.URL, MIME: o.MIME, Size: o.Size, Headers: o.Headers, Wanted: o.Wanted, Name: o.Name})
		}
		items, err = scanner.ScanPage(ctx, page)
	} else {
		items, err = scanner.Scan(ctx, u.String())
	}
	if err != nil {
		msg := redact(err.Error())
		if m, ok := proxyProblem(msg); ok {
			return nil, newErr(http.StatusBadGateway, "proxy_failed", m)
		}
		return nil, newErr(http.StatusBadGateway, "scan_failed", msg)
	}

	res := detect.Tidy(items, detect.TidyOptions{KeepImages: req.ShowImages})
	if req.Probe == nil || *req.Probe {
		pctx, pcancel := context.WithTimeout(reqCtx, 30*time.Second)
		res.Items = detect.ProbeSizes(pctx, &cl, res.Items, detect.ProbeOptions{})
		pcancel()
	}
	logMu.Lock()
	// A proxy that does not work explains every other failure, so it comes first;
	// then "needs a login", which says what to do.
	rank := func(w string) int {
		switch {
		case strings.HasPrefix(w, "Could not get through the proxy"):
			return 0
		case strings.Contains(w, detect.LoginNeeded):
			return 1
		}
		return 2
	}
	sort.SliceStable(warnings, func(i, j int) bool { return rank(warnings[i]) < rank(warnings[j]) })
	sc := &scan{pageURL: u.String(), res: res, rows: detect.Flatten(res), warnings: append([]string(nil), warnings...)}
	s.note("scanned %s: %d item(s), %d choice(s)", u.Host, len(res.Items), len(sc.rows))
	logMu.Unlock()
	s.scans.add(sc)
	return sc, nil
}
func defaultRows(sc *scan) map[int]bool {
	rows := map[int]bool{}
	req, _, err := download.Plan(sc.rows, "best")
	if err != nil {
		return rows
	}
	for _, p := range req.Parts {
		for _, c := range sc.rows {
			if c.Variant.URL == p.URL {
				rows[c.N] = true
				break
			}
		}
	}
	return rows
}
func scanView(sc *scan, ttl time.Duration) map[string]any {
	defRows := defaultRows(sc)
	out := make([]itemView, 0, len(sc.res.Items))
	n := 0
	for _, it := range sc.res.Items {
		iv := itemView{Kind: it.Kind, Title: it.Title, Source: it.Source, Variants: []variantView{}, Subtitles: it.Subtitles}
		for _, v := range it.Variants {
			n++
			iv.Variants = append(iv.Variants, variantView{
				N: n, Label: v.Label, Protocol: v.Protocol, Format: v.Format, Width: v.Width, Height: v.Height,
				FPS: v.FPS, Codec: v.Codec, Bitrate: v.Bitrate, Size: v.Size,
				HasAudio: it.Kind == detect.KindAudio || (it.Kind == detect.KindVideo && !v.VideoOnly), VideoOnly: v.VideoOnly, Alts: v.Alts,
			})
		}
		out = append(out, iv)
	}
	def := []itemView{}
	for _, it := range out {
		d := itemView{Kind: it.Kind, Title: it.Title, Source: it.Source, Variants: []variantView{}, Subtitles: it.Subtitles}
		for _, v := range it.Variants {
			if defRows[v.N] {
				d.Variants = append(d.Variants, v)
			}
		}
		if len(d.Variants) > 0 {
			def = append(def, d)
		}
	}
	return map[string]any{
		"scan_id": sc.id, "url": sc.pageURL, "expires_in_seconds": int(ttl.Seconds()), "items": out, "count": n, "hidden_images": sc.res.HiddenImages,
		"warnings":        append([]string{}, sc.warnings...),
		"default_quality": def,
	}
}

func (s *Server) handleScan(w http.ResponseWriter, r *http.Request) {
	var req scanRequest
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	sc := s.prefetchedScan(r.Context(), req) // the same link, looked up from the browser's popup
	if sc == nil {
		var e *apiError
		if sc, e = s.scanPasted(r.Context(), req); e != nil {
			if r.Context().Err() != nil {
				return // the client went away
			}
			writeErr(w, e)
			return
		}
	}
	writeJSON(w, http.StatusOK, scanView(sc, s.scans.ttl))
}

// ---------- downloads ----------

type downloadRequest struct {
	// Give either scan_id (from POST /v1/scan) or url. With url the server scans
	// the link itself and downloads in one step; select then defaults to "best".
	ScanID string `json:"scan_id"`
	URL    string `json:"url"`
	Select string `json:"select"` // "best", "3" or "1+8"
	OutDir string `json:"out_dir"`
	Conns  int    `json:"conns"`
	Engine string `json:"engine"` // auto | native | ytdlp
	// Name is the file name the user chose (the New download dialog). Its
	// extension is the engine's (the container it produces); empty = from the title.
	Name string `json:"name"`
	// Paused adds the download without starting it ("Download later"); resume starts it.
	Paused bool `json:"paused"`
	// OnExists: what to do when a file of that name is already in the folder:
	// "rename" (the default: "name (1).ext"), "overwrite" (replaced once the new file
	// is complete, so a failed download never costs the old one) or "ask" (refused
	// with file_exists, for the app to ask and send again).
	OnExists string `json:"on_exists"`
	// Subs: subtitle languages to save next to the file (keys from the scan's "subtitles"),
	// as "Name.en.srt". Fetched while the file downloads.
	Subs []string `json:"subs"`
	// Queue: the queue it joins (GET /v1/queues); empty = the main one.
	Queue string `json:"queue"`
}

// checkOutDir validates a client-supplied folder. It must be absolute, must not
// be an existing file, and is cleaned. File names inside it come from
// download.SafeName, so a title can never escape the folder.
func checkOutDir(dir string) (string, *apiError) {
	if strings.ContainsRune(dir, 0) || !filepath.IsAbs(dir) {
		return "", newErr(http.StatusBadRequest, "bad_out_dir", "out_dir must be an absolute path")
	}
	dir = filepath.Clean(dir)
	if st, err := os.Stat(dir); err == nil && !st.IsDir() {
		return "", newErr(http.StatusBadRequest, "bad_out_dir", "out_dir is a file, not a folder")
	}
	return dir, nil
}

func (s *Server) handleDownloadCreate(w http.ResponseWriter, r *http.Request) {
	var req downloadRequest
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	if !s.queueExists(req.Queue) {
		writeErr(w, newErr(http.StatusBadRequest, "queue_not_found", "no such queue"))
		return
	}
	if req.Queue == mainQueue {
		req.Queue = ""
	}
	var sc *scan
	if req.ScanID == "" && req.URL != "" {
		var e *apiError
		if sc, e = s.scanPasted(r.Context(), scanRequest{URL: req.URL}); e != nil {
			if r.Context().Err() == nil {
				writeErr(w, e)
			}
			return
		}
		if req.Select == "" {
			req.Select = "best"
		}
		if len(sc.rows) == 0 {
			writeErr(w, newErr(http.StatusUnprocessableEntity, "nothing_found", "no downloadable media was found at that link"))
			return
		}
	} else if sc = s.scans.get(req.ScanID); sc == nil {
		writeErr(w, newErr(http.StatusNotFound, "scan_not_found", "unknown or expired scan_id; scan the page again"))
		return
	}
	switch req.Engine {
	case "", "auto", "native", "ytdlp":
	default:
		writeErr(w, newErr(http.StatusBadRequest, "bad_engine", "engine must be auto, native or ytdlp"))
		return
	}
	if req.Conns < 0 || req.Conns > 16 {
		writeErr(w, newErr(http.StatusBadRequest, "bad_conns", "conns must be between 1 and 16"))
		return
	}
	outDir := req.OutDir
	if outDir == "" {
		outDir = s.cfg.DefaultOutDir
	}
	outDir, e := checkOutDir(outDir)
	if e != nil {
		writeErr(w, e)
		return
	}

	if e := checkSubs(sc, req.Subs); e != nil {
		writeErr(w, e)
		return
	}
	creq, notes, err := download.Plan(sc.rows, req.Select)
	if err != nil {
		writeErr(w, newErr(http.StatusBadRequest, "bad_selection", err.Error()))
		return
	}
	conns := req.Conns
	if conns == 0 {
		conns = s.cfg.Conns
	}
	engine := req.Engine
	if engine == "" {
		engine = "auto"
	}

	// Reserve the output file now: a paused or failed job must find its own
	// temp files again on resume, and two jobs must never share a name.
	ext := download.OutputExt(creq.Parts)
	name := download.BuildName(creq, ext)
	if req.Name != "" {
		if name = chosenName(req.Name, ext); name == "" {
			writeErr(w, newErr(http.StatusBadRequest, "bad_name", "the file name has no usable characters"))
			return
		}
	}
	desired := filepath.Join(outDir, name)
	switch req.OnExists {
	case "", "rename", "overwrite", "ask":
	default:
		writeErr(w, newErr(http.StatusBadRequest, "bad_on_exists", "on_exists must be rename, overwrite or ask"))
		return
	}
	s.reserveMu.Lock()
	onDisk := fileExists(desired)
	claimed := s.jobs.claimed(desired)
	if req.OnExists == "ask" && (onDisk || claimed) {
		s.reserveMu.Unlock()
		writeErr(w, newErr(http.StatusConflict, "file_exists", fmt.Sprintf("A file named \"%s\" is already in %s.", name, outDir)))
		return
	}
	out := download.UniquePath(desired, s.jobs.claimed)
	// Overwrite: download under a free name, and replace the old file only once the
	// new one is complete. A name another download in the list is saving to is never
	// replaced: that one gets a number.
	replace := ""
	if req.OnExists == "overwrite" && onDisk && !claimed && out != desired {
		replace = desired
	}
	if replace != "" {
		notes = append(notes, "replaces the file of the same name when it is complete")
	}
	j := &job{
		id: randID(8), kind: string(creq.Kind), source: creq.Source, outDir: outDir, notes: notes,
		name: filepath.Base(out), parts: creq.Parts, created: time.Now(),
		req: creq, out: out, replace: replace, subs: req.Subs, queue: req.Queue,
		opts: download.Options{OutDir: outDir, Conns: conns, Engine: engine, PageURL: sc.pageURL},
	}
	s.jobs.add(j)
	s.reserveMu.Unlock()
	s.note("added download %s %q to %s (choice %s, %s, if the name is taken: %s, subtitles %v, by: %s)", j.id, j.name, outDir, req.Select, map[bool]string{true: "paused for later", false: "to start"}[req.Paused], orDefault(req.OnExists, "rename"), req.Subs, origin(r))
	if req.Paused {
		j.mu.Lock()
		j.state = statePaused   // waits for resume ("Download later")
		j.later = true          // and for the schedule
		j.queuedAt = time.Now() // its place among the waiting ones
		j.mu.Unlock()
		s.publishJob(j)
	} else {
		s.enqueue(j)
	}
	writeJSON(w, http.StatusAccepted, j.view())
}

// chosenName makes a user's file name safe and gives it the extension the
// download will have ("My clip.mp4" or "My clip" -> "My clip.mp4"; a name with
// another extension keeps it as part of the name). "" when nothing is left.
func chosenName(name, ext string) string {
	name = strings.TrimSpace(name)
	if e := filepath.Ext(name); strings.EqualFold(strings.TrimPrefix(e, "."), ext) {
		name = strings.TrimSuffix(name, e)
	}
	name = download.SafeName(name)
	if name == "" {
		return ""
	}
	return name + "." + ext
}

// planRequest is POST /v1/plan: what a download of these rows would be, for a
// dialog to show before it starts.
type planRequest struct {
	ScanID string `json:"scan_id"`
	Select string `json:"select"`
}

func (s *Server) handlePlan(w http.ResponseWriter, r *http.Request) {
	var req planRequest
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	sc := s.scans.get(req.ScanID)
	if sc == nil {
		writeErr(w, newErr(http.StatusNotFound, "scan_not_found", "unknown or expired scan_id; scan the page again"))
		return
	}
	creq, notes, err := download.Plan(sc.rows, req.Select)
	if err != nil {
		writeErr(w, newErr(http.StatusBadRequest, "bad_selection", err.Error()))
		return
	}
	ext := download.OutputExt(creq.Parts)
	var size int64
	sizeKnown := true
	for _, p := range creq.Parts {
		if p.Size <= 0 {
			sizeKnown = false
		}
		size += max(p.Size, 0)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"name": download.BuildName(creq, ext), "ext": ext, "kind": creq.Kind,
		"size": size, "size_known": sizeKnown, "parts": len(creq.Parts), "notes": notes,
		"page_url": sc.pageURL,
	})
}

func (s *Server) handleDownloadList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"downloads": s.jobs.views()})
}

func (s *Server) jobOr404(w http.ResponseWriter, r *http.Request) *job {
	j := s.jobs.get(r.PathValue("id"))
	if j == nil {
		writeErr(w, newErr(http.StatusNotFound, "job_not_found", "no such download"))
	}
	return j
}

func (s *Server) handleDownloadGet(w http.ResponseWriter, r *http.Request) {
	if j := s.jobOr404(w, r); j != nil {
		writeJSON(w, http.StatusOK, j.view())
	}
}

func (s *Server) handleDownloadCancel(w http.ResponseWriter, r *http.Request) {
	j := s.jobOr404(w, r)
	if j == nil {
		return
	}
	if !s.cancelJob(j) {
		writeErr(w, newErr(http.StatusConflict, "job_not_running", "the download is not running, paused or failed"))
		return
	}
	writeJSON(w, http.StatusAccepted, j.view())
}

func (s *Server) handleDownloadPause(w http.ResponseWriter, r *http.Request) {
	j := s.jobOr404(w, r)
	if j == nil {
		return
	}
	if !s.pauseJob(j) {
		writeErr(w, newErr(http.StatusConflict, "job_not_running", "the download is not running or queued"))
		return
	}
	writeJSON(w, http.StatusAccepted, j.view())
}

func (s *Server) handleDownloadResume(w http.ResponseWriter, r *http.Request) {
	j := s.jobOr404(w, r)
	if j == nil {
		return
	}
	if !s.enqueue(j) {
		writeErr(w, newErr(http.StatusConflict, "job_not_resumable", "only a paused or failed download can be resumed"))
		return
	}
	writeJSON(w, http.StatusAccepted, j.view())
}

func (s *Server) handleDownloadDelete(w http.ResponseWriter, r *http.Request) {
	j := s.jobOr404(w, r)
	if j == nil {
		return
	}
	v := j.view()
	if v.State == stateRunning || v.State == "" {
		writeErr(w, newErr(http.StatusConflict, "job_active", "cancel the download before removing it"))
		return
	}
	if v.State == statePaused || v.State == stateFailed || v.State == stateQueued {
		j.mu.Lock()
		out, parts := j.out, j.req.Parts
		j.mu.Unlock()
		download.RemoveTemps(out, parts)
	}
	s.note("removed download %s %q from the list (%s), by: %s", j.id, v.Name, v.State, origin(r))
	s.jobs.remove(j.id)
	s.hub.publish("removed", map[string]string{"id": j.id})
	s.saveJobs()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleShutdown(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
	s.RequestShutdown()
}

// ---------- events (SSE) ----------

// progressLoop turns the raw Update calls into at most 4 progress events per
// second per running download.
func (s *Server) progressLoop() {
	defer s.wg.Done()
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-s.baseCtx.Done():
			return
		case now := <-t.C:
			for _, j := range s.jobs.all() {
				if v, changed := j.sample(now); changed {
					s.hub.publish("progress", v)
				}
			}
		}
	}
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, newErr(http.StatusInternalServerError, "no_streaming", "streaming is not supported here"))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// Subscribe before taking the snapshot so no event falls in the gap.
	sub := s.hub.subscribe()
	defer s.hub.unsubscribe(sub)

	var id int
	send := func(name string, data []byte) bool {
		id++
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, name, data); err != nil {
			return false
		}
		fl.Flush()
		return true
	}
	snapshot := func() bool {
		b, _ := json.Marshal(map[string]any{"downloads": s.jobs.views(), "queues": s.queueViews()})
		return send("snapshot", b)
	}
	if !snapshot() {
		return
	}

	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.hub.done:
			return
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			fl.Flush()
		case ev := <-sub.ch:
			if sub.lagged.Swap(false) {
				// Events were dropped for this client: discard the backlog and resync.
				for len(sub.ch) > 0 {
					<-sub.ch
				}
				if !snapshot() {
					return
				}
				continue
			}
			if !send(ev.name, ev.data) {
				return
			}
		}
	}
}

// checkSubs accepts only subtitle languages the scan found.
func checkSubs(sc *scan, subs []string) *apiError {
	if len(subs) == 0 {
		return nil
	}
	have := map[string]bool{}
	for _, it := range sc.res.Items {
		for _, s := range it.Subtitles {
			have[s.Lang] = true
		}
	}
	seen := map[string]bool{}
	for _, l := range subs {
		if !have[l] || seen[l] {
			return newErr(http.StatusBadRequest, "bad_subs", fmt.Sprintf("this video has no subtitles in %q", l))
		}
		seen[l] = true
	}
	return nil
}
