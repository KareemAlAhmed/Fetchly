package download

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediadetect/detect"
)

// flakyServer serves data with ranges. While broken is set, ranges that start at
// or after failFrom answer 500. served counts the body bytes of ranged GETs,
// leaving out the 1-byte probe.
type flakyServer struct {
	*httptest.Server
	data         []byte
	etag         atomic.Value // string
	broken       atomic.Bool
	failFrom     int64
	served       atomic.Int64
	truncate     atomic.Int64 // when > 0, ranged answers break off after this many bytes
	inflight     atomic.Int64
	cuts         atomic.Int64 // answers broken off by truncate
	deadAfterCut atomic.Bool  // once an answer was cut, ranged requests get 404 (a dead link)
}

func newFlakyServer(t *testing.T, data []byte, failFrom int64) *flakyServer {
	s := &flakyServer{data: data, failFrom: failFrom}
	s.etag.Store(`"v1"`)
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.inflight.Add(1)
		defer s.inflight.Add(-1)
		rg := r.Header.Get("Range")
		if start, ok := rangeStart(rg); ok && start >= s.failFrom && s.broken.Load() {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if rg != "bytes=0-0" && s.deadAfterCut.Load() && s.cuts.Load() > 0 {
			http.Error(w, "gone", http.StatusNotFound)
			return
		}
		w.Header().Set("ETag", s.etag.Load().(string))
		cw := &countingWriter{ResponseWriter: w, limit: s.truncate.Load()}
		if rg == "bytes=0-0" {
			cw.limit = 0
		}
		http.ServeContent(cw, r, "f.bin", time.Time{}, bytes.NewReader(s.data))
		if cw.limit > 0 && cw.n >= cw.limit {
			s.cuts.Add(1)
		}
		if rg != "bytes=0-0" {
			s.served.Add(cw.n)
		}
	}))
	t.Cleanup(s.Close)
	return s
}

type countingWriter struct {
	http.ResponseWriter
	n, limit int64
}

var errCut = errors.New("connection cut")

func (c *countingWriter) Write(b []byte) (int, error) {
	if c.limit > 0 {
		if c.n >= c.limit {
			return 0, errCut
		}
		if rest := c.limit - c.n; int64(len(b)) > rest {
			b = b[:rest]
		}
	}
	n, err := c.ResponseWriter.Write(b)
	c.n += int64(n)
	return n, err
}

func rangeStart(h string) (int64, bool) {
	h, ok := strings.CutPrefix(h, "bytes=")
	if !ok {
		return 0, false
	}
	a, _, _ := strings.Cut(h, "-")
	n, err := strconv.ParseInt(a, 10, 64)
	return n, err == nil
}

func fastRetries(t *testing.T) {
	oc, od, os_, oa := ChunkSize, RetryDelay, stateSaveEvery, StallAfter
	ChunkSize, RetryDelay, stateSaveEvery, StallAfter = 1<<20, time.Millisecond, 20*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { ChunkSize, RetryDelay, stateSaveEvery, StallAfter = oc, od, os_, oa })
}

func TestFetchHTTPResumableContinues(t *testing.T) {
	fastRetries(t)
	data := testData(t, 6<<20+777)
	srv := newFlakyServer(t, data, 4<<20)
	srv.broken.Store(true)
	dst := filepath.Join(t.TempDir(), "o.bin")
	v := detect.Variant{URL: srv.URL}

	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, v, dst, 2, nil); err == nil {
		t.Fatal("first attempt should fail")
	}
	st := loadState(dst)
	if st == nil || st.Complete {
		t.Fatalf("no partial state saved: %+v", st)
	}
	saved := st.savedBytes()
	if saved < 2<<20 {
		t.Fatalf("too little recorded: ranges %v, %d bytes", st.Have, saved)
	}

	srv.broken.Store(false)
	srv.reset()
	var last atomic.Int64
	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, v, dst, 2,
		func(done, total int64) { last.Store(done) }); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, data) {
		t.Fatal("resumed file differs from source")
	}
	// Only the missing bytes, plus what a connection whose range was taken over
	// had already been sent.
	if n, missing := srv.served.Load(), int64(len(data))-saved; n < missing || n > missing+2*overfetchPerConn {
		t.Fatalf("second attempt fetched %d bytes; %d were missing", n, missing)
	}
	if last.Load() != int64(len(data)) {
		t.Fatalf("progress ended at %d, want %d", last.Load(), len(data))
	}
	if st := loadState(dst); st == nil || !st.Complete {
		t.Fatal("finished part not marked complete")
	}
}

