package download

import (
	"bytes"
	"context"
	"errors"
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

func TestRetryPlan(t *testing.T) {
	st := func(code int, after time.Duration) error {
		return &StatusError{Code: code, Status: fmt.Sprint(code), RetryAfter: after}
	}
	cases := []struct {
		err         error
		retry, busy bool
		hint        time.Duration
	}{
		{st(429, 7*time.Second), true, true, 7 * time.Second},
		{st(503, 0), true, true, 0},
		{st(500, 0), true, false, 0},
		{st(502, 0), true, false, 0},
		{st(504, 0), true, false, 0},
		{st(408, 0), true, false, 0},
		{st(403, 0), false, false, 0}, // dead link: refreshed by the host, not retried
		{st(400, 0), false, false, 0},
		{st(416, 0), false, false, 0},
		{io.ErrUnexpectedEOF, true, false, 0},
		{errors.New("read tcp: connection reset by peer"), true, false, 0},
		{&diskError{errors.New("There is not enough space on the disk.")}, false, false, 0},
		{context.Canceled, false, false, 0},
		{fmt.Errorf("bytes 0-9: %w", st(429, time.Second)), true, true, time.Second},
	}
	for _, c := range cases {
		retry, hint, busy := retryPlan(c.err)
		if retry != c.retry || busy != c.busy || hint != c.hint {
			t.Errorf("%v: retry %v busy %v hint %v, want %v %v %v", c.err, retry, busy, hint, c.retry, c.busy, c.hint)
		}
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"":                              0,
		"30":                            30 * time.Second,
		" 5 ":                           5 * time.Second,
		"-3":                            0,
		"soon":                          0,
		"Fri, 11 Dec 2026 12:02:00 GMT": 2 * time.Minute,
		"Fri, 11 Dec 2026 11:00:00 GMT": 0, // in the past
	}
	for in, want := range cases {
		if got := parseRetryAfter(in, now); got != want {
			t.Errorf("%q: %v, want %v", in, got, want)
		}
	}
}

func TestBackoffGrowsAndIsCapped(t *testing.T) {
	old := RetryDelay
	RetryDelay = time.Second
	t.Cleanup(func() { RetryDelay = old })
	for n, want := range map[int]time.Duration{1: time.Second, 2: 2 * time.Second, 3: 4 * time.Second, 5: 16 * time.Second, 6: 30 * time.Second, 20: 30 * time.Second} {
		for i := 0; i < 50; i++ {
			got := backoff(n)
			if got < want*3/4 || got > want*5/4 {
				t.Fatalf("backoff(%d) = %v, want %v ±25%%", n, got, want)
			}
		}
	}
}

// rangeServer serves data with ranges; before is called first for each ranged
// (non-probe) request and may answer instead.
func rangeServer(t *testing.T, data []byte, before func(w http.ResponseWriter, r *http.Request) bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-0" && before(w, r) {
			return
		}
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestBusyServerIsWaitedFor(t *testing.T) {
	fastRetries(t)
	data := testData(t, 3<<20)
	var busy atomic.Int64
	srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request) bool {
		if busy.Add(1) <= 2 {
			w.Header().Set("Retry-After", "1")
			http.Error(w, "slow down", http.StatusTooManyRequests)
			return true
		}
		return false
	})
	var mu sync.Mutex
	var notices []string
	ctx := WithRetryNotice(context.Background(), func(wait time.Duration, reason string) {
		mu.Lock()
		notices = append(notices, fmt.Sprintf("%s %v", reason, wait.Round(time.Second)))
		mu.Unlock()
	})
	dst := filepath.Join(t.TempDir(), "o")
	start := time.Now()
	if err := FetchHTTPResumable(ctx, http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 1, nil); err != nil {
		t.Fatal(err)
	}
	if el := time.Since(start); el < 1900*time.Millisecond {
		t.Errorf("finished in %v: the server's Retry-After (2 x 1 s) was not respected", el)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("file differs")
	}
	if len(notices) != 2 || !strings.HasPrefix(notices[0], "the server is busy 1s") {
		t.Errorf("notices %v", notices)
	}
}

