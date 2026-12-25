// Package server exposes mediadetect as a local HTTP/JSON API so a UI written in
// any language (Avalonia, WPF, ...) can use it as a thin client.
//
// Security model: the listener is loopback-only, every request needs the
// startup token (Authorization: Bearer <token>), the Host header must be a
// loopback name (DNS-rebinding defence), browser requests (Origin header) are
// refused, and signed URLs / cookies stay on the server: scan results are
// returned without URLs, and downloads refer to a scan by id plus row number.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mediadetect/detect"
	"mediadetect/plugins"
)

// Config configures a Server. The zero value is usable except DefaultOutDir.
type Config struct {
	Token         string // empty = generate a random one (see Server.Token)
	DefaultOutDir string // where downloads go when a request gives no out_dir
	FFmpegPath    string // empty = search ($FFMPEG_PATH, PATH, current folder, next to the executable)
	YtDlpPath     string
	Conns         int           // default parallel connections per download (default 8)
	ScanTTL       time.Duration // how long a scan_id stays valid (default 1h)
	MaxScans      int           // how many scans to keep; the oldest is dropped first (default 64)
	// StateDir keeps the download list (jobs.json) across restarts. Empty = the
	// list lives in memory only, and downloads cannot be resumed after a restart.
	StateDir string
	// MaxActive is how many downloads run at once; the rest wait in the queue
	// (default 3). Clients can change it with PUT /v1/settings.
	MaxActive int
	// NoBrowserLogins: ignore the browser's cookies sent with a page (PUT /v1/settings
	// browser_logins changes it).
	NoBrowserLogins bool
	// PairingCode pairs the browser extension (bridge.go); empty = not paired.
	// PUT /v1/settings pairing changes it.
	PairingCode string
	// ExtraExtensionIDs are browser extensions allowed on the browser port
	// besides Fetchly's own (ExtensionID), e.g. a development copy.
	ExtraExtensionIDs []string

	Detectors []detect.Detector // nil = the built-in plugins
	Client    *detect.Client    // nil = detect.NewClient()
	Version   string
	Logf      func(format string, args ...any) // diagnostics; nil = silent
	// ActivityLog is the file the activity log is written to (see activity.go);
	// empty = none.
	ActivityLog string
}

type Server struct {
	cfg      Config
	activity *activityLog
	token    string
	client   *detect.Client
	dets     []detect.Detector
	scans    *scanStore
	jobs     *jobStore
	hub      *hub

	baseCtx context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup

	reserveMu sync.Mutex // makes picking a free output path and adding the job one step
	persistMu sync.Mutex // one jobs.json write at a time
	schedMu   sync.Mutex // guards maxActive; one scheduling pass at a time
	maxActive int
	queues    []queueInfo // the user's queues, in the order made (queues.go); guarded by schedMu
	mainName  string      // the main queue's name

	shutdownOnce  sync.Once
	shutdownCh    chan struct{}
	closeOnce     sync.Once
	handler       http.Handler
	browser       handoffs    // what the browser extension handed over, waiting for the window
	prefetched    prefetches  // scans the extension asked for ahead of a hand-off
	browserLogins atomic.Bool // whether the browser's cookies sent with a page are used (on by default)
	bridge        bridge      // the paired browser extension (bridge.go)
}

// New builds a Server and starts its background progress ticker. Call Close
// (or Serve, which closes on exit) when done.
func New(cfg Config) (*Server, error) {
	if cfg.DefaultOutDir == "" {
		return nil, errors.New("server: DefaultOutDir is required")
	}
	if cfg.MaxActive <= 0 {
		cfg.MaxActive = 3
	}
	if cfg.Conns <= 0 {
		cfg.Conns = 8
	}
	if cfg.ScanTTL < 0 || cfg.MaxScans < 0 {
		return nil, errors.New("server: ScanTTL and MaxScans cannot be negative")
	}
	if cfg.Version == "" {
		cfg.Version = "dev"
	}
	token := cfg.Token
	if token == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return nil, err
		}
		token = base64.RawURLEncoding.EncodeToString(b)
	}
	client := cfg.Client
	if client == nil {
		client = detect.NewClient()
	}
	ds := cfg.Detectors
	if ds == nil {
		ds = []detect.Detector{plugins.HLS{}, plugins.DASH{}, plugins.Sniffed{}, plugins.HTMLTags{}, plugins.Direct{}, plugins.YtDlp{Path: cfg.YtDlpPath}}
	}
	ctx, stop := context.WithCancel(context.Background())
	s := &Server{
		cfg: cfg, token: token, client: client, dets: ds,
		scans: newScanStore(cfg.ScanTTL, cfg.MaxScans), jobs: newJobStore(), hub: newHub(),
		baseCtx: ctx, stop: stop, shutdownCh: make(chan struct{}),
		maxActive: cfg.MaxActive,
	}
	s.browserLogins.Store(!cfg.NoBrowserLogins)
	if cfg.ActivityLog != "" {
		if a, err := openActivityLog(cfg.ActivityLog); err == nil {
			s.activity = a
			s.note("engine %s started (pid %d)", cfg.Version, os.Getpid())
			s.noteProxy()
		} else {
			s.logf("activity log: %v", err)
		}
	}
	if err := s.loadQueues(); err != nil {
		s.logf("saved queues unreadable, starting with the main one: %v", err)
		p := filepath.Join(cfg.StateDir, queuesFile)
		os.Rename(p, p+".bad")
	}
	if err := s.loadJobs(); err != nil {
		// A damaged list must not keep the engine from starting: set it aside.
		s.logf("saved downloads unreadable, starting empty: %v", err)
		p := filepath.Join(cfg.StateDir, jobsFile)
		os.Rename(p, p+".bad")
	}
	if err := s.SetPairing(cfg.PairingCode); err != nil {
		stop()
		return nil, err
	}
	s.handler = s.routes()
	s.wg.Add(1)
	go s.progressLoop()
	s.schedule() // downloads queued (or interrupted) before the last stop
	return s, nil
}