func TestFetchHTTPResumableRestartsWhenFileChanged(t *testing.T) {
	fastRetries(t)
	data := testData(t, 5<<20)
	srv := newFlakyServer(t, data, 3<<20)
	srv.broken.Store(true)
	dst := filepath.Join(t.TempDir(), "o.bin")
	v := detect.Variant{URL: srv.URL}

	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, v, dst, 2, nil); err == nil {
		t.Fatal("first attempt should fail")
	}

	// The file on the server changes: same size, new ETag. Nothing may be reused.
	data2 := testData(t, len(data))
	srv.data = data2
	srv.etag.Store(`"v2"`)
	srv.broken.Store(false)
	srv.reset()
	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, v, dst, 2, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, data2) {
		t.Fatal("file mixes old and new content")
	}
	if n := srv.served.Load(); n < int64(len(data2)) || n > int64(len(data2))+2*overfetchPerConn {
		t.Fatalf("fetched %d bytes after the change, want the whole %d", n, len(data2))
	}
}

func TestRunResumable(t *testing.T) {
	fastRetries(t)
	data := testData(t, 3<<20+5)
	srv := newFlakyServer(t, data, 2<<20)
	srv.broken.Store(true)
	dir := t.TempDir()
	out := filepath.Join(dir, "clip.mp4")
	r := Request{Kind: detect.KindVideo, Title: "clip",
		Parts: []detect.Variant{{URL: srv.URL, Format: "mp4", Protocol: "http"}}}
	o := Options{OutDir: dir, OutPath: out, Resumable: true, Engine: "native", Conns: 2}

	if _, err := Run(context.Background(), o, r); err == nil {
		t.Fatal("first run should fail")
	}
	tmp := TempPaths(out, r.Parts)[0]
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("temp file not kept for resuming: %v", err)
	}

	srv.broken.Store(false)
	got, err := Run(context.Background(), o, r)
	if err != nil {
		t.Fatal(err)
	}
	if got != out {
		t.Fatalf("saved to %q, want %q", got, out)
	}
	b, _ := os.ReadFile(out)
	if !bytes.Equal(b, data) {
		t.Fatal("output differs from source")
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Fatalf("leftover files: %v", names)
	}
}

func TestRemoveTemps(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "x.mp4")
	parts := []detect.Variant{{Format: "mp4"}, {Format: "m4a"}}
	for _, p := range TempPaths(out, parts) {
		os.WriteFile(p, []byte("x"), 0o600)
		saveState(p, &partState{Complete: true})
	}
	RemoveTemps(out, parts)
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("%d files left", len(ents))
	}
}

