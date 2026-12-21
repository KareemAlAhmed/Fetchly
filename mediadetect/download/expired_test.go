package download

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"mediadetect/detect"
)

func TestLinkExpired(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{&StatusError{Code: 403, Status: "403 Forbidden"}, true},
		{fmt.Errorf("bytes 0-9: %w", &StatusError{Code: 410, Status: "410 Gone"}), true},
		{&StatusError{Code: 404, Status: "404 Not Found"}, true},
		{&StatusError{Code: 500, Status: "500 Internal Server Error"}, false},
		{&StatusError{Code: 429, Status: "429 Too Many Requests"}, false},
		{ErrWebPage, true},
		{errors.New("ffmpeg: exit status 1: https://x/seg1.ts: Server returned 403 Forbidden (access denied)"), true},
		{errors.New("ffmpeg: exit status 1: Connection timed out"), false},
		{context.Canceled, false},
	}
	for _, c := range cases {
		if got := LinkExpired(c.err); got != c.want {
			t.Errorf("LinkExpired(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func row(n int, v detect.Variant) detect.Choice {
	return detect.Choice{N: n, Item: &detect.MediaItem{Kind: detect.KindVideo}, Variant: v}
}

func TestMatchParts(t *testing.T) {
	old := []detect.Variant{
		{URL: "https://cdn/v/137.mp4?sig=old", Protocol: "http", Format: "mp4", Label: "1080p", Height: 1080, ID: "137", Size: 5000},
		{URL: "https://cdn/a/140.m4a?sig=old", Protocol: "http", Format: "m4a", Label: "128k", ID: "140", Size: 900},
	}
	fresh := []detect.Choice{
		row(1, detect.Variant{URL: "https://cdn/v/136.mp4?sig=new", Protocol: "http", Format: "mp4", Label: "720p", Height: 720, ID: "136", Size: 3000}),
		row(2, detect.Variant{URL: "https://cdn/v/137.mp4?sig=new", Protocol: "http", Format: "mp4", Label: "1080p", Height: 1080, ID: "137", Size: 5000}),
		row(3, detect.Variant{URL: "https://cdn/a/140.m4a?sig=new", Protocol: "http", Format: "m4a", Label: "128k", ID: "140", Size: 900}),
	}
	got, err := MatchParts(old, fresh)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].URL != fresh[1].Variant.URL || got[1].URL != fresh[2].Variant.URL {
		t.Fatalf("matched %s, %s", got[0].URL, got[1].URL)
	}

	// Only a plain link, no metadata: the same path with a new signature still matches.
	plain := []detect.Variant{{URL: "https://site/clip.mp4?sig=1", Protocol: "http", Format: "mp4"}}
	got, err = MatchParts(plain, []detect.Choice{
		row(1, detect.Variant{URL: "https://site/other.mp4?sig=2", Protocol: "http", Format: "mp4"}),
		row(2, detect.Variant{URL: "https://site/clip.mp4?sig=2", Protocol: "http", Format: "mp4"}),
	})
	if err != nil || got[0].URL != "https://site/clip.mp4?sig=2" {
		t.Fatalf("plain link: %v %v", got, err)
	}

	// Gone, or a different size (different content): no match.
	if _, err := MatchParts(old[:1], fresh[:1]); err == nil {
		t.Error("matched a different quality")
	}
	changed := []detect.Choice{row(1, detect.Variant{URL: "https://cdn/v/137.mp4?sig=new", Protocol: "http", Format: "mp4", Label: "1080p", ID: "137", Size: 5001})}
	if _, err := MatchParts(old[:1], changed); err == nil {
		t.Error("matched a file of a different size")
	}
	// A different container would not fit the temp file.
	webm := []detect.Choice{row(1, detect.Variant{URL: "https://cdn/v/137.webm?sig=new", Protocol: "http", Format: "webm", Label: "1080p", ID: "137"})}
	if _, err := MatchParts(old[:1], webm); err == nil {
		t.Error("matched a different container")
	}
}

func TestExpiredLinkIsNotRetried(t *testing.T) {
	fastRetries(t)
	var hits atomic.Int64
	data := testData(t, 2<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-0/%d", len(data)))
			w.WriteHeader(http.StatusPartialContent)
			w.Write(data[:1])
			return
		}
		hits.Add(1)
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer srv.Close()

	err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "o"), 1, nil)
	if !LinkExpired(err) {
		t.Fatalf("error %v is not recognised as an expired link", err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("asked %d times with a dead link, want 1", n)
	}
}
