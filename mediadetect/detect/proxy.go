package detect

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
)

// The proxy every connection of the engine goes through: scans, size checks and
// downloads (the Go HTTP clients all use http.DefaultTransport or a clone of it,
// whose Proxy is ProxyFor), yt-dlp (YtDlpArgs) and ffmpeg (FFmpegProxyArgs). nil
// means none: connections go direct, and yt-dlp is told so, rather than picking
// up a proxy of its own from Windows.
var proxy atomic.Pointer[url.URL]

func init() {
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.Proxy = ProxyFor
	}
}

// ParseProxy checks a proxy address: "" (none), or scheme://[user:password@]host:port
// with scheme http, https, socks5 or socks5h. A bare host:port means http.
func ParseProxy(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		raw = "http://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("the proxy address is not valid")
	}
	switch u.Scheme = strings.ToLower(u.Scheme); u.Scheme {
	case "http", "https", "socks5", "socks5h":
	default:
		return nil, fmt.Errorf("proxy type %q is not supported (use http, https or socks5)", u.Scheme)
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host == "" {
		return nil, errors.New("the proxy address needs a host and a port, like 127.0.0.1:8080")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return nil, errors.New("the proxy port must be a number from 1 to 65535")
	}
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("a proxy address is only scheme://host:port")
	}
	u.Path = ""
	return u, nil
}

// SetProxy sets the proxy (see ParseProxy); "" means none. Connections already
// open keep their way; new ones take the new proxy.
func SetProxy(raw string) error {
	u, err := ParseProxy(raw)
	if err != nil {
		return err
	}
	proxy.Store(u)
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.CloseIdleConnections()
	}
	return nil
}

// Proxy is the proxy now set, nil for none. Do not change it.
func Proxy() *url.URL { return proxy.Load() }

// ProxyShown is the proxy for logs and settings: without its password.
func ProxyShown() string {
	u := proxy.Load()
	if u == nil {
		return ""
	}
	c := *u
	if c.User != nil {
		c.User = url.User(c.User.Username())
	}
	return c.String()
}

// ProxyFor is an http.Transport Proxy function: the proxy, except for the
// computer itself (the engine's own API, a local test server).
func ProxyFor(req *http.Request) (*url.URL, error) {
	u := proxy.Load()
	if u == nil || isLoopback(req.URL.Hostname()) {
		return nil, nil
	}
	return u, nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ErrFFmpegSOCKS: ffmpeg can only use an HTTP proxy. A stream that needs ffmpeg
// fails with this instead of quietly going around the proxy.
var ErrFFmpegSOCKS = errors.New("this stream is fetched by ffmpeg, which cannot use a SOCKS proxy: use an HTTP proxy in Settings for it")

// FFmpegProxyArgs are the ffmpeg input options for the proxy (before -i), for
// reading rawURL.
func FFmpegProxyArgs(rawURL string) ([]string, error) {
	u := proxy.Load()
	if u == nil {
		return nil, nil
	}
	if t, err := url.Parse(rawURL); err == nil && isLoopback(t.Hostname()) {
		return nil, nil
	}
	if u.Scheme != "http" {
		return nil, ErrFFmpegSOCKS // ffmpeg's -http_proxy speaks plain HTTP to the proxy only
	}
	return []string{"-http_proxy", u.String()}, nil
}
