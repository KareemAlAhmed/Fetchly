// mediadetectd runs mediadetect as a local HTTP/JSON service for a UI to talk to.
//
// On startup it prints exactly one line to stdout, then stays quiet:
//
//	{"event":"ready","addr":"127.0.0.1:53211","port":53211,"token":"..."}
//
// The parent process reads that line to learn the port and the secret token.
// Everything else (logs) goes to stderr. With -exit-on-stdin-close the service
// shuts down when its parent dies or closes the pipe, so it is never orphaned.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"mediadetect/detect"
	"mediadetect/download"
	"mediadetect/server"
)

var version = "dev" // set with -ldflags "-X main.version=1.2.3"

func main() {
	addr := flag.String("addr", "127.0.0.1:0", "loopback address to listen on (port 0 = pick a free one)")
	out := flag.String("out", "", "default download folder (default: ./downloads)")
	token := flag.String("token", "", "use this token instead of a random one (prefer $MEDIADETECT_TOKEN: flags show up in process lists)")
	ffmpeg := flag.String("ffmpeg", "", "path to ffmpeg")
	ytdlp := flag.String("ytdlp", "", "path to yt-dlp")
	conns := flag.Int("conns", 8, "default parallel connections per download")
	scanTTL := flag.Duration("scan-ttl", time.Hour, "how long a scan_id stays valid, e.g. 30m, 2h")
	maxScans := flag.Int("max-scans", 64, "how many scans to remember (the oldest is dropped first)")
	stateDir := flag.String("state", "", "folder that keeps the download list across restarts, so downloads can be resumed (default: in memory only)")
	maxActive := flag.Int("max-active", 3, "how many downloads run at once; the rest wait in the queue")
	speedLimit := flag.Int64("speed-limit", 0, "most bytes per second for all downloads together (0 = no limit)")
	noLogins := flag.Bool("no-browser-logins", false, "ignore the browser's cookies sent with a page (sites that need a login then fail)")
	activityLog := flag.String("log", "", "write the activity log (what was handed over, scanned, added, started, removed, and why) to this file")
	exitOnStdin := flag.Bool("exit-on-stdin-close", false, "shut down when stdin is closed (for use as a child process)")
	verbose := flag.Bool("v", false, "log requests' effects to stderr")
	browserAddr := flag.String("browser-addr", server.DefaultBrowserAddr, "loopback address for the browser extension (empty = off)")
	flag.Parse()

	if *token == "" {
		*token = os.Getenv("MEDIADETECT_TOKEN")
	}
	if *out == "" {
		*out = "downloads"
	}
	absOut, err := filepath.Abs(*out)
	if err != nil {
		fatal(err)
	}

	cfg := server.Config{
		Token: *token, DefaultOutDir: absOut, FFmpegPath: *ffmpeg, YtDlpPath: *ytdlp,
		Conns: *conns, Version: version, ScanTTL: *scanTTL, MaxScans: *maxScans,
		StateDir:        *stateDir,
		MaxActive:       *maxActive,
		NoBrowserLogins: *noLogins,
		ActivityLog:     *activityLog,
	}
	if *speedLimit > 0 {
		download.SpeedLimit.Set(max(*speedLimit, download.MinSpeedLimit))
	}
	// The proxy comes in the environment, not as a flag: its password stays off the
	// command line. PUT /v1/settings {"proxy"} changes it later.
	if p := os.Getenv("MEDIADETECT_PROXY"); p != "" {
		os.Unsetenv("MEDIADETECT_PROXY")
		if err := detect.SetProxy(p); err != nil {
			fatal(fmt.Errorf("MEDIADETECT_PROXY: %w", err))
		}
	}
	// The browser pairing code too (see server/bridge.go): it is a secret.
	if c, ok := os.LookupEnv("MEDIADETECT_PAIRING"); ok {
		os.Unsetenv("MEDIADETECT_PAIRING")
		cfg.PairingCode = c
	}
	if *verbose {
		cfg.Logf = func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	}
	srv, err := server.New(cfg)
	if err != nil {
		fatal(err)
	}
	ln, err := server.Listen(*addr)
	if err != nil {
		fatal(err)
	}

	ready, _ := json.Marshal(map[string]any{
		"event": "ready", "addr": ln.Addr().String(), "port": ln.Addr().(*net.TCPAddr).Port, "token": srv.Token(),
	})
	fmt.Println(string(ready))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *exitOnStdin {
		go func() {
			io.Copy(io.Discard, os.Stdin) // returns when the parent closes the pipe or exits
			srv.RequestShutdown()
		}()
	}
	if *browserAddr != "" {
		// The extension's port. Taken (another Fetchly engine, say): the app works
		// without it, and the extension says Fetchly is not running.
		if bln, err := server.Listen(*browserAddr); err != nil {
			fmt.Fprintln(os.Stderr, "browser port:", err)
		} else {
			go func() {
				if err := srv.ServeBrowser(ctx, bln); err != nil {
					fmt.Fprintln(os.Stderr, "browser port:", err)
				}
			}()
		}
	}
	if err := srv.Serve(ctx, ln); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
