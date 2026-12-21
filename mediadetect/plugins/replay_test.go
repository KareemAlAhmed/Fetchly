package plugins

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"mediadetect/detect"
)

// A site whose playlists answer only the browser: with its login cookie and
// the page as Referer, the way a signed-in stream works.
func lockedStreamSite(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	locked := func(body, mime string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !strings.Contains(r.Header.Get("Cookie"), "session=ok") || !strings.HasSuffix(r.Header.Get("Referer"), "/watch") {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", mime)
			w.Write([]byte(body))
		}
	}
	mux.HandleFunc("/live/master.m3u8", locked("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\n360/i.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2800000,RESOLUTION=1280x720\nhttps://cdn.other.test/720/i.m3u8\n", "application/vnd.apple.mpegurl"))
	mux.HandleFunc("/live/manifest.mpd", locked(`<?xml version="1.0"?><MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT10S"><Period><AdaptationSet mimeType="video/mp4"><Representation id="v1" bandwidth="1000000" width="1280" height="720" codecs="avc1.4d401f"><BaseURL>v.mp4</BaseURL></Representation></AdaptationSet></Period></MPD>`, "application/dash+xml"))
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func TestStreamsAreFetchedWithTheBrowsersHeaders(t *testing.T) {
	s := lockedStreamSite(t)
	page, _ := url.Parse(s.URL + "/watch")
	browser := map[string]string{"Cookie": "session=ok", "Referer": s.URL + "/watch", "User-Agent": "Browser/1.0", "Origin": s.URL}
	p := &detect.Page{URL: page, Observed: []detect.Request{
		{URL: s.URL + "/live/master.m3u8", MIME: "application/vnd.apple.mpegurl", Headers: browser},
		{URL: s.URL + "/live/manifest.mpd", MIME: "application/dash+xml", Headers: browser},
	}}
	c := detect.NewClient()

	hlsItems, _ := HLS{}.Detect(context.Background(), p, c)
	if len(hlsItems) != 1 || len(hlsItems[0].Variants) != 2 {
		t.Fatalf("HLS: want 1 item with 2 qualities, got %+v", hlsItems)
	}
	same, other := hlsItems[0].Variants[0], hlsItems[0].Variants[1]
	if same.Headers["Cookie"] != "session=ok" || same.Headers["User-Agent"] != "Browser/1.0" || same.Headers["Origin"] != s.URL {
		t.Errorf("a quality on the same site should replay the browser's headers, got %v", same.Headers)
	}
	if _, ok := other.Headers["Cookie"]; ok || other.Headers["User-Agent"] != "Browser/1.0" {
		t.Errorf("a quality on another site must not get this site's cookie, got %v", other.Headers)
	}

	dashItems, _ := DASH{}.Detect(context.Background(), p, c)
	if len(dashItems) != 1 || dashItems[0].Variants[0].Headers["Cookie"] != "session=ok" {
		t.Fatalf("DASH: want the quality with the browser's headers, got %+v", dashItems)
	}

	// Without the browser's headers the site refuses: nothing is found.
	bare := &detect.Page{URL: page, Observed: []detect.Request{{URL: s.URL + "/live/master.m3u8", MIME: "application/vnd.apple.mpegurl"}}}
	if items, _ := (HLS{}).Detect(context.Background(), bare, c); len(items) != 0 {
		t.Errorf("the locked playlist should not open without the browser's cookie, got %+v", items)
	}
}

// A page sent from the browser with its cookies, the playlist only found in the
// page: the cookies the browser holds for the playlist are sent.
func TestStreamsInAPageGetTheBrowsersCookies(t *testing.T) {
	s := lockedStreamSite(t)
	page, _ := url.Parse(s.URL + "/watch")
	host := page.Hostname()
	p := &detect.Page{URL: page, Body: []byte(`<script>var src = "` + s.URL + `/live/master.m3u8";</script>`)}
	c := detect.NewClient()
	c.Cookies = []detect.Cookie{{Domain: host, HostOnly: true, Path: "/", Name: "session", Value: "ok"}, {Domain: "elsewhere.test", Name: "x", Value: "y"}}

	items, _ := HLS{}.Detect(context.Background(), p, c)
	if len(items) != 1 || len(items[0].Variants) != 2 {
		t.Fatalf("want 1 item with 2 qualities, got %+v", items)
	}
	if got := items[0].Variants[0].Headers["Cookie"]; got != "session=ok" {
		t.Errorf("want only this site's cookie, got %q", got)
	}
	if got, ok := items[0].Variants[1].Headers["Cookie"]; ok {
		t.Errorf("the quality on another site has no cookie of its own, got %q", got)
	}
}

// "Grab all links": every file picked in the browser is a row of its own, under
// its own name, pictures included, even when names look like ids and the files
// share a type.
func TestPickedLinksStayApartUnderTheirOwnNames(t *testing.T) {
	page, _ := url.Parse("https://site.test/downloads")
	p := &detect.Page{URL: page, Title: "Downloads - Site", Observed: []detect.Request{
		{URL: "https://site.test/files/clip1.mp4", Wanted: true, Name: "clip1.mp4"},
		{URL: "https://site.test/files/clip2.mp4", Wanted: true},
		{URL: "https://site.test/files/photo.png", Wanted: true, Name: "photo.png", Size: 50000},
		{URL: "https://site.test/files/setup.exe", Wanted: true, Name: "setup.exe"},
	}}
	items, err := detect.NewScanner(nil, Sniffed{}).ScanPage(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	res := detect.Tidy(items, detect.TidyOptions{})
	var got []string
	for _, it := range res.Items {
		got = append(got, string(it.Kind)+":"+it.Title)
	}
	want := "video:clip1 video:clip2 image:photo program:setup" // video, audio, then the rest in link order
	if strings.Join(got, " ") != want || res.HiddenImages != 0 {
		t.Errorf("got %v (hidden images %d), want %s", got, res.HiddenImages, want)
	}

	// One file picked alone, with a name that says nothing: it takes the page's title.
	one := &detect.Page{URL: page, Title: "Night walk - Site", Observed: []detect.Request{{URL: "https://site.test/v/videoplayback.mp4?id=a8f7", Wanted: true}}}
	items, _ = detect.NewScanner(nil, Sniffed{}).ScanPage(context.Background(), one)
	if len(items) != 1 || items[0].Title != "Night walk" {
		t.Errorf("a lone picked video should be named after the page, got %+v", items)
	}
}

// A stream's playlist picked in the browser is listed as the stream, not also as a file.
func TestAPickedPlaylistIsNotAlsoAFile(t *testing.T) {
	s := lockedStreamSite(t)
	page, _ := url.Parse(s.URL + "/watch")
	p := &detect.Page{URL: page, Observed: []detect.Request{{URL: s.URL + "/live/master.m3u8", MIME: "application/vnd.apple.mpegurl", Wanted: true, Name: "master.m3u8",
		Headers: map[string]string{"Cookie": "session=ok", "Referer": s.URL + "/watch"}}}}
	items, _ := detect.NewScanner(nil, HLS{}, Sniffed{}).ScanPage(context.Background(), p)
	if len(items) != 1 || items[0].Kind != detect.KindVideo {
		t.Errorf("want only the stream, got %+v", items)
	}
}
