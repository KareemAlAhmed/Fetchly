package detect

import (
	"bufio"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func TestParseProxy(t *testing.T) {
	good := map[string]string{
		"":                                "",
		"127.0.0.1:8080":                  "http://127.0.0.1:8080",
		"HTTP://proxy.lan:3128":           "http://proxy.lan:3128",
		"socks5://u:p%40ss@10.0.0.2:1080": "socks5://u:p%40ss@10.0.0.2:1080",
		"socks5h://[::1]:9050/":           "socks5h://[::1]:9050",
		"https://proxy.example:443":       "https://proxy.example:443",
	}
	for in, want := range good {
		u, err := ParseProxy(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		got := ""
		if u != nil {
			got = u.String()
		}
		if got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
	for _, bad := range []string{"ftp://h:21", "socks4://h:1080", "proxy.lan", "http://:8080", "http://h:0", "http://h:99999", "http://h:80/path", "http://h:x"} {
		if _, err := ParseProxy(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestProxyShownAndArgs(t *testing.T) {
	t.Cleanup(func() { SetProxy("") })
	if err := SetProxy("socks5://me:secret@10.0.0.2:1080"); err != nil {
		t.Fatal(err)
	}
	if s := ProxyShown(); s != "socks5://me@10.0.0.2:1080" {
		t.Errorf("shown %q", s)
	}
	if a := strings.Join(YtDlpArgs(""), " "); !strings.Contains(a, "--proxy socks5://me:secret@10.0.0.2:1080") {
		t.Errorf("yt-dlp args %q", a)
	}
	if _, err := FFmpegProxyArgs("https://cdn.example/a.m3u8"); err != ErrFFmpegSOCKS {
		t.Errorf("ffmpeg with socks: %v", err)
	}
	if a, err := FFmpegProxyArgs("http://127.0.0.1:5/a.m3u8"); err != nil || a != nil {
		t.Errorf("ffmpeg to loopback: %v %v", a, err)
	}
	SetProxy("http://10.0.0.3:3128")
	if a, _ := FFmpegProxyArgs("https://cdn.example/a.m3u8"); strings.Join(a, " ") != "-http_proxy http://10.0.0.3:3128" {
		t.Errorf("ffmpeg args %q", a)
	}
	SetProxy("")
	args := YtDlpArgs("")
	if i := indexOf(args, "--proxy"); i < 0 || args[i+1] != "" {
		t.Errorf("no proxy: yt-dlp must be told to go direct: %q", args)
	}
	if ProxyShown() != "" || Proxy() != nil {
		t.Error("proxy left set")
	}
}

func indexOf(a []string, s string) int {
	for i, x := range a {
		if x == s {
			return i
		}
	}
	return -1
}

// target is the "site": reached only through the proxies below, under the made-up
// host media.test (the proxy is not used for the computer's own addresses).
func target(t *testing.T) (addr string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "media bytes")
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

// httpProxy is a forward proxy that wants user:pass, and sends media.test to dst.
func httpProxy(t *testing.T, dst string, hits *atomic.Int32) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte("user:pass")) {
			w.Header().Set("Proxy-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusProxyAuthRequired)
			return
		}
		hits.Add(1)
		if r.URL.Hostname() != "media.test" {
			http.Error(w, "unknown host", http.StatusBadGateway)
			return
		}
		resp, err := http.DefaultTransport.(*http.Transport).Clone().RoundTrip(withHost(r, dst))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().String()
}

func withHost(r *http.Request, dst string) *http.Request {
	out, _ := http.NewRequest(r.Method, "http://"+dst+r.URL.Path, nil)
	return out
}

// socksProxy is a minimal SOCKS5 server (user/password auth, CONNECT only).
func socksProxy(t *testing.T, dst string, hits *atomic.Int32) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				hdr := make([]byte, 2)
				io.ReadFull(br, hdr)
				io.ReadFull(br, make([]byte, hdr[1])) // methods
				c.Write([]byte{5, 2})                 // user/password
				v := make([]byte, 2)
				io.ReadFull(br, v)
				user := make([]byte, v[1])
				io.ReadFull(br, user)
				pl, _ := br.ReadByte()
				pass := make([]byte, pl)
				io.ReadFull(br, pass)
				if string(user) != "user" || string(pass) != "pass" {
					c.Write([]byte{1, 1})
					return
				}
				c.Write([]byte{1, 0})
				req := make([]byte, 4)
				io.ReadFull(br, req)
				var host string
				switch req[3] {
				case 3:
					n, _ := br.ReadByte()
					h := make([]byte, n)
					io.ReadFull(br, h)
					host = string(h)
				case 1:
					ip := make([]byte, 4)
					io.ReadFull(br, ip)
					host = net.IP(ip).String()
				}
				pb := make([]byte, 2)
				io.ReadFull(br, pb)
				port := binary.BigEndian.Uint16(pb)
				if host != "media.test" {
					c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				_ = port
				hits.Add(1)
				up, err := net.Dial("tcp", dst)
				if err != nil {
					c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(up, br)
				io.Copy(c, up)
			}(c)
		}
	}()
	return ln.Addr().String()
}

// Every Go client of the engine goes through the proxy: the default client (scans,
// size checks) and a clone of the default transport (downloads); HTTP and SOCKS5,
// with a login.
func TestRequestsGoThroughTheProxy(t *testing.T) {
	t.Cleanup(func() { SetProxy("") })
	dst := target(t)
	_, port, _ := net.SplitHostPort(dst)
	site := "http://media.test:" + port + "/v.mp4"
	var hh, sh atomic.Int32
	hp, sp := httpProxy(t, dst, &hh), socksProxy(t, dst, &sh)

	get := func(c *http.Client) (string, error) {
		resp, err := c.Get(site)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return strconv.Itoa(resp.StatusCode) + " " + string(b), nil
	}
	clone := &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone()}

	for _, c := range []struct {
		name, proxy string
		hits        *atomic.Int32
	}{{"http", "http://user:pass@" + hp, &hh}, {"socks5h", "socks5h://user:pass@" + sp, &sh}} {
		if err := SetProxy(c.proxy); err != nil {
			t.Fatal(err)
		}
		for _, hc := range []*http.Client{http.DefaultClient, {Transport: http.DefaultTransport.(*http.Transport).Clone()}} {
			if got, err := get(hc); err != nil || got != "200 media bytes" {
				t.Errorf("%s: %q %v", c.name, got, err)
			}
		}
		if n := c.hits.Load(); n < 1 {
			t.Errorf("%s proxy saw %d requests", c.name, n)
		}
	}

	// A transport cloned before the change follows it too (downloads clone per job).
	SetProxy("http://user:wrong@" + hp)
	if got, _ := get(clone); !strings.HasPrefix(got, "407") {
		t.Errorf("wrong password: %q", got)
	}
	// None: direct, so media.test is not found.
	SetProxy("")
	if _, err := get(http.DefaultClient); err == nil {
		t.Error("media.test reached without a proxy")
	}
}