// Token is the secret clients must send as "Authorization: Bearer <token>".
func (s *Server) Token() string { return s.token }

// Handler is the full API, for httptest or embedding in your own http.Server.
func (s *Server) Handler() http.Handler { return s.handler }

// ShutdownRequested is closed when a client calls POST /v1/shutdown.
func (s *Server) ShutdownRequested() <-chan struct{} { return s.shutdownCh }

// RequestShutdown asks Serve to stop (same effect as POST /v1/shutdown).
func (s *Server) RequestShutdown() { s.shutdownOnce.Do(func() { close(s.shutdownCh) }) }

// Close cancels running downloads, waits for them to clean up, and stops background work.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		s.hub.close()
		s.stop()
		done := make(chan struct{})
		go func() { s.wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
		}
		s.note("engine stopped")
		s.activity.close()
	})
}

// Listen opens a loopback-only listener. addr "" means 127.0.0.1 on a random port.
func Listen(addr string) (net.Listener, error) {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if host != "localhost" {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("server: refusing to listen on %q: only loopback addresses are allowed", host)
		}
	}
	return net.Listen("tcp", addr)
}

// Serve serves on ln until ctx is cancelled or a client requests shutdown, then
// stops gracefully: running downloads are cancelled and their temp files removed.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	srv := &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
		// No WriteTimeout: scans can take a minute and /v1/events never ends.
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		s.Close()
		return err
	case <-ctx.Done():
	case <-s.shutdownCh:
	}
	s.Close() // cancels jobs, ends SSE streams
	sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		srv.Close()
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Server) logf(f string, a ...any) {
	if s.cfg.Logf != nil {
		s.cfg.Logf(f, a...)
	}
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/health", s.handleHealth)
	mux.HandleFunc("GET /v1/settings", s.handleSettingsGet)
	mux.HandleFunc("PUT /v1/settings", s.handleSettingsPut)
	mux.HandleFunc("POST /v1/scan", s.handleScan)
	mux.HandleFunc("POST /v1/downloads", s.handleDownloadCreate)
	mux.HandleFunc("POST /v1/plan", s.handlePlan)
	mux.HandleFunc("GET /v1/downloads", s.handleDownloadList)
	mux.HandleFunc("GET /v1/downloads/{id}", s.handleDownloadGet)
	mux.HandleFunc("POST /v1/downloads/{id}/cancel", s.handleDownloadCancel)
	mux.HandleFunc("POST /v1/downloads/{id}/pause", s.handleDownloadPause)
	mux.HandleFunc("POST /v1/downloads/{id}/resume", s.handleDownloadResume)
	mux.HandleFunc("POST /v1/downloads/{id}/move", s.handleDownloadMove)
	mux.HandleFunc("DELETE /v1/downloads/{id}", s.handleDownloadDelete)
	mux.HandleFunc("GET /v1/events", s.handleEvents)
	mux.HandleFunc("POST /v1/queue/start", s.handleQueueStart)
	mux.HandleFunc("POST /v1/queue/stop", s.handleQueueStop)
	mux.HandleFunc("GET /v1/queues", s.handleQueueList)
	mux.HandleFunc("POST /v1/queues", s.handleQueueCreate)
	mux.HandleFunc("PATCH /v1/queues/{qid}", s.handleQueueUpdate)
	mux.HandleFunc("POST /v1/queues/{qid}/start", s.handleQueueRun)
	mux.HandleFunc("POST /v1/queues/{qid}/stop", s.handleQueueRun)
	mux.HandleFunc("DELETE /v1/queues/{qid}", s.handleQueueDelete)
	mux.HandleFunc("POST /v1/downloads/{id}/queue", s.handleDownloadToQueue)
	mux.HandleFunc("POST /v1/shutdown", s.handleShutdown)
	mux.HandleFunc("POST /v1/browser/{id}/scan", s.handleBrowserScan)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, newErr(http.StatusNotFound, "not_found", "no such endpoint"))
	})
	return s.guard(mux)
}

// guard runs before every handler: Host check, no browser origins, token.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !loopbackHost(r.Host) {
			writeErr(w, newErr(http.StatusForbidden, "forbidden_host", "requests must use a loopback host name"))
			return
		}
		if r.Header.Get("Origin") != "" {
			writeErr(w, newErr(http.StatusForbidden, "forbidden_origin", "browser cross-origin requests are not allowed"))
			return
		}
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(got), []byte(s.token)) != 1 {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mediadetect"`)
			writeErr(w, newErr(http.StatusUnauthorized, "unauthorized", "missing or wrong token"))
			return
		}
		if r.Method != http.MethodGet && r.URL.Path != "/v1/plan" {
			s.note("%s %s, by: %s", r.Method, r.URL.Path, origin(r))
		} else if r.URL.Path == "/v1/events" {
			s.note("window connected")
		}
		next.ServeHTTP(w, r)
	})
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
