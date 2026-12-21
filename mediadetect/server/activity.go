package server

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mediadetect/detect"
)

// ---------- the activity log ----------
//
// A plain text file of what happened and why: what the browser handed over, what
// was scanned, every download added, started, finished or removed, and every change
// the app asked for with the action behind it (the X-Fetchly-Origin header: "New
// download: Download (Enter key)", "Clear finished"...). It is for finding out why
// something happened. Links are cut to their host, and no cookie, header or token
// is ever written. At 2 MB the file becomes <name>.old and a new one starts.

const (
	activityMax  = 2 << 20
	originHeader = "X-Fetchly-Origin"
)

type activityLog struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

func openActivityLog(path string) (*activityLog, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	a := &activityLog{path: path}
	if err := a.open(); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *activityLog) open() error {
	f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	st, _ := f.Stat()
	a.f, a.size = f, 0
	if st != nil {
		a.size = st.Size()
	}
	return nil
}

func (a *activityLog) write(line string) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.f == nil {
		return
	}
	if a.size > activityMax {
		a.f.Close()
		old := a.path + ".old"
		os.Remove(old)
		os.Rename(a.path, old)
		if err := a.open(); err != nil {
			a.f = nil
			return
		}
	}
	n, _ := fmt.Fprintf(a.f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), line)
	a.size += int64(n)
}

func (a *activityLog) close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.f != nil {
		a.f.Close()
		a.f = nil
	}
}

// note writes a line to the activity log (nothing when there is none).
func (s *Server) note(format string, args ...any) {
	if s.activity == nil {
		return
	}
	s.activity.write(oneLine(fmt.Sprintf(format, args...), 600))
}

// origin is the action in the app behind a request, as the app names it.
func origin(r *http.Request) string {
	o := oneLine(r.Header.Get(originHeader), 120)
	if o == "" {
		return "no action named"
	}
	return o
}

// hostOf keeps only the host of a link: enough to know the site, nothing private.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "?"
	}
	return u.Host
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max]) + "…"
	}
	return s
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// noteProxy writes the proxy now set to the activity log, without its password.
func (s *Server) noteProxy() {
	if shown := detect.ProxyShown(); shown != "" {
		s.note("proxy: %s", shown)
	} else {
		s.note("proxy: none, connections go direct")
	}
}

// proxyString is the whole proxy address (password too), "" for none: for telling a change.
func proxyString() string {
	if u := detect.Proxy(); u != nil {
		return u.String()
	}
	return ""
}
