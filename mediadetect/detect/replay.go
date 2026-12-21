package detect

import (
	"net/url"
	"strings"
)

// ReplayHeaders are the headers to send for rawURL, as the browser sent them:
// those of the request the browser was seen making to it (Cookie, Referer,
// User-Agent, Origin, Authorization), or, when it was not seen, the browser's
// cookies for it if the page came with them. nil when there are none, as for a
// page scanned by address alone.
func ReplayHeaders(p *Page, c *Client, rawURL string) map[string]string {
	h := map[string]string{}
	for _, r := range p.Observed {
		if r.URL == rawURL {
			for k, v := range r.Headers {
				h[k] = v
			}
			break
		}
	}
	if c != nil && len(c.Cookies) > 0 && headerValue(h, "Cookie") == "" {
		if u, err := url.Parse(rawURL); err == nil {
			if ck := CookieHeader(c.Cookies, u); ck != "" {
				h["Cookie"] = ck
			}
		}
	}
	if len(h) == 0 {
		return nil
	}
	return h
}

// HeadersFor moves headers meant for from to a request to to (a quality's
// playlist, a segment): with the browser's cookies at hand, Cookie becomes the
// one the browser would send to; without them, the Cookie and Authorization
// sent to from are kept only on the same site, as a browser keeps a site's
// login to itself. The map given is not changed.
func HeadersFor(h map[string]string, from, to string, cookies []Cookie) map[string]string {
	if len(h) == 0 && len(cookies) == 0 {
		return h
	}
	out := make(map[string]string, len(h)+1)
	for k, v := range h {
		out[k] = v
	}
	tu, err := url.Parse(to)
	if err != nil {
		return out
	}
	if len(cookies) > 0 {
		deleteHeader(out, "Cookie")
		if ck := CookieHeader(cookies, tu); ck != "" {
			out["Cookie"] = ck
		}
	} else if fu, err := url.Parse(from); err != nil || !SameSite(fu.Hostname(), tu.Hostname()) {
		deleteHeader(out, "Cookie")
	}
	if fu, err := url.Parse(from); err != nil || !SameSite(fu.Hostname(), tu.Hostname()) {
		deleteHeader(out, "Authorization")
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SameSite reports whether two hosts belong to one site: the same host, or
// hosts under the same domain (video.example.com and cdn.example.com).
func SameSite(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || (a != "" && site(a) == site(b))
}

// site is a host's domain: its last two labels, or three under a short
// second-level label such as "co.uk" or "com.au".
func site(host string) string {
	if strings.Trim(host, "0123456789.") == "" || strings.Contains(host, ":") {
		return host // an IP address
	}
	l := strings.Split(host, ".")
	n := 2
	if len(l) >= 3 && len(l[len(l)-2]) <= 3 && len(l[len(l)-1]) == 2 {
		n = 3
	}
	if len(l) <= n {
		return host
	}
	return strings.Join(l[len(l)-n:], ".")
}

func headerValue(h map[string]string, name string) string {
	for k, v := range h {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func deleteHeader(h map[string]string, name string) {
	for k := range h {
		if strings.EqualFold(k, name) {
			delete(h, k)
		}
	}
}
