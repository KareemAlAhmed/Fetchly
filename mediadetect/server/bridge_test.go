package server

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"mediadetect/detect"
)

// loginSite is a detector for a site that lists its video only to a signed-in
// user, as yt-dlp reports it, and notes the cookies it was given.
type loginSite struct {
	mu  *sync.Mutex
	got *[][]detect.Cookie
}

func (loginSite) Name() string  { return "loginsite" }
func (loginSite) Priority() int { return 50 }
func (l loginSite) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	l.mu.Lock()
	*l.got = append(*l.got, c.Cookies)
	l.mu.Unlock()
	for _, ck := range c.Cookies {
		if ck.Name == "session" && ck.Value == "ok" {
			return []detect.MediaItem{{Kind: detect.KindVideo, Title: "Members video", Variants: []detect.Variant{{URL: "https://video.test/m.mp4", Protocol: "http", Format: "mp4", Height: 720}}}}, nil
		}
	}
	c.Log("[yt-dlp] error: %s", detect.LoginNeeded)
	return nil, nil
}

// fakeExtension is the browser side of the bridge: it knows code (or not), and
// answers cookie requests with answer.
type fakeExtension struct {
	t       *testing.T
	ws      *wsConn
	trusted bool // the engine proved the code
	mu      sync.Mutex
	asked   []bridgeMsg
	answer  func(m bridgeMsg) bridgeMsg
	errCode string
}

func dialBridge(t *testing.T, base, origin string) (*wsConn, int) {
	t.Helper()
	u, _ := url.Parse(base)
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(c, "GET /browser/v1/bridge HTTP/1.1\r\nHost: %s\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nOrigin: %s\r\n\r\n", u.Host, origin)
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		c.Close()
		return nil, resp.StatusCode
	}
	if resp.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" {
		t.Fatalf("bad accept key %q", resp.Header.Get("Sec-WebSocket-Accept"))
	}
	return &wsConn{c: c, r: r, client: true}, resp.StatusCode
}

// connect pairs a fake extension with code and runs it until the connection ends.
func connect(t *testing.T, base, code string, answer func(bridgeMsg) bridgeMsg) *fakeExtension {
	t.Helper()
	ws, status := dialBridge(t, base, extOrigin)
	if ws == nil {
		t.Fatalf("bridge refused the extension: %d", status)
	}
	x := &fakeExtension{t: t, ws: ws, answer: answer}
	key, _ := pairingKey(code)
	read := func() bridgeMsg {
		raw, err := ws.Read()
		if err != nil {
			return bridgeMsg{Op: "closed"}
		}
		var m bridgeMsg
		json.Unmarshal(raw, &m)
		return m
	}
	send := func(m bridgeMsg) { b, _ := json.Marshal(m); ws.Write(b) }
	ch := read()
	if ch.Op != "challenge" {
		x.errCode = ch.Code
		return x
	}
	nx := "0123456789abcdef0123456789abcdef"
	send(bridgeMsg{Op: "hello", Nonce: nx, MAC: bridgeMAC(key, "x", ch.Nonce, nx)})
	w := read()
	if w.Op != "welcome" {
		x.errCode = w.Code
		return x
	}
	x.trusted = w.MAC == bridgeMAC(key, "e", nx, ch.Nonce)
	go func() {
		for {
			m := read()
			if m.Op == "closed" {
				return
			}
			if m.Op == "cookies" {
				x.mu.Lock()
				x.asked = append(x.asked, m)
				x.mu.Unlock()
				r := x.answer(m)
				r.Op, r.ID = "cookies", m.ID
				send(r)
			}
		}
	}()
	return x
}

func (x *fakeExtension) questions() []bridgeMsg {
	x.mu.Lock()
	defer x.mu.Unlock()
	return append([]bridgeMsg(nil), x.asked...)
}

func waitBridge(t *testing.T, s *Server, want string) {
	t.Helper()
	for i := 0; i < 100 && s.bridgeStatus() != want; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if got := s.bridgeStatus(); got != want {
		t.Fatalf("bridge status %q, want %q", got, want)
	}
}

var siteCookies = []detect.Cookie{
	{Domain: "127.0.0.1", HostOnly: true, Path: "/", Name: "session", Value: "ok"}, // the test site
	{Domain: "bank.test", Path: "/", Name: "bank", Value: "secret"}, // never the engine's to keep
}

