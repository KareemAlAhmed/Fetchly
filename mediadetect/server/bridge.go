package server

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"mediadetect/detect"
)

// ---------- the paired browser bridge ----------
//
// Links pasted into Fetchly (or copied) come without the browser's login. With
// the bridge, the engine can ask the browser extension for the cookies of the
// pasted link's site.
//
// The danger it guards against: any program on the PC can listen on the
// browser port when Fetchly is not running, or connect to it pretending to be
// the extension. So the two sides are paired once with a code the user copies
// from Fetchly's settings into the extension (128 random bits). On every
// connection each side proves it knows the code (HMAC-SHA256 over both sides'
// fresh nonces) before anything else is said: a program without the code gets
// no cookies, and cannot feed the engine cookies of its own.
//
// And the extension decides. It shares a site's login only after asking the
// user in a window of its own ("Allow once", "Always allow for this site",
// "Don't allow"), or for a site the user always allowed. Then even a program
// that stole the code from Fetchly's settings gets only those sites, not the
// logins Chrome's app-bound encryption protects.
//
// The engine asks only for links the Fetchly window scans (the token-protected
// API): quietly first (sites always allowed; no window), and with the window
// only when the scan found nothing because the site wants a login.
//
// Messages (JSON over the WebSocket at GET /browser/v1/bridge):
//
//	engine:    {"op":"challenge","nonce":Ne}
//	extension: {"op":"hello","nonce":Nx,"mac":HMAC(K,"x|"+Ne+"|"+Nx)}
//	engine:    {"op":"welcome","mac":HMAC(K,"e|"+Nx+"|"+Ne)}   or {"op":"error","code":"bad_code"|"not_paired"}
//	engine:    {"op":"cookies","id":1,"url":u,"ask":true,"why":"..."}
//	extension: {"op":"cookies","id":1,"cookies":[...]}   or {"op":"cookies","id":1,"error":"denied"|"none"|"not_allowed"|"timeout"}
//	extension: {"op":"ping"}  engine: {"op":"pong"}
//
// K = SHA-256("fetchly-pair-v1:" + the code without dashes, upper case).

const pairCodeLen = 26 // 16 bytes in base32, no padding

// NewPairingCode makes a fresh code, shown in groups of five: "ABCDE-FGHIJ-…".
func NewPairingCode() string {
	b := make([]byte, 16)
	rand.Read(b)
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b)
	var parts []string
	for len(s) > 5 {
		parts = append(parts, s[:5])
		s = s[5:]
	}
	return strings.Join(append(parts, s), "-")
}

// pairingKey checks a code and returns K; "" = unpaired (nil key).
func pairingKey(code string) ([]byte, error) {
	c := strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(code))
	if c == "" {
		return nil, nil
	}
	if len(c) != pairCodeLen {
		return nil, errors.New("a pairing code has 26 letters and digits")
	}
	if _, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(c); err != nil {
		return nil, errors.New("that is not a pairing code")
	}
	k := sha256.Sum256([]byte("fetchly-pair-v1:" + c))
	return k[:], nil
}

func bridgeMAC(key []byte, parts ...string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.Join(parts, "|")))
	return hex.EncodeToString(m.Sum(nil))
}

type bridgeMsg struct {
	Op      string          `json:"op"`
	Nonce   string          `json:"nonce,omitempty"`
	MAC     string          `json:"mac,omitempty"`
	Code    string          `json:"code,omitempty"`
	ID      int64           `json:"id,omitempty"`
	URL     string          `json:"url,omitempty"`
	Ask     bool            `json:"ask,omitempty"`
	Why     string          `json:"why,omitempty"`
	Cookies []detect.Cookie `json:"cookies,omitempty"`
	Error   string          `json:"error,omitempty"`
}

type bridge struct {
	mu   sync.Mutex
	key  []byte
	conn *bridgeConn
}

type bridgeConn struct {
	ws      *wsConn
	mu      sync.Mutex
	next    int64
	pending map[int64]chan bridgeMsg
	done    chan struct{}
}

