package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"mediadetect/detect"
)

// apiError is the one error shape the API returns. Code is stable and meant for
// programs; Message is for people and may change.
type apiError struct {
	Status  int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *apiError) Error() string { return e.Code + ": " + e.Message }

func newErr(status int, code, msg string) *apiError {
	return &apiError{Status: status, Code: code, Message: msg}
}

// urlRe matches anything that looks like a URL. Signed media URLs and cookies
// must never reach the UI, and Go's network errors embed the full URL.
var urlRe = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.\-]*://[^\s"'<>]+`)

func redact(s string) string { return urlRe.ReplaceAllString(s, "<url>") }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, e *apiError) {
	writeJSON(w, e.Status, map[string]any{"error": e})
}

// proxyProblem rewords an error that came from the proxy (Go's "proxyconnect",
// a SOCKS failure, a 407, yt-dlp's "Unable to connect to proxy") so it says
// where to look. ok is false for other errors, or when no proxy is set.
func proxyProblem(msg string) (string, bool) {
	shown := detect.ProxyShown()
	if shown == "" {
		return msg, false
	}
	low := strings.ToLower(msg)
	if !strings.Contains(low, "proxy") && !strings.Contains(low, "socks") {
		return msg, false
	}
	if u := detect.Proxy(); u != nil {
		shown = u.Host
	}
	why := "it did not answer or refused the connection"
	switch {
	case strings.Contains(low, "407") || strings.Contains(low, "authentication"):
		why = "it wants a user name and password, or refused the ones given"
	case strings.Contains(low, "cannot use a socks proxy"):
		return msg, true
	}
	return fmt.Sprintf("Could not get through the proxy %s: %s. Check Settings → Proxy. (%s)", shown, why, msg), true
}
