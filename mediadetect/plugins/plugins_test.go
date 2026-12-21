package plugins

import (
	"context"
	"net/url"
	"testing"

	"mediadetect/detect"
	"mediadetect/download"
)

// A browser host that already has the page and its network log: no fetching needed.
func TestScanPageWithObservedRequests(t *testing.T) {
	u, _ := url.Parse("https://site.example/watch")
	page := &detect.Page{
		URL:         u,
		ContentType: "text/html",
		Body: []byte(`<meta property="og:image" content="/thumb.jpg">
			<img srcset="/s-480.jpg 480w, /s-960.jpg 960w">`),
		Observed: []detect.Request{
			{URL: "https://cdn.example/clip.mp4", MIME: "video/mp4", Size: 5_000_000,
				Headers: map[string]string{"Cookie": "sid=abc", "User-Agent": "Browsely/1"}},
			{URL: "https://cdn.example/pixel.gif", MIME: "image/gif", Size: 43}, // tracking pixel
			{URL: "https://cdn.example/app.js", MIME: "application/javascript"},
		},
	}
	s := detect.NewScanner(nil, HLS{}, Sniffed{}, HTMLTags{}, Direct{}) // no YtDlp: no external process in tests
	items, err := s.ScanPage(context.Background(), page)
	if err != nil {
		t.Fatal(err)
	}

	var video *detect.Variant
	imgs := 0
	for _, it := range items {
		for i, v := range it.Variants {
			if it.Kind == detect.KindVideo {
				video = &it.Variants[i]
			}
			if it.Kind == detect.KindImage {
				imgs++
			}
			if v.URL == "https://cdn.example/pixel.gif" || v.URL == "https://cdn.example/app.js" {
				t.Errorf("noise leaked through: %s", v.URL)
			}
		}
	}
	if video == nil || video.Headers["Cookie"] != "sid=abc" || video.Size != 5_000_000 {
		t.Fatalf("observed video should keep size and replayable headers, got %+v", video)
	}
	if imgs != 3 { // og:image + two srcset sizes
		t.Fatalf("want 3 image variants, got %d", imgs)
	}
}

func TestParseMaster(t *testing.T) {
	base, _ := url.Parse("https://x.example/v/master.m3u8")
	items := masterItems(base, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\n360/i.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2800000,RESOLUTION=1280x720\n720/i.m3u8\n", "", nil)
	if len(items) != 1 {
		t.Fatalf("%+v", items)
	}
	vs := items[0].Variants
	if len(vs) != 2 || vs[1].Label != "720p" || vs[1].URL != "https://x.example/v/720/i.m3u8" || vs[1].Bitrate != 2800000 || vs[1].VideoOnly {
		t.Fatalf("%+v", vs)
	}
}

func TestHLSSeparateAudioTracks(t *testing.T) {
	base, _ := url.Parse("https://x.example/v/master.m3u8")
	items := masterItems(base, `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="Deutsch",LANGUAGE="de",URI="audio/de.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aac",NAME="English",LANGUAGE="en",DEFAULT=YES,URI="audio/en.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1920x1080,FRAME-RATE=50,CODECS="avc1.640028,mp4a.40.2",AUDIO="aac"
1080/i.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=900000,CODECS="avc1.4d401e,mp4a.40.2",AUDIO="aac"
low/i.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=64000,CODECS="mp4a.40.5"
audio-only.m3u8
`, "https://x.example/watch", nil)
	if len(items) != 2 {
		t.Fatalf("%d items: %+v", len(items), items)
	}
	vs, as := items[0].Variants, items[1].Variants
	if len(vs) != 2 || vs[0].Label != "1080p50" || vs[0].Codec != "h264" || !vs[0].VideoOnly || vs[1].Label != "900kbps" {
		t.Errorf("video %+v", vs)
	}
	if len(as) != 2 || as[0].Label != "English" || as[0].Lang != "en" || as[0].Codec != "aac" ||
		as[0].URL != "https://x.example/v/audio/en.m3u8" || as[1].Label != "Deutsch" {
		t.Errorf("audio %+v", as)
	}
	// Tidy keeps both languages as separate rows.
	res := detect.Tidy([]detect.MediaItem{items[1]}, detect.TidyOptions{})
	if n := len(res.Items[0].Variants); n != 2 {
		t.Errorf("tidy left %d audio rows", n)
	}
}

func TestMediaLabel(t *testing.T) {
	for p, want := range map[string]string{"/v/720p/index.m3u8": "720p", "/v/1280x720.m3u8": "720p", "/v/index.m3u8": "stream", "/hls/1080p_v2.m3u8": "1080p"} {
		u, _ := url.Parse("https://x.example" + p)
		if got := mediaLabel(u, ""); got != want {
			t.Errorf("%s: %s, want %s", p, got, want)
		}
	}
}

func TestParseYtDlp(t *testing.T) {
	raw := []byte(`{"title":"T","formats":[
	 {"format_id":"140","url":"u1","ext":"m4a","protocol":"https","vcodec":"none","acodec":"mp4a.40.2","abr":129.5},
	 {"format_id":"137","url":"u2","ext":"mp4","protocol":"https","vcodec":"avc1.640028","acodec":"none","width":1920,"height":1080,"fps":30,"downloader_options":{"http_chunk_size":10485760}},
	 {"format_id":"sb0","url":"u3","ext":"mhtml","vcodec":"none","acodec":"none"}]}`)
	items, err := parseYtDlp(raw, "")
	if err != nil || len(items) != 2 {
		t.Fatalf("%v %+v", err, items)
	}
	v := items[0].Variants[0]
	if v.Label != "1080p" || !v.VideoOnly || v.Codec != "h264" || v.ID != "137" || v.ChunkSize != 10<<20 {
		t.Fatalf("%+v", v)
	}
}

func TestVideoPosterIsAnImageNotAVideoRow(t *testing.T) {
	u, _ := url.Parse("https://site.example/watch")
	page := &detect.Page{URL: u, Body: []byte(`<video poster="/p.jpg"><source src="/dl/720/a-720p.mp4" type="video/mp4"></video>`)}
	items, _ := HTMLTags{}.Detect(context.Background(), page, detect.NewClient())
	var poster, video bool
	for _, it := range items {
		for _, v := range it.Variants {
			if v.URL == "https://site.example/p.jpg" {
				poster = it.Kind == detect.KindImage
			}
			if v.URL == "https://site.example/dl/720/a-720p.mp4" {
				video = it.Kind == detect.KindVideo
			}
		}
	}
	if !poster || !video {
		t.Fatalf("poster as image=%v, mp4 as video=%v", poster, video)
	}
}

// Picking a video-only HLS quality alone pairs it with the default audio track.
func TestHLSDefaultTrackIsPaired(t *testing.T) {
	base, _ := url.Parse("https://x.example/v/master.m3u8")
	items := masterItems(base, `#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="Deutsch",LANGUAGE="de",URI="de.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="a",NAME="English",LANGUAGE="en",DEFAULT=YES,URI="en.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=2000000,RESOLUTION=1280x720,CODECS="avc1.640028,mp4a.40.2",AUDIO="a"
720/i.m3u8
`, "", nil)
	for i := range items {
		items[i].Source = "hls"
	}
	rows := detect.Flatten(detect.Tidy(items, detect.TidyOptions{}))
	req, _, err := download.Plan(rows, "1")
	if err != nil || len(req.Parts) != 2 || req.Parts[1].Lang != "en" {
		t.Fatalf("%+v %v", req.Parts, err)
	}
}