// SetPairing sets the pairing code ("" = unpaired). A connected extension is
// dropped: it has to prove the new code.
func (s *Server) SetPairing(code string) error {
	k, err := pairingKey(code)
	if err != nil {
		return err
	}
	s.bridge.mu.Lock()
	changed := !hmac.Equal(k, s.bridge.key)
	s.bridge.key = k
	old := s.bridge.conn
	if changed {
		s.bridge.conn = nil
	}
	s.bridge.mu.Unlock()
	if changed && old != nil {
		old.ws.Close()
	}
	if changed {
		if k == nil {
			s.note("browser bridge: unpaired")
		} else {
			s.note("browser bridge: paired with a new code")
		}
	}
	return nil
}

// bridgeStatus: "off" (not paired), "waiting" (paired, the browser not connected) or "connected".
func (s *Server) bridgeStatus() string {
	s.bridge.mu.Lock()
	defer s.bridge.mu.Unlock()
	switch {
	case s.bridge.key == nil:
		return "off"
	case s.bridge.conn == nil:
		return "waiting"
	}
	return "connected"
}

// handleBridge is GET /browser/v1/bridge on the browser port.
func (s *Server) handleBridge(w http.ResponseWriter, r *http.Request) {
	ws, err := wsAccept(w, r)
	if err != nil {
		writeErr(w, newErr(http.StatusBadRequest, "not_websocket", err.Error()))
		return
	}
	defer ws.Close()
	send := func(m bridgeMsg) error { b, _ := json.Marshal(m); return ws.Write(b) }

	s.bridge.mu.Lock()
	key := s.bridge.key
	s.bridge.mu.Unlock()
	if key == nil {
		send(bridgeMsg{Op: "error", Code: "not_paired"})
		return
	}
	nb := make([]byte, 16)
	rand.Read(nb)
	ne := hex.EncodeToString(nb)
	if send(bridgeMsg{Op: "challenge", Nonce: ne}) != nil {
		return
	}
	ws.c.SetReadDeadline(time.Now().Add(10 * time.Second))
	raw, err := ws.Read()
	if err != nil {
		return
	}
	var hello bridgeMsg
	if json.Unmarshal(raw, &hello) != nil || hello.Op != "hello" || len(hello.Nonce) < 16 ||
		!hmac.Equal([]byte(hello.MAC), []byte(bridgeMAC(key, "x", ne, hello.Nonce))) {
		s.note("browser bridge: a connection did not know the pairing code; refused")
		send(bridgeMsg{Op: "error", Code: "bad_code"})
		return
	}
	if send(bridgeMsg{Op: "welcome", MAC: bridgeMAC(key, "e", hello.Nonce, ne)}) != nil {
		return
	}
	ws.c.SetReadDeadline(time.Time{})

	bc := &bridgeConn{ws: ws, pending: map[int64]chan bridgeMsg{}, done: make(chan struct{})}
	s.bridge.mu.Lock()
	if !hmac.Equal(key, s.bridge.key) { // the code changed meanwhile
		s.bridge.mu.Unlock()
		return
	}
	old := s.bridge.conn
	s.bridge.conn = bc
	s.bridge.mu.Unlock()
	if old != nil {
		old.ws.Close() // the browser reconnected (a new service worker)
	} else {
		s.note("browser bridge: the browser connected")
	}
	defer func() {
		close(bc.done)
		s.bridge.mu.Lock()
		if s.bridge.conn == bc {
			s.bridge.conn = nil
			s.note("browser bridge: the browser disconnected")
		}
		s.bridge.mu.Unlock()
	}()

	for {
		// The extension pings every 20 s; a minute of silence is a dead connection.
		ws.c.SetReadDeadline(time.Now().Add(70 * time.Second))
		raw, err := ws.Read()
		if err != nil {
			return
		}
		var m bridgeMsg
		if json.Unmarshal(raw, &m) != nil {
			continue
		}
		switch m.Op {
		case "ping":
			send(bridgeMsg{Op: "pong"})
		case "cookies":
			bc.mu.Lock()
			ch := bc.pending[m.ID]
			delete(bc.pending, m.ID)
			bc.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		}
	}
}