func bridgeEnv(t *testing.T) (*env, *httptest.Server, string, *[][]detect.Cookie) {
	var mu sync.Mutex
	got := &[][]detect.Cookie{}
	code := NewPairingCode()
	e := newEnv(t, func(c *Config) {
		c.Detectors = []detect.Detector{loginSite{mu: &mu, got: got}}
		c.PairingCode = code
	})
	bp := httptest.NewServer(e.srv.BrowserHandler())
	t.Cleanup(bp.Close)
	return e, bp, code, got
}

func TestBridgeNeedsThePairingCode(t *testing.T) {
	e, bp, code, _ := bridgeEnv(t)
	if _, status := dialBridge(t, bp.URL, "https://evil.example"); status != http.StatusForbidden {
		t.Errorf("a web page reached the bridge: %d", status)
	}
	x := connect(t, bp.URL, NewPairingCode(), nil)
	if x.errCode != "bad_code" || e.srv.bridgeStatus() != "waiting" {
		t.Errorf("a wrong code: error %q, status %q", x.errCode, e.srv.bridgeStatus())
	}
	if k, _ := pairingKey(code); k == nil {
		t.Fatal("no key")
	}
	x = connect(t, bp.URL, strings.ToLower(code), func(bridgeMsg) bridgeMsg { return bridgeMsg{Error: "none"} })
	if !x.trusted {
		t.Error("the engine did not prove it knows the code")
	}
	waitBridge(t, e.srv, "connected")
	_, m, raw := e.do("GET", "/v1/settings", nil)
	if m["bridge"] != "connected" || strings.Contains(raw, code) {
		t.Errorf("settings: %s", raw)
	}
	// A new code drops the paired browser; unpairing turns it off.
	if c, _, _ := e.do("PUT", "/v1/settings", map[string]any{"pairing": "not a code"}); c != http.StatusBadRequest {
		t.Errorf("a bad code was taken: %d", c)
	}
	e.do("PUT", "/v1/settings", map[string]any{"pairing": NewPairingCode()})
	waitBridge(t, e.srv, "waiting")
	e.do("PUT", "/v1/settings", map[string]any{"pairing": ""})
	waitBridge(t, e.srv, "off")
	if x := connect(t, bp.URL, code, nil); x.errCode != "not_paired" {
		t.Errorf("unpaired: %q", x.errCode)
	}
}

func TestPastedLinkAsksTheBrowserForItsLogin(t *testing.T) {
	e, bp, code, got := bridgeEnv(t)
	allow := false
	x := connect(t, bp.URL, code, func(m bridgeMsg) bridgeMsg {
		if !m.Ask {
			return bridgeMsg{Error: "not_allowed"} // not a site the user always allowed
		}
		if !allow {
			return bridgeMsg{Error: "denied"}
		}
		return bridgeMsg{Cookies: siteCookies}
	})
	waitBridge(t, e.srv, "connected")

	// The user says no: no video, and the reason.
	_, m, raw := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page"})
	if n, _ := m["count"].(float64); n != 0 || !strings.Contains(raw, "chose not to share") {
		t.Errorf("denied: %s", raw)
	}
	// The user allows it: the scan is done again with the login.
	allow = true
	_, m, raw = e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page"})
	if n, _ := m["count"].(float64); n != 1 {
		t.Fatalf("allowed: %s", raw)
	}
	q := x.questions()
	if len(q) != 4 || q[0].Ask || !q[1].Ask || q[3].URL != e.media.URL+"/page" {
		t.Errorf("questions: %+v", q)
	}
	last := (*got)[len(*got)-1]
	if len(last) != 1 || last[0].Name != "session" {
		t.Errorf("the scan got %+v, want only the site's own cookie", last)
	}
}

func TestAlwaysAllowedSiteNeedsNoQuestion(t *testing.T) {
	e, bp, code, got := bridgeEnv(t)
	x := connect(t, bp.URL, code, func(m bridgeMsg) bridgeMsg { return bridgeMsg{Cookies: siteCookies} })
	waitBridge(t, e.srv, "connected")
	_, m, raw := e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page"})
	if n, _ := m["count"].(float64); n != 1 || len(*got) != 1 {
		t.Fatalf("want one scan with the login: %s (scans %d)", raw, len(*got))
	}
	if q := x.questions(); len(q) != 1 || q[0].Ask {
		t.Errorf("questions: %+v", q)
	}

	// Browser logins turned off in Settings: the browser is not asked.
	e.do("PUT", "/v1/settings", map[string]any{"browser_logins": false})
	e.do("POST", "/v1/scan", map[string]any{"url": e.media.URL + "/page"})
	if q := x.questions(); len(q) != 1 {
		t.Errorf("asked with browser logins off: %+v", q)
	}
}
