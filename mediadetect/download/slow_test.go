package download

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mediadetect/detect"
)

// shortSlowChecks makes the slow-request watchdog judge within a second.
func shortSlowChecks(t *testing.T) {
	oa, ow, om := slowAfter, slowWindow, slowMinBest
	slowAfter, slowWindow, slowMinBest = time.Second, time.Second, 16*1024
	t.Cleanup(func() { slowAfter, slowWindow, slowMinBest = oa, ow, om })
}

// cacheServer imitates YouTube's nearby cache: the first request for some
// ranges crawls (as if sent on to a distant server), asking again is fast.
type cacheServer struct {
	data   []byte
	slowAt map[int64]bool // range starts whose first request crawls
	mu     sync.Mutex
	asked  map[int64]int
}

func (s *cacheServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var a, b int64
	if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &a, &b); err != nil {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.Itoa(len(s.data)))
		if r.Method != http.MethodHead {
			w.Write(s.data)
		}
		return
	}
	b = min(b, int64(len(s.data))-1)
	s.mu.Lock()
	s.asked[a]++
	crawl := s.slowAt[a] && s.asked[a] == 1
	s.mu.Unlock()
	w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, b, len(s.data)))
	w.Header().Set("Content-Length", strconv.FormatInt(b-a+1, 10))
	w.WriteHeader(http.StatusPartialContent)
	part := s.data[a : b+1]
	step, pause := 32<<10, 10*time.Millisecond // fast: about 3 MB/s
	if crawl {
		step, pause = 2<<10, 250*time.Millisecond // slow: 8 KB/s
	}
	for len(part) > 0 {
		k := min(step, len(part))
		if _, err := w.Write(part[:k]); err != nil {
			return
		}
		w.(http.Flusher).Flush()
		part = part[k:]
		select {
		case <-time.After(pause):
		case <-r.Context().Done():
			return
		}
	}
}

func TestSlowRequestsAreAskedAgain(t *testing.T) {
	fastRetries(t) // 1 MB chunks
	shortSlowChecks(t)
	data := testData(t, 6<<20)
	s := &cacheServer{data: data, slowAt: map[int64]bool{2 << 20: true, 4 << 20: true}, asked: map[int64]int{}}
	srv := httptest.NewServer(s)
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "v.mp4")
	start := time.Now()
	if err := fetchHTTP(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL + "/v.mp4"}, dst, 2, nil, false); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("file differs")
	}
	// At 8 KB/s the two slow MBs alone would take over two minutes.
	if took > 20*time.Second {
		t.Fatalf("took %v: the slow requests were not asked again", took)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Each slow range was stopped and asked again from where it had got to.
	var again []string
	for a := range s.slowAt {
		resumed := false
		for b := range s.asked {
			if b > a && b < a+ChunkSize {
				resumed = true
				again = append(again, fmt.Sprintf("%d MB + %d KB", a>>20, (b-a)>>10))
			}
		}
		if !resumed {
			t.Errorf("the slow range at %d MB was not asked again", a>>20)
		}
	}
	t.Logf("took %v; asked again at: %s", took.Round(10*time.Millisecond), strings.Join(again, ", "))
}

// A request is judged against the other connections now: on a slow link, or
// when connections share a line evenly, nothing is stopped; only one far
// behind the others is.
func TestSlowLinkIsLeftAlone(t *testing.T) {
	const kb = 1024
	run := func(rates ...float64) *ranger {
		r := &ranger{}
		for i, x := range rates {
			r.pieces = append(r.pieces, &piece{start: int64(i) * 100, cur: int64(i) * 100, end: int64(i)*100 + 99, rate: x})
		}
		return r
	}
	// A slow link: everyone at 10 KB/s.
	if r := run(10*kb, 10*kb, 10*kb); r.slowFloor(r.pieces[0]) != 0 {
		t.Fatal("rescues on a slow link")
	}
	// Eight connections sharing 650 KB/s about evenly: none is slow, however fast one request once was.
	r := run(70*kb, 85*kb, 80*kb, 90*kb, 75*kb, 80*kb, 85*kb, 85*kb)
	for _, p := range r.pieces {
		if f := r.slowFloor(p); p.rate < f {
			t.Fatalf("%.0f KB/s judged slow (floor %.0f KB/s) on a shared line", p.rate/kb, f/kb)
		}
	}
	// One stuck on a far server at 12 KB/s while the rest do 90: that one is slow.
	r = run(12*kb, 90*kb, 90*kb, 90*kb)
	if f := r.slowFloor(r.pieces[0]); r.pieces[0].rate >= f {
		t.Fatalf("12 KB/s not judged slow next to 90 KB/s peers (floor %.0f KB/s)", f/kb)
	}
	// A finished piece is not a peer.
	r = run(12*kb, 600*kb)
	r.pieces[1].cur = r.pieces[1].end + 1
	if f := r.slowFloor(r.pieces[0]); f != 0 {
		t.Fatalf("floor %.0f from a finished piece", f)
	}
}

