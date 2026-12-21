package detect

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

// earlyStub finds a video from the link alone, like yt-dlp on YouTube.
type earlyStub struct{ find bool }

func (earlyStub) Name() string              { return "early" }
func (earlyStub) Priority() int             { return 5 }
func (earlyStub) StartsEarly(*url.URL) bool { return true }
func (e earlyStub) Detect(_ context.Context, p *Page, _ *Client) ([]MediaItem, error) {
	if !e.find {
		return nil, nil
	}
	return []MediaItem{{Kind: KindVideo, Title: "clip", Variants: []Variant{{URL: p.URL.String() + "/v.mp4"}}}}, nil
}

func TestEarlyDetectorSkipsThePageFetch(t *testing.T) {
	for _, find := range []bool{true, false} {
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html><title>t</title></html>"))
		}))
		items, err := NewScanner(nil, earlyStub{find: find}).Scan(context.Background(), srv.URL+"/watch")
		srv.Close()
		if err != nil {
			t.Fatal(err)
		}
		if find && (len(items) != 1 || hits.Load() != 0) {
			t.Errorf("found by the link: %d items, page fetched %d times (want 1 item, no fetch)", len(items), hits.Load())
		}
		if !find && hits.Load() != 1 {
			t.Errorf("nothing found by the link: page fetched %d times, want 1", hits.Load())
		}
	}
}