// browserCookies asks the paired extension for the login of pageURL's site.
// ask: the extension may ask the user (a window); without it only a site the
// user always allowed is answered. It returns the cookies, or why there are
// none: "off" (not paired, not connected, or browser logins turned off),
// "none", "not_allowed", "denied", "timeout".
func (s *Server) browserCookies(ctx context.Context, pageURL string, ask bool, why string) ([]detect.Cookie, string) {
	u, err := url.Parse(pageURL)
	if err != nil || u.Hostname() == "" || !s.browserLogins.Load() {
		return nil, "off"
	}
	s.bridge.mu.Lock()
	bc := s.bridge.conn
	s.bridge.mu.Unlock()
	if bc == nil {
		return nil, "off"
	}
	ch := make(chan bridgeMsg, 1)
	bc.mu.Lock()
	bc.next++
	id := bc.next
	bc.pending[id] = ch
	bc.mu.Unlock()
	defer func() {
		bc.mu.Lock()
		delete(bc.pending, id)
		bc.mu.Unlock()
	}()
	b, _ := json.Marshal(bridgeMsg{Op: "cookies", ID: id, URL: u.String(), Ask: ask, Why: why})
	if bc.ws.Write(b) != nil {
		return nil, "off"
	}
	wait := 3 * time.Second
	if ask {
		wait = 75 * time.Second // the user reads the question and answers
	}
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case m := <-ch:
		if m.Error != "" {
			return nil, m.Error
		}
		// Only the site's own cookies, whatever was sent.
		var keep []detect.Cookie
		for _, c := range m.Cookies {
			if detect.SameSite(strings.TrimPrefix(c.Domain, "."), u.Hostname()) {
				keep = append(keep, c)
			}
		}
		if len(keep) == 0 {
			return nil, "none"
		}
		return keep, ""
	case <-bc.done:
		return nil, "off"
	case <-t.C:
		return nil, "timeout"
	case <-ctx.Done():
		return nil, "timeout"
	}
}

// scanPasted scans a link the window gives (pasted, copied, typed) with the
// browser's login when the bridge can get it: quietly for a site the user
// always allowed, and with the user's say-so when the site wants a login.
func (s *Server) scanPasted(ctx context.Context, req scanRequest) (*scan, *apiError) {
	if req.Page != nil || req.cookies != nil {
		return s.doScan(ctx, req)
	}
	host := hostOf(req.URL)
	if cs, _ := s.browserCookies(ctx, req.URL, false, ""); len(cs) > 0 {
		s.note("browser bridge: used the browser's login for %s (always allowed)", host)
		req.cookies = cs
		return s.doScan(ctx, req)
	}
	sc, e := s.doScan(ctx, req)
	if e != nil || len(sc.res.Items) > 0 || !hasLoginWarning(sc.warnings) || s.bridgeStatus() != "connected" {
		return sc, e
	}
	s.note("browser bridge: %s wants a login; asking the browser", host)
	cs, why := s.browserCookies(ctx, req.URL, true, "a link you added in Fetchly needs your login")
	if len(cs) == 0 {
		s.note("browser bridge: no login for %s (%s)", host, why)
		if msg := bridgeRefusal(why); msg != "" {
			sc.warnings = append([]string{msg}, sc.warnings...)
		}
		return sc, nil
	}
	s.note("browser bridge: used the browser's login for %s (allowed by the user)", host)
	req.cookies = cs
	return s.doScan(ctx, req)
}

func hasLoginWarning(ws []string) bool {
	for _, w := range ws {
		if strings.Contains(w, detect.LoginNeeded) {
			return true
		}
	}
	return false
}

func bridgeRefusal(why string) string {
	switch why {
	case "denied":
		return "This needs a signed-in account, and you chose not to share your browser's login with Fetchly."
	case "timeout":
		return "This needs a signed-in account. Fetchly asked your browser for its login, with no answer in time: look for the Fetchly window in your browser."
	case "none":
		return "This needs a signed-in account, and your browser is not signed in to this site. Sign in there, then try again."
	}
	return ""
}
