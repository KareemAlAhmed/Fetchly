package plugins

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"mediadetect/detect"
)

func TestDASHDetector(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/dash+xml")
		fmt.Fprint(w, `<MPD type="static" mediaPresentationDuration="PT60S"><Period>
		 <AdaptationSet mimeType="video/mp4" codecs="avc1.640028">
		  <Representation id="hd" bandwidth="5000000" width="1920" height="1080" frameRate="60"/>
		  <Representation id="sd" bandwidth="1000000" width="640" height="360"/>
		 </AdaptationSet>
		 <AdaptationSet mimeType="video/webm"><ContentProtection schemeIdUri="urn:uuid:edef8ba9"/>
		  <Representation id="drm" bandwidth="9000000" height="2160" codecs="vp09.00.51.08"/>
		 </AdaptationSet>
		 <AdaptationSet mimeType="audio/mp4"><Representation id="aud" bandwidth="128000" codecs="mp4a.40.2"/></AdaptationSet>
		</Period></MPD>`)
	}))
	defer srv.Close()
	page := &detect.Page{
		URL:  mustURL(t, "https://site.example/watch/1"),
		Body: []byte(`<script>player.load({src: "` + srv.URL + `/stream/manifest.mpd?token=a&amp;b=2"})</script>`),
	}
	items, err := DASH{}.Detect(context.Background(), page, detect.NewClient())
	if err != nil || len(items) != 2 {
		t.Fatalf("items %+v %v", items, err)
	}
	video, audio := items[0], items[1]
	if video.Kind != detect.KindVideo || len(video.Variants) != 2 {
		t.Fatalf("video %+v", video)
	}
	hd := video.Variants[0]
	want := srv.URL + "/stream/manifest.mpd?token=a&b=2"
	if hd.Rep != "hd" || hd.Label != "1080p60" || hd.Protocol != "dash" || hd.Format != "mp4" || hd.Codec != "h264" ||
		!hd.VideoOnly || hd.URL != want || hd.Referer != "https://site.example/watch/1" {
		t.Errorf("hd %+v", hd)
	}
	if a := audio.Variants[0]; audio.Kind != detect.KindAudio || a.Rep != "aud" || a.Label != "128kbps" || a.Format != "m4a" || a.Codec != "aac" {
		t.Errorf("audio %+v", audio)
	}
}

func mustURL(t *testing.T, s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
