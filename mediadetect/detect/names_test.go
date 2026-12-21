package detect

import (
	"net/url"
	"testing"
)

func TestMeaninglessName(t *testing.T) {
	for name, want := range map[string]bool{
		"":                        true,
		"videoplayback":           true,
		"master.m3u8":             true,
		"index_720":               true,
		"1234567":                 true,
		"dQw4w9WgXcQ":             true,
		"a8f7d9e2b1":              true,
		"f3a9c1d2-77b0-4e1a-9c3d": true,
		"aqbzkd12":                true,
		"720p":                    true,
		"My Holiday Clip":         false,
		"Big_Buck_Bunny_1080_10s": false,
		"mov_bbb":                 false,
		"horse":                   false,
		"Me at the zoo":           false,
		"سأظل طول العمر بابك أقرع": false,
		"setup_x64": false,
		"CAFE":      false,
	} {
		if got := MeaninglessName(name); got != want {
			t.Errorf("MeaninglessName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestBestPageTitle(t *testing.T) {
	u, _ := url.Parse("https://player.vimeo.com/video/1")
	cases := []struct {
		tab, body, want string
	}{
		{"My Clip - Vimeo", "", "My Clip"},
		{"", `<html><head><title>Ignored | Vimeo</title><meta property="og:title" content="The &amp; Clip"></head>`, "The & Clip"},
		{"", `<title>  Night   walk | Vimeo  </title>`, "Night walk"},
		{"A - B - Vimeo", "", "A - B"},
		{"Talk - Part 2", "", "Talk - Part 2"}, // the last part is not the site
	}
	for _, c := range cases {
		if got := bestPageTitle(&Page{URL: u, Title: c.tab, Body: []byte(c.body)}); got != c.want {
			t.Errorf("tab %q body %q: got %q, want %q", c.tab, c.body, got, c.want)
		}
	}
	eg, _ := url.Parse("https://www.masrawy.com.eg/v/1")
	if got := bestPageTitle(&Page{URL: eg, Title: "خبر اليوم - Masrawy"}); got != "خبر اليوم" {
		t.Errorf("com.eg site: %q", got)
	}
}
