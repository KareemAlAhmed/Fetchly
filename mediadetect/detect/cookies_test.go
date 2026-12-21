package detect

import (
	"net/url"
	"testing"
)

// The Cookie header is what the browser itself would send: domain and
// subdomains, host-only cookies to their host alone, secure ones over https, by path.
func TestCookieHeaderMatchesLikeABrowser(t *testing.T) {
	cs := []Cookie{
		{Domain: ".site.example", Path: "/", Name: "a", Value: "1"},
		{Domain: "www.site.example", HostOnly: true, Path: "/", Name: "b", Value: "2"},
		{Domain: ".site.example", Path: "/", Secure: true, Name: "c", Value: "3"},
		{Domain: ".site.example", Path: "/members", Name: "d", Value: "4"},
		{Domain: ".othersite.example", Path: "/", Name: "e", Value: "5"},
	}
	for _, tc := range []struct{ url, want string }{
		{"https://www.site.example/watch", "a=1; b=2; c=3"},
		{"http://www.site.example/watch", "a=1; b=2"},
		{"https://cdn.site.example/v.mp4", "a=1; c=3"},
		{"https://site.example/members/x", "a=1; c=3; d=4"},
		{"https://site.example/membersonly", "a=1; c=3"},
		{"https://notsite.example/", ""},
	} {
		u, _ := url.Parse(tc.url)
		if got := CookieHeader(cs, u); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.url, got, tc.want)
		}
	}
}