func TestTooLongRetryAfterFails(t *testing.T) {
	fastRetries(t)
	srv := rangeServer(t, testData(t, 1<<20), func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Retry-After", "3600")
		http.Error(w, "come back in an hour", http.StatusServiceUnavailable)
		return true
	})
	start := time.Now()
	err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "o"), 1, nil)
	if err == nil || !strings.Contains(err.Error(), "asked to wait 1h0m0s") {
		t.Fatalf("err %v", err)
	}
	if time.Since(start) > 2*time.Second {
		t.Error("waited instead of giving up")
	}
}

func TestBadRequestIsNotRetried(t *testing.T) {
	fastRetries(t)
	var hits atomic.Int64
	srv := rangeServer(t, testData(t, 1<<20), func(w http.ResponseWriter, r *http.Request) bool {
		hits.Add(1)
		http.Error(w, "no", http.StatusBadRequest)
		return true
	})
	err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "o"), 1, nil)
	if err == nil || hits.Load() != 1 {
		t.Fatalf("err %v after %d requests, want a failure after 1", err, hits.Load())
	}
}

// A server that only fails: the download gives up once it failed maxAttempts
// times in a row and nothing at all arrived for StallAfter, not sooner and not never.
func TestServerErrorsGiveUpAfterSomeTries(t *testing.T) {
	fastRetries(t)
	var hits atomic.Int64
	srv := rangeServer(t, testData(t, 1<<20), func(w http.ResponseWriter, r *http.Request) bool {
		hits.Add(1)
		http.Error(w, "down", http.StatusBadGateway)
		return true
	})
	start := time.Now()
	err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "o"), 1, nil)
	took := time.Since(start)
	if err == nil || int(hits.Load()) < maxAttempts {
		t.Fatalf("err %v after %d requests, want a failure after at least %d", err, hits.Load(), maxAttempts)
	}
	if took < StallAfter || took > StallAfter+3*time.Second {
		t.Fatalf("gave up after %v, want soon after the %v stall window", took, StallAfter)
	}
}

// A server that only accepts two connections at a time: the download drops
// to two instead of failing, and keeps to two once it learned.
func TestBusyServerGetsFewerConnections(t *testing.T) {
	fastRetries(t)
	ChunkSize = 256 << 10
	data := testData(t, 6<<20)
	var inflight, refused, lateRefused atomic.Int64
	var served atomic.Int64
	srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request) bool {
		if inflight.Add(1) > 2 {
			inflight.Add(-1)
			refused.Add(1)
			if served.Load() > int64(len(data))/2 {
				lateRefused.Add(1)
			}
			http.Error(w, "two at a time", http.StatusTooManyRequests)
			return true
		}
		time.Sleep(10 * time.Millisecond)
		inflight.Add(-1)
		served.Add(256 << 10)
		return false
	})
	dst := filepath.Join(t.TempDir(), "o")
	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 4, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("file differs")
	}
	if refused.Load() == 0 {
		t.Fatal("never refused: the test did not exercise anything")
	}
	if lateRefused.Load() > 0 {
		t.Errorf("still refused %d times in the second half: connections were not reduced", lateRefused.Load())
	}
}

func TestConnGate(t *testing.T) {
	g := newConnGate(3)
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if err := g.acquire(ctx); err != nil {
			t.Fatal(err)
		}
	}
	g.shrink()
	g.shrink()
	g.shrink() // never below 1
	if g.limit() != 1 {
		t.Fatalf("limit %d", g.limit())
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer cancel()
	g.release()
	g.release() // 1 still active, limit 1: the next must wait
	if err := g.acquire(cctx); err == nil {
		t.Fatal("acquired past the limit")
	}
	g.release()
	if err := g.acquire(ctx); err != nil {
		t.Fatal(err)
	}
}
