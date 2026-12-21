package detect

import "testing"

func TestHeadersForKeepsALoginOnItsSite(t *testing.T) {
	h := map[string]string{"Cookie": "a=1", "Authorization": "Bearer t", "Referer": "https://www.example.com/w"}
	cases := []struct {
		to           string
		cookie, auth bool
	}{
		{"https://video.example.com/seg1.ts", true, true},
		{"https://example.com/seg1.ts", true, true},
		{"https://cdn.other.net/seg1.ts", false, false},
		{"https://media.example.co.uk/x", false, false},
	}
	for _, tc := range cases {
		got := HeadersFor(h, "https://video.example.com/master.m3u8", tc.to, nil)
		if _, ok := got["Cookie"]; ok != tc.cookie {
			t.Errorf("%s: cookie kept = %v, want %v", tc.to, ok, tc.cookie)
		}
		if _, ok := got["Authorization"]; ok != tc.auth {
			t.Errorf("%s: authorization kept = %v, want %v", tc.to, ok, tc.auth)
		}
		if got["Referer"] == "" {
			t.Errorf("%s: the Referer should always go", tc.to)
		}
	}
	if h["Cookie"] != "a=1" || len(h) != 3 {
		t.Errorf("the headers given were changed: %v", h)
	}
	if !SameSite("a.bbc.co.uk", "b.bbc.co.uk") || SameSite("bbc.co.uk", "itv.co.uk") || SameSite("1.2.3.4", "1.2.3.5") {
		t.Error("SameSite is wrong about co.uk or IP addresses")
	}
}
