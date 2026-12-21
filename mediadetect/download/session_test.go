package download

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mediadetect/detect"
)

// limitServer serves ranges of data[path] slowly enough that requests overlap,
// refuses (403) any range request over its connection limit, and records what
// it was asked.
type limitServer struct {
	data  map[string][]byte
	limit int32 // 0 = none

	open, most, refusedN atomic.Int32
	mu                   sync.Mutex
	order                []string // path of each range request served, in order
	longest              int64
	doneAt               map[string]time.Time // when the last request for a path ended
}

func (s *limitServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	data := s.data[r.URL.Path]
	var a, b int64
	if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &a, &b); err != nil || b == 0 {
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(data)) // the size probe
		return
	}
	n := s.open.Add(1)
	defer s.open.Add(-1)
	if s.limit > 0 && n > s.limit {
		s.refusedN.Add(1)
		http.Error(w, "too many connections", http.StatusForbidden)
		return
	}
	for {
		m := s.most.Load()
		if n <= m || s.most.CompareAndSwap(m, n) {
			break
		}
	}
	b = min(b, int64(len(data))-1)
	s.mu.Lock()
	s.order = append(s.order, r.URL.Path)
	s.longest = max(s.longest, b-a+1)
	s.mu.Unlock()
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, b, len(data)))
	w.Header().Set("Content-Length", fmt.Sprint(b-a+1))
	w.WriteHeader(http.StatusPartialContent)
	part := data[a : b+1]
	for len(part) > 0 {
		k := min(64<<10, len(part))
		if _, err := w.Write(part[:k]); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		part = part[k:]
		if len(part) == 0 {
			s.mu.Lock()
			if s.doneAt == nil {
				s.doneAt = map[string]time.Time{}
			}
			s.doneAt[r.URL.Path] = time.Now()
			s.mu.Unlock()
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A server that refuses connections over its limit with 403 (as YouTube can)
// while others are being served: the download waits and asks again, with
// fewer connections, and finishes. It is not taken for an expired link.
func TestRefusalWhileDataArrivesIsAConnectionLimit(t *testing.T) {
	fastRetries(t)
	data := testData(t, 4<<20)
	s := &limitServer{data: map[string][]byte{"/v": data}, limit: 2}
	srv := httptest.NewServer(s)
	defer srv.Close()
	ChunkSize = 256 << 10

	dst := filepath.Join(t.TempDir(), "v")
	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL + "/v"}, dst, 6, nil); err != nil {
		t.Fatalf("download failed: %v (refused %d times)", err, s.refusedN.Load())
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("file differs")
	}
	if s.refusedN.Load() == 0 {
		t.Fatal("the server never refused: the test proved nothing")
	}
	t.Logf("refused %d times, finished anyway", s.refusedN.Load())
}

// A refusal before any data arrived is an expired link, at once: the host
// gets a fresh link instead of waiting.
func TestRefusalBeforeAnyDataIsExpiry(t *testing.T) {
	fastRetries(t)
	StallAfter = time.Minute // the stall window must not be what ends it
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", "bytes 0-0/1000000")
			w.WriteHeader(http.StatusPartialContent)
			w.Write([]byte{0})
			return
		}
		http.Error(w, "expired", http.StatusForbidden)
	}))
	defer srv.Close()
	start := time.Now()
	err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "v"), 4, nil)
	if !LinkExpired(err) {
		t.Fatalf("error %v, want an expired link", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("took %v to call it expired", d)
	}
}

// A video and its audio share one set of connections, the audio first in line,
// and each request asks for no more than the site's request size.
func TestVideoAndAudioShareConnectionsAudioFirst(t *testing.T) {
	fastRetries(t)
	video, audio := testData(t, 3<<20), testData(t, 1<<20)
	s := &limitServer{data: map[string][]byte{"/v": video, "/a": audio}}
	srv := httptest.NewServer(s)
	defer srv.Close()

	const site = 256 << 10 // the request size the "site" serves at full speed
	parts := []detect.Variant{
		{URL: srv.URL + "/v", Size: int64(len(video)), ChunkSize: site},
		{URL: srv.URL + "/a", Size: int64(len(audio)), ChunkSize: site},
	}
	dir := t.TempDir()
	tmps := []string{filepath.Join(dir, "v"), filepath.Join(dir, "a")}
	ct := &countingTransport{base: http.DefaultTransport}
	o := Options{Conns: 4, HTTP: &http.Client{Transport: ct}, Resumable: true}
	if err := fetchTogether(context.Background(), o, parts, tmps, []string{"video", "audio"}, ""); err != nil {
		t.Fatal(err)
	}
	for i, want := range [][]byte{video, audio} {
		if got, _ := os.ReadFile(tmps[i]); !bytes.Equal(got, want) {
			t.Fatalf("part %d differs", i)
		}
	}
	if m := ct.most.Load(); m > 4 {
		t.Errorf("%d requests at once, want at most the 4 connections set", m)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.longest > site {
		t.Errorf("a request asked for %d bytes, want at most %d", s.longest, site)
	}
	// The audio went first: the first request was for it, and it was all in
	// before the video was (its spare connections then pass to the video).
	if len(s.order) == 0 || s.order[0] != "/a" {
		t.Errorf("first request for %v, want the audio: %s", s.order[:min(1, len(s.order))], strings.Join(s.order, " "))
	}
	if !s.doneAt["/a"].Before(s.doneAt["/v"]) {
		t.Errorf("the audio finished at %v, after the video at %v", s.doneAt["/a"], s.doneAt["/v"])
	}
}

// countingTransport counts the range requests in flight on the client side,
// from sending one until its body is closed (the size probe aside).
type countingTransport struct {
	base       http.RoundTripper
	open, most atomic.Int32
	all        bool // count every request (segments), not only ranges; manifests aside
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if rg := r.Header.Get("Range"); !c.all && (rg == "" || rg == "bytes=0-0") || strings.HasSuffix(r.URL.Path, ".mpd") {
		return c.base.RoundTrip(r)
	}
	n := c.open.Add(1)
	for {
		m := c.most.Load()
		if n <= m || c.most.CompareAndSwap(m, n) {
			break
		}
	}
	resp, err := c.base.RoundTrip(r)
	if err != nil {
		c.open.Add(-1)
		return nil, err
	}
	resp.Body = &countedBody{ReadCloser: resp.Body, c: c}
	return resp, nil
}

type countedBody struct {
	io.ReadCloser
	c    *countingTransport
	once sync.Once
}

func (b *countedBody) Close() error {
	b.once.Do(func() { b.c.open.Add(-1) })
	return b.ReadCloser.Close()
}