func TestUniquePathTaken(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.mp4")
	os.WriteFile(p, nil, 0o600)
	claimed := filepath.Join(dir, "a (1).mp4")
	got := UniquePath(p, func(q string) bool { return q == claimed })
	if want := filepath.Join(dir, "a (2).mp4"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A connection that keeps breaking off but delivers something each time is
// never given up on, and each retry continues from the byte it reached.
func TestFetchHTTPKeepsGoingThroughCuts(t *testing.T) {
	fastRetries(t)
	ChunkSize = 4 << 20 // the whole file is one chunk
	data := testData(t, 2<<20+99)
	srv := newFlakyServer(t, data, 1<<62)
	srv.truncate.Store(256 << 10)
	dst := filepath.Join(t.TempDir(), "o.bin")

	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 1, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, data) {
		t.Fatal("file differs from source")
	}
	if n := srv.served.Load(); n != int64(len(data)) {
		t.Fatalf("server sent %d bytes for a %d byte file: retries did not continue where they broke", n, len(data))
	}
	if srv.cuts.Load() < 8 {
		t.Fatalf("only %d cuts; the test did not exercise retries", srv.cuts.Load())
	}
}

// A failure in the middle of a chunk keeps the bytes of that chunk that
// arrived, and the next attempt fetches only the rest.
func TestFetchHTTPResumesInsideAChunk(t *testing.T) {
	fastRetries(t)
	ChunkSize = 4 << 20 // the whole file is one chunk
	data := testData(t, 2<<20+99)
	srv := newFlakyServer(t, data, 1<<62)
	const cut = 256 << 10
	srv.truncate.Store(cut)
	srv.deadAfterCut.Store(true) // the retry after the cut finds the link dead
	dst := filepath.Join(t.TempDir(), "o.bin")
	v := detect.Variant{URL: srv.URL}

	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, v, dst, 1, nil); err == nil {
		t.Fatal("first attempt should fail")
	}
	st := loadState(dst)
	if st == nil || len(st.Have) != 1 || st.Have[0] != [2]int64{0, cut} {
		t.Fatalf("the bytes before the cut were not recorded: %+v", st)
	}

	srv.truncate.Store(0)
	srv.deadAfterCut.Store(false)
	srv.reset()
	var first atomic.Int64
	first.Store(-1)
	if err := FetchHTTPResumable(context.Background(), http.DefaultClient, v, dst, 1, func(done, total int64) {
		first.CompareAndSwap(-1, done)
	}); err != nil {
		t.Fatal(err)
	}
	if first.Load() != cut {
		t.Errorf("progress started at %d, want %d", first.Load(), cut)
	}
	if n := srv.served.Load(); n != int64(len(data))-cut {
		t.Fatalf("second attempt fetched %d bytes, want only the missing %d", n, int64(len(data))-cut)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, data) {
		t.Fatal("resumed file differs from source")
	}
}

// overfetchPerConn bounds the bytes a server sends a connection after its
// range was taken over by another (in flight, then discarded).
const overfetchPerConn = 512 << 10

// An old record (a chunk bitmap, before 1.0.3) still continues: it is read as ranges.
func TestOldChunkRecordBecomesRanges(t *testing.T) {
	st := &partState{Total: 10, Chunk: 4, Done: []byte{0b101}, Partial: map[int64]int64{1: 3}}
	want := [][2]int64{{0, 7}, {8, 10}}
	if got := st.haveRanges(); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("ranges %v, want %v", got, want)
	}
	if !st.fits(10, validator{}) {
		t.Fatal("an intact old record should fit")
	}
}

func TestDropBadPartials(t *testing.T) {
	st := &partState{Total: 10, Chunk: 4, Done: []byte{0b001}, Partial: map[int64]int64{
		0: 2, // chunk already done
		1: 3, // fine
		2: 2, // last chunk is 2 bytes long: not shorter
		7: 1, // outside the file
	}}
	st.dropBadPartials()
	if len(st.Partial) != 1 || st.Partial[1] != 3 {
		t.Fatalf("got %v", st.Partial)
	}
	if b := st.savedBytes(); b != 4+3 {
		t.Fatalf("savedBytes %d", b)
	}
}

// reset waits for answers still being written to a cancelled client, then
// zeroes the byte count.
func (s *flakyServer) reset() {
	for i := 0; i < 500 && s.inflight.Load() > 0; i++ {
		time.Sleep(2 * time.Millisecond)
	}
	s.served.Store(0)
}