// One connection crawls on every request (it reached a slow server); the
// others are fast. The fast ones take its bytes over, so the download does not
// wait for it. The slow-request watchdog is off here: this is the takeover alone.
func TestFastConnectionsTakeOverASlowOnesBytes(t *testing.T) {
	fastRetries(t)
	old := slowMinBest
	slowMinBest = 1e18 // watchdog off
	t.Cleanup(func() { slowMinBest = old })

	data := testData(t, 8<<20)
	var mu sync.Mutex
	slowConn := "" // the first connection to ask for bytes is the slow one
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var a, b int64
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &a, &b); err != nil || r.Method == http.MethodHead {
			w.Header().Set("Accept-Ranges", "bytes")
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			return
		}
		mu.Lock()
		if slowConn == "" && a > 0 {
			slowConn = r.RemoteAddr
		}
		slow := r.RemoteAddr == slowConn
		mu.Unlock()
		b = min(b, int64(len(data))-1)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, b, len(data)))
		w.Header().Set("Content-Length", strconv.FormatInt(b-a+1, 10))
		w.WriteHeader(http.StatusPartialContent)
		part := data[a : b+1]
		step, pause := 64<<10, 5*time.Millisecond
		if slow {
			step, pause = 4<<10, 250*time.Millisecond // 16 KB/s
		}
		for len(part) > 0 {
			k := min(step, len(part))
			if _, err := w.Write(part[:k]); err != nil {
				return
			}
			w.(http.Flusher).Flush()
			part = part[k:]
			select {
			case <-time.After(pause):
			case <-r.Context().Done():
				return
			}
		}
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "v.bin")
	start := time.Now()
	if err := fetchHTTP(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 4, nil, false); err != nil {
		t.Fatal(err)
	}
	took := time.Since(start)
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("file differs")
	}
	// Its share alone (2 MB at 16 KB/s) would take over two minutes.
	if took > 6*time.Second {
		t.Fatalf("took %v: the slow connection's bytes were not taken over", took)
	}
	t.Logf("took %v", took.Round(10*time.Millisecond))
}

// The request holding the last bytes of the file stalls after a little, and
// the other connections have nothing left to take: an idle one fetches those
// bytes a second time, and the download ends without waiting for the stall.
func TestStalledTailIsRaced(t *testing.T) {
	fastRetries(t)
	oa, os2 := raceTailAfter, slowAfter
	raceTailAfter, slowAfter = 200*time.Millisecond, time.Hour // only racing can save it
	t.Cleanup(func() { raceTailAfter, slowAfter = oa, os2 })
	data := testData(t, 2<<20)
	last := len(data) - 1
	var stalled atomic.Bool
	var tailAsks atomic.Int32
	srv := rangeServer(t, data, func(w http.ResponseWriter, r *http.Request) bool {
		var a, b int
		if _, err := fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-%d", &a, &b); err != nil || b != last {
			return false
		}
		tailAsks.Add(1)
		if !stalled.CompareAndSwap(false, true) {
			return false
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", a, b, len(data)))
		w.Header().Set("Content-Length", strconv.Itoa(b-a+1))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(data[a : a+32<<10])
		w.(http.Flusher).Flush()
		<-r.Context().Done() // the rest never comes
		return true
	})
	dst := filepath.Join(t.TempDir(), "o")
	var got atomic.Int64
	start := time.Now()
	err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 4, func(done, total int64) { got.Store(done) })
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v: the stalled tail was waited for", took)
	}
	if b, _ := os.ReadFile(dst); !bytes.Equal(b, data) {
		t.Fatal("file differs")
	}
	if got.Load() != int64(len(data)) {
		t.Errorf("progress ended at %d, want %d (no bytes counted twice)", got.Load(), len(data))
	}
	if !stalled.Load() {
		t.Error("no request for the last bytes stalled: the test did not test racing")
	}
}
