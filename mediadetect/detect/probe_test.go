package detect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestQualityFromURL(t *testing.T) {
	cases := map[string]int{
		"https://x.example/dload/MeLJwO17TzM/720/13193516-720p.mp4": 720,
		"https://x.example/dload/abc/240/13193516-240p.mp4":         240,
		"https://x.example/v/clip_1080p_final.mp4":                  1080,
		"https://x.example/v/360/clip.mp4":                          360,
		"https://x.example/v/13193516/clip.mp4":                     0, // an id, not a quality
		"https://x.example/v/2024/clip.mp4":                         0, // a year
		"https://x.example/MeLJwO17TzM/MeLJwO17TzM.mp4":             0,
	}
	for u, want := range cases {
		if got := QualityFromURL(u); got != want {
			t.Errorf("%s: got %d want %d", u, got, want)
		}
	}
}

// Four unlabelled quality links + one unlabelled file, found by two plugins with the same title.
func TestTidyGroupsQualitiesFoundByDifferentPlugins(t *testing.T) {
	mk := func(src, u string) MediaItem {
		return MediaItem{Kind: KindVideo, Title: "Clip", Source: src,
			Variants: []Variant{{Label: "original", URL: u, Protocol: "http", Format: "mp4"}}}
	}
	items := []MediaItem{
		mk("html", "https://x/dl/240/a-240p.mp4"), mk("html", "https://x/dl/720/a-720p.mp4"),
		mk("html", "https://x/dl/480/a-480p.mp4"), mk("direct", "https://cdn/a.mp4"),
	}
	inferQualities(items)
	r := Tidy(items, TidyOptions{})
	if len(r.Items) != 1 {
		t.Fatalf("want 1 merged video item, got %d", len(r.Items))
	}
	it := r.Items[0]
	if it.Source != "html+direct" {
		t.Errorf("source: %q", it.Source)
	}
	var labels []string
	for _, v := range it.Variants {
		labels = append(labels, v.Label)
	}
	want := []string{"720p", "480p", "240p", "original"} // best first, unknown last
	if len(labels) != 4 {
		t.Fatalf("got %v", labels)
	}
	for i := range want {
		if labels[i] != want[i] {
			t.Fatalf("got %v want %v", labels, want)
		}
	}
}

func TestProbeSizes(t *testing.T) {
	var sawReferer atomic.Value
	mux := http.NewServeMux()
	mux.HandleFunc("/ranged.mp4", func(w http.ResponseWriter, r *http.Request) {
		sawReferer.Store(r.Header.Get("Referer"))
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Range", "bytes 0-0/123456")
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte{0})
	})
	mux.HandleFunc("/norange.mp4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Content-Length", "777")
		w.WriteHeader(http.StatusOK) // ignores Range
		w.Write(make([]byte, 777))
	})
	mux.HandleFunc("/unknown.mp4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush() // chunked: no length
		w.Write([]byte("x"))
	})
	mux.HandleFunc("/gone.mp4", func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	mux.HandleFunc("/page.mp4", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html>sign in</html>"))
	})
	mux.HandleFunc("/denied.mp4", func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", 403) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	v := func(p string) Variant {
		return Variant{Label: p, URL: srv.URL + "/" + p, Protocol: "http", Referer: "https://page.example/"}
	}
	items := []MediaItem{
		{Kind: KindVideo, Variants: []Variant{v("ranged.mp4"), v("norange.mp4"), v("unknown.mp4"), v("gone.mp4"), v("page.mp4"), v("denied.mp4")}},
		{Kind: KindVideo, Variants: []Variant{{URL: srv.URL + "/ranged.mp4", Size: 5, Protocol: "http"}}}, // already sized: untouched
		{Kind: KindImage, Variants: []Variant{v("gone.mp4")}},                                             // images skipped by default
	}
	out := ProbeSizes(context.Background(), NewClient(), items, ProbeOptions{})

	got := map[string]int64{}
	for _, it := range out {
		for _, vv := range it.Variants {
			got[vv.Label+"|"+string(it.Kind)] = vv.Size
		}
	}
	if got["ranged.mp4|video"] != 123456 || got["norange.mp4|video"] != 777 {
		t.Errorf("sizes: %v", got)
	}
	for _, name := range []string{"unknown.mp4|video", "denied.mp4|video"} {
		if sz, ok := got[name]; !ok || sz != 0 {
			t.Errorf("%s should be kept with unknown size, got %v ok=%v", name, sz, ok)
		}
	}
	for _, name := range []string{"gone.mp4|video", "page.mp4|video"} {
		if _, ok := got[name]; ok {
			t.Errorf("%s should have been dropped", name)
		}
	}
	if _, ok := got["gone.mp4|image"]; !ok {
		t.Error("images must not be probed by default")
	}
	if sawReferer.Load() != "https://page.example/" {
		t.Errorf("referer not replayed: %v", sawReferer.Load())
	}
}

// If the check rejects every link, the list must not silently become empty.
func TestProbeNeverEmptiesTheWholeList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>please enable cookies</html>"))
	}))
	defer srv.Close()
	items := []MediaItem{{Kind: KindVideo, Variants: []Variant{
		{Label: "720p", URL: srv.URL + "/a.mp4", Protocol: "http"},
		{Label: "480p", URL: srv.URL + "/b.mp4", Protocol: "http"},
	}}}
	var logs []string
	c := NewClient()
	c.Logf = func(f string, a ...any) { logs = append(logs, f) }
	out := ProbeSizes(context.Background(), c, items, ProbeOptions{})
	if len(out) != 1 || len(out[0].Variants) != 2 {
		t.Fatalf("rows must be kept when every check fails, got %+v", out)
	}
	if len(logs) == 0 {
		t.Fatal("the reason should have been logged")
	}
}
