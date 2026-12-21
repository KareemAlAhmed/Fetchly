package detect

import (
	"bufio"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Cookie is one browser cookie, as the browser extension reads it
// (chrome.cookies). Cookies only ever come from something the user did in the
// browser (sent a page to Fetchly); the engine never asks the browser for them.
type Cookie struct {
	Domain   string `json:"domain"`    // ".youtube.com", or "www.example.com" for a host-only cookie
	HostOnly bool   `json:"host_only"` // sent to Domain only, not to its subdomains
	Path     string `json:"path"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"http_only"`
	Expires  int64  `json:"expires"` // Unix seconds; 0 = a session cookie
	Name     string `json:"name"`
	Value    string `json:"value"`
}

// matches reports whether the browser would send c to u.
func (c Cookie) matches(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	dom := strings.ToLower(strings.TrimPrefix(c.Domain, "."))
	if dom == "" || (c.Secure && u.Scheme != "https") {
		return false
	}
	if host != dom && (c.HostOnly || !strings.HasSuffix(host, "."+dom)) {
		return false
	}
	p := c.Path
	if p == "" {
		p = "/"
	}
	up := u.EscapedPath()
	if up == "" {
		up = "/"
	}
	return up == p || strings.HasPrefix(up, strings.TrimSuffix(p, "/")+"/")
}

// CookieHeader is the Cookie header the browser would send to u ("" for none).
func CookieHeader(cookies []Cookie, u *url.URL) string {
	var parts []string
	for _, c := range cookies {
		if c.matches(u) {
			parts = append(parts, c.Name+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

// WriteCookieFile writes cookies to a new temporary file in the Netscape format
// yt-dlp reads (--cookies). The caller removes the file (remove) when yt-dlp is
// done; it is in the user's own temp folder.
func WriteCookieFile(cookies []Cookie) (path string, remove func(), err error) {
	f, err := os.CreateTemp("", "fetchly-cookies-*.txt")
	if err != nil {
		return "", nil, err
	}
	remove = func() { os.Remove(f.Name()) }
	w := bufio.NewWriter(f)
	fmt.Fprintln(w, "# Netscape HTTP Cookie File")
	clean := func(s string) string { return strings.NewReplacer("\t", " ", "\n", " ", "\r", " ").Replace(s) }
	tf := func(b bool) string {
		if b {
			return "TRUE"
		}
		return "FALSE"
	}
	for _, c := range cookies {
		dom := clean(c.Domain)
		if dom == "" || c.Name == "" {
			continue
		}
		sub := !c.HostOnly
		if sub && !strings.HasPrefix(dom, ".") {
			dom = "." + dom
		} else if !sub {
			dom = strings.TrimPrefix(dom, ".")
		}
		if c.HTTPOnly {
			dom = "#HttpOnly_" + dom
		}
		path := clean(c.Path)
		if path == "" {
			path = "/"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", dom, tf(sub), path, tf(c.Secure), max(c.Expires, 0), clean(c.Name), clean(c.Value))
	}
	if err = w.Flush(); err == nil {
		err = f.Close()
	} else {
		f.Close()
	}
	if err != nil {
		remove()
		return "", nil, err
	}
	return f.Name(), remove, nil
}

// LoginNeeded is the warning a scan gives when the site wants a signed-in
// account and no browser login came with the request.
const LoginNeeded = "this needs a signed-in account. Open the page in your browser, signed in, and use Fetchly's button there (the toolbar icon or right-click): Fetchly then uses your browser's login."

// SaysLoginNeeded reports whether yt-dlp's error output says the site wants a login.
func SaysLoginNeeded(stderr string) bool {
	s := strings.ToLower(stderr)
	for _, k := range []string{"--cookies", "sign in to", "log in to", "login required", "private video", "members-only", "join this channel", "requires authentication"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}
