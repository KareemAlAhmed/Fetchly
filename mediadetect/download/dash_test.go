package download

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mediadetect/dash"
	"mediadetect/detect"
)

// dashServer serves a manifest with two video qualities and one audio
// track, each an init segment plus count media segments of segSize bytes.
type dashServer struct {
	*httptest.Server
	count, segSize int
	mu             sync.Mutex
	hits           map[string]int
	hook           func(w http.ResponseWriter, r *http.Request) bool // may answer instead
}

func newDashServer(t *testing.T, count, segSize int) *dashServer {
	s := &dashServer{count: count, segSize: segSize, hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *dashServer) manifest() string {
	secs := s.count * 2
	return fmt.Sprintf(`<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT%dS">
 <Period>
  <AdaptationSet mimeType="video/mp4" codecs="avc1.64001f">
   <SegmentTemplate initialization="$RepresentationID$/init.mp4" media="$RepresentationID$/$Number$.m4s" duration="2" startNumber="1"/>
   <Representation id="v360" bandwidth="%d" width="640" height="360"/>
   <Representation id="v720" bandwidth="%d" width="1280" height="720"/>
  </AdaptationSet>
  <AdaptationSet mimeType="audio/mp4" codecs="mp4a.40.2">
   <SegmentTemplate initialization="$RepresentationID$/init.mp4" media="$RepresentationID$/$Number$.m4s" duration="2" startNumber="1"/>
   <Representation id="a" bandwidth="96000"/>
  </AdaptationSet>
 </Period>
</MPD>`, secs, s.segSize*4/2, s.segSize*8/2)
}

// segment returns the bytes of rep's segment name ("init" or a number).
func (s *dashServer) segment(rep, name string) []byte {
	if name == "init" {
		return []byte("INIT:" + rep + ";")
	}
	b := make([]byte, s.segSize)
	for i := range b {
		b[i] = byte(len(rep)*31 + len(name)*7 + i)
	}
	copy(b, rep+"/"+name+":")
	return b
}

// want is the whole file for rep.
func (s *dashServer) want(rep string) []byte {
	out := s.segment(rep, "init")
	for i := 1; i <= s.count; i++ {
		out = append(out, s.segment(rep, strconv.Itoa(i))...)
	}
	return out
}

func (s *dashServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.hits[r.URL.Path]++
	hook := s.hook
	s.mu.Unlock()
	if r.URL.Path == "/m.mpd" {
		w.Header().Set("Content-Type", "application/dash+xml")
		fmt.Fprint(w, s.manifest())
		return
	}
	if hook != nil && hook(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimSuffix(strings.TrimSuffix(parts[1], ".m4s"), ".mp4")
	if n, err := strconv.Atoi(name); name != "init" && (err != nil || n < 1 || n > s.count) {
		http.NotFound(w, r)
		return
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(s.segment(parts[0], name)))
}

func (s *dashServer) hitCount(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

func (s *dashServer) setHook(h func(w http.ResponseWriter, r *http.Request) bool) {
	s.mu.Lock()
	s.hook = h
	s.mu.Unlock()
}

func TestFetchDASHJoinsSegmentsInOrder(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 25, 50_000)
	// Make the segments finish out of order: the file must still be in order.
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "1.m4s") {
			time.Sleep(30 * time.Millisecond)
		}
		return false
	})
	var mu sync.Mutex
	var reports [][2]int64
	dst := filepath.Join(t.TempDir(), "v.mp4")
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "v720"}
	err := FetchDASH(context.Background(), http.DefaultClient, v, dst, 4, func(d, tt int64) {
		mu.Lock()
		reports = append(reports, [2]int64{d, tt})
		mu.Unlock()
	}, false)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, s.want("v720")) {
		t.Fatalf("file differs (%d bytes, want %d)", len(got), len(s.want("v720")))
	}
	last := reports[len(reports)-1]
	if last[0] != int64(len(got)) || last[1] != int64(len(got)) {
		t.Errorf("last report %v, file %d", last, len(got))
	}
	// Estimates along the way stay near the real size, and never below what is done.
	size := int64(len(got))
	for _, r := range reports {
		if r[1] > 0 && (r[0] > r[1] || r[1] < size/2 || r[1] > size*2) {
			t.Fatalf("report %v for a %d byte file", r, size)
		}
	}
}

func TestFetchDASHResumesAfterTheLastSavedSegment(t *testing.T) {
	fastRetries(t)
	old := stateSaveEvery
	stateSaveEvery = 0 // save after every segment
	t.Cleanup(func() { stateSaveEvery = old })

	s := newDashServer(t, 30, 20_000)
	var served atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if served.Add(1) == 12 {
			cancel() // the user pauses part way
		}
		return false
	})
	dst := filepath.Join(t.TempDir(), "v.mp4")
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "v360"}
	if err := FetchDASH(ctx, http.DefaultClient, v, dst, 2, nil, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want cancelled", err)
	}
	st := loadState(dst)
	if st == nil || st.SegDone == 0 || st.SegDone >= 31 || st.Rep != "v360" {
		t.Fatalf("state %+v", st)
	}
	doneBefore := st.SegDone
	s.setHook(nil)

	var first int64 = -1
	err := FetchDASH(context.Background(), http.DefaultClient, v, dst, 2, func(d, tt int64) {
		if first < 0 {
			first = d
		}
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, s.want("v360")) {
		t.Fatal("resumed file differs")
	}
	if first != st.Written {
		t.Errorf("progress started at %d, want the %d bytes already saved", first, st.Written)
	}
	// Segments before the saved point were not fetched again.
	if n := s.hitCount("/v360/init.mp4"); n != 1 {
		t.Errorf("init fetched %d times", n)
	}
	for i := 1; i < doneBefore; i++ {
		if n := s.hitCount(fmt.Sprintf("/v360/%d.m4s", i)); n != 1 {
			t.Errorf("segment %d fetched %d times", i, n)
		}
	}
	if !loadState(dst).Complete {
		t.Error("not marked complete")
	}
}

// A connection that drops mid-segment continues from where it was cut.
func TestFetchDASHContinuesCutSegments(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 6, 100_000)
	var cuts atomic.Int64
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Range") == "" && strings.HasSuffix(r.URL.Path, ".m4s") && cuts.Add(1) <= 6 {
			// Promise the whole segment, send a third, hang up.
			data := s.segment(strings.Split(strings.Trim(r.URL.Path, "/"), "/")[0], strings.TrimSuffix(filepath.Base(r.URL.Path), ".m4s"))
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.Header().Set("Accept-Ranges", "bytes")
			w.Write(data[:len(data)/3])
			return true
		}
		return false
	})
	dst := filepath.Join(t.TempDir(), "a.m4a")
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a"}
	if err := FetchDASH(context.Background(), http.DefaultClient, v, dst, 3, nil, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, s.want("a")) {
		t.Fatal("file differs")
	}
}

func TestFetchDASHGivesUpOnAMissingSegment(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 5, 1000)
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, "/3.m4s") {
			http.Error(w, "gone", http.StatusForbidden)
			return true
		}
		return false
	})
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a"}
	start := time.Now()
	err := FetchDASH(context.Background(), http.DefaultClient, v, filepath.Join(t.TempDir(), "o"), 2, nil, false)
	if !LinkExpired(err) {
		t.Fatalf("err %v: an expired segment link should be reported as such", err)
	}
	// While the other segments still arrive, a refusal may be a connection
	// limit and is asked again; once nothing arrived for StallAfter, it is a dead link.
	if took := time.Since(start); took > StallAfter+3*time.Second {
		t.Errorf("gave up after %v, want soon after the %v stall window", took, StallAfter)
	}
	if n := s.hitCount("/a/3.m4s"); n > 20 {
		t.Errorf("a dead link was tried %d times", n)
	}
}

func TestPickRep(t *testing.T) {
	m, err := dash.Parse([]byte((&dashServer{count: 1, segSize: 1000}).manifest()))
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		v    detect.Variant
		want string
	}{
		{detect.Variant{Rep: "v720"}, "v720"},
		{detect.Variant{ID: "v360"}, "v360"},
		{detect.Variant{ID: "dash-v720"}, "v720"},                                           // yt-dlp's "<mpd id>-<rep id>"
		{detect.Variant{ID: "x", Height: 720, Codec: "h264", Bitrate: 4000}, "v720"},        // by properties
		{detect.Variant{ID: "x", Codec: "aac", Bitrate: 96000}, "a"},                        // audio
		{detect.Variant{ID: "x", Height: 360, Codec: "h264", Bitrate: 2000 * 1.05}, "v360"}, // tbr is a little off
	}
	for _, c := range cases {
		r, err := pickRep(m, c.v)
		if err != nil || r.ID != c.want {
			t.Errorf("%+v: %q %v, want %q", c.v, r.ID, err, c.want)
		}
	}
	if _, err := pickRep(m, detect.Variant{ID: "x", Height: 1080}); !errors.Is(err, dash.ErrUnsupported) {
		t.Errorf("no match: %v", err)
	}
	if _, err := pickRep(m, detect.Variant{ID: "x", VideoOnly: true}); !errors.Is(err, dash.ErrUnsupported) {
		t.Errorf("two videos fit: %v", err)
	}
}

// A Representation that is one file is fetched like any file.
func TestFetchDASHSingleFile(t *testing.T) {
	fastRetries(t)
	data := testData(t, 3<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.mpd" {
			fmt.Fprint(w, `<MPD type="static" mediaPresentationDuration="PT10S"><Period><AdaptationSet mimeType="video/mp4">
			<Representation id="1" bandwidth="100000" height="480"><BaseURL>files/v.mp4</BaseURL><SegmentBase indexRange="0-99"/></Representation>
			</AdaptationSet></Period></MPD>`)
			return
		}
		http.ServeContent(w, r, "v.mp4", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	dst := filepath.Join(t.TempDir(), "o.mp4")
	var total int64
	err := FetchDASH(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL + "/m.mpd", Protocol: "dash", Rep: "1"}, dst, 3,
		func(d, tt int64) { total = tt }, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) || total != int64(len(data)) {
		t.Fatalf("file %d bytes, total %d", len(got), total)
	}
}

// Run: a DASH video plus audio pair downloads natively; with no ffmpeg to
// merge, the parts are kept and named in the error. A live manifest needs ffmpeg.
func TestRunDASHWithoutFFmpeg(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 4, 5000)
	dir := t.TempDir()
	o := Options{OutDir: dir, Conns: 2, Engine: "native", FFmpegPath: "", HTTP: http.DefaultClient}
	t.Setenv("FFMPEG_PATH", "")
	t.Setenv("PATH", dir)
	single := Request{Title: "clip", Kind: detect.KindAudio, Parts: []detect.Variant{{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a", Format: "m4a", Label: "96kbps"}}}
	out, err := Run(context.Background(), o, single)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(out) != ".m4a" {
		t.Errorf("output %s", out)
	}
	if got, _ := os.ReadFile(out); !bytes.Equal(got, s.want("a")) {
		t.Fatal("file differs")
	}

	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<MPD type="dynamic"><Period><AdaptationSet mimeType="audio/mp4"><Representation id="a" bandwidth="1"/></AdaptationSet></Period></MPD>`)
	}))
	defer live.Close()
	_, err = Run(context.Background(), o, Request{Title: "live", Kind: detect.KindAudio, Parts: []detect.Variant{{URL: live.URL + "/l.mpd", Protocol: "dash", Rep: "a"}}})
	if err == nil || !strings.Contains(err.Error(), "needs ffmpeg") {
		t.Fatalf("live: %v", err)
	}
}

// With ffmpeg installed, a stream the native path can't take (here: no
// quality in the manifest fits the variant) goes to ffmpeg.
func TestRunDASHFallsBackToFFmpeg(t *testing.T) {
	ffmpeg, _ := detect.FindTool("ffmpeg", "FFMPEG_PATH")
	if ffmpeg == "" {
		t.Skip("ffmpeg not installed")
	}
	fastRetries(t)
	src := t.TempDir()
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=4:size=320x240:rate=25",
		"-c:v", "mpeg4", "-f", "dash", "-seg_duration", "1", "-use_template", "1", "-use_timeline", "0", "m.mpd")
	cmd.Dir = src // the dash muxer writes its segments to the working folder on Windows
	gen, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("could not make a test stream: %v %s", err, gen)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.FileServer(http.Dir(src)).ServeHTTP(w, r)
	}))
	defer srv.Close()
	var logs []string
	o := Options{OutDir: t.TempDir(), Conns: 2, Engine: "native", FFmpegPath: ffmpeg, HTTP: http.DefaultClient,
		Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}
	out, err := Run(context.Background(), o, Request{Title: "fb", Kind: detect.KindVideo, Parts: []detect.Variant{{URL: srv.URL + "/m.mpd", Protocol: "dash", ID: "x", Height: 1080}}})
	if err != nil {
		t.Fatalf("%v\n%s", err, strings.Join(logs, "\n"))
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() < 1000 {
		t.Fatalf("output %v %v", fi, err)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "with ffmpeg instead") {
		t.Errorf("no fallback logged: %v", logs)
	}
}

// The native path on a real DASH stream made by ffmpeg: the joined segments
// must be a file ffmpeg can decode from start to end.
func TestFetchDASHRealStreamDecodes(t *testing.T) {
	ffmpeg, _ := detect.FindTool("ffmpeg", "FFMPEG_PATH")
	if ffmpeg == "" {
		t.Skip("ffmpeg not installed")
	}
	fastRetries(t)
	src := t.TempDir()
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=6:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=duration=6", "-c:v", "mpeg4", "-c:a", "aac",
		"-f", "dash", "-seg_duration", "1", "-use_template", "1", "-use_timeline", "1", "m.mpd")
	cmd.Dir = src
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("could not make a test stream: %v %s", err, out)
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(src)))
	defer srv.Close()
	dir := t.TempDir()
	for _, rep := range []string{"0", "1"} { // video, audio
		dst := filepath.Join(dir, "rep"+rep+".mp4")
		if err := FetchDASH(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL + "/m.mpd", Protocol: "dash", Rep: rep}, dst, 3, nil, false); err != nil {
			t.Fatalf("rep %s: %v", rep, err)
		}
		out, err := exec.Command(ffmpeg, "-v", "error", "-i", dst, "-f", "null", "-").CombinedOutput()
		if err != nil || len(bytes.TrimSpace(out)) > 0 {
			t.Fatalf("rep %s does not decode cleanly: %v %s", rep, err, out)
		}
	}
	out := filepath.Join(dir, "merged.mp4")
	if err := Merge(context.Background(), ffmpeg, filepath.Join(dir, "rep0.mp4"), filepath.Join(dir, "rep1.mp4"), out); err != nil {
		t.Fatalf("merge: %v", err)
	}
}

// estProgress records what TotalEstimated was last told, per file.
type estProgress struct {
	mu  sync.Mutex
	est []bool
}

func (p *estProgress) Start(string)          { p.mu.Lock(); p.est = append(p.est, false); p.mu.Unlock() }
func (p *estProgress) Update(int64, int64)   {}
func (p *estProgress) Finish()               {}
func (p *estProgress) TotalEstimated(b bool) { p.mu.Lock(); p.est[len(p.est)-1] = b; p.mu.Unlock() }

// Segmented streams report estimated totals; a stream that is one file does not.
func TestRunTellsWhenTotalsAreEstimates(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 3, 2000)
	single := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/m.mpd" {
			fmt.Fprint(w, `<MPD type="static" mediaPresentationDuration="PT2S"><Period><AdaptationSet mimeType="audio/mp4">
			<Representation id="1" bandwidth="1000"><BaseURL>a.m4a</BaseURL></Representation></AdaptationSet></Period></MPD>`)
			return
		}
		http.ServeContent(w, r, "a.m4a", time.Time{}, bytes.NewReader(make([]byte, 5000)))
	}))
	defer single.Close()
	for name, c := range map[string]struct {
		url, rep string
		want     bool
	}{
		"segments":    {s.URL + "/m.mpd", "a", true},
		"single file": {single.URL + "/m.mpd", "1", false},
	} {
		p := &estProgress{}
		o := Options{OutDir: t.TempDir(), Conns: 2, Engine: "native", HTTP: http.DefaultClient, Progress: p}
		if _, err := Run(context.Background(), o, Request{Title: "x", Kind: detect.KindAudio, Parts: []detect.Variant{{URL: c.url, Protocol: "dash", Rep: c.rep, Format: "m4a"}}}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(p.est) != 1 || p.est[0] != c.want {
			t.Errorf("%s: estimated %v, want %v", name, p.est, c.want)
		}
	}
}

// Paused while segments are half downloaded: the halves are kept, and the next
// run asks only for the rest of each.
func TestFetchDASHKeepsHalfSegmentsOnPause(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 6, 100_000)
	ctx, cancel := context.WithCancel(context.Background())
	var stalled atomic.Int64
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Range") != "" {
			return false
		}
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		data := s.segment(parts[0], strings.TrimSuffix(strings.TrimSuffix(parts[1], ".m4s"), ".mp4"))
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.Header().Set("Accept-Ranges", "bytes")
		w.Write(data[:len(data)/2])
		w.(http.Flusher).Flush()
		if stalled.Add(1) == 3 {
			go func() { time.Sleep(200 * time.Millisecond); cancel() }() // the user pauses
		}
		<-r.Context().Done()
		return true
	})
	dst := filepath.Join(t.TempDir(), "a.m4a")
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a"}
	if err := FetchDASH(ctx, http.DefaultClient, v, dst, 3, nil, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want cancelled", err)
	}
	st := loadState(dst)
	if st == nil || len(st.Held) != 3 {
		t.Fatalf("state %+v, want 3 held segments", st)
	}

	var ranged, whole atomic.Int64
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.Header.Get("Range") != "" {
			ranged.Add(1)
		} else {
			whole.Add(1)
		}
		return false
	})
	var first int64 = -1
	err := FetchDASH(context.Background(), http.DefaultClient, v, dst, 3, func(d, tt int64) {
		if first < 0 {
			first = d
		}
	}, true)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, s.want("a")) {
		t.Fatal("resumed file differs")
	}
	if ranged.Load() != 3 {
		t.Errorf("%d requests continued a kept half, want 3 (%d whole)", ranged.Load(), whole.Load())
	}
	if first <= 0 {
		t.Errorf("progress started at %d, want the kept halves counted", first)
	}
	if _, err := os.Stat(heldPath(dst)); !os.IsNotExist(err) {
		t.Error("the .held file was left behind")
	}
}

// A segment that stalls halfway while the later ones come in is fetched a
// second time, and the download does not wait for the stalled copy.
func TestFetchDASHRacesASegmentThatFallsBehind(t *testing.T) {
	fastRetries(t)
	oa := raceAfter
	raceAfter = 200 * time.Millisecond
	t.Cleanup(func() { raceAfter = oa })
	s := newDashServer(t, 8, 4000)
	var first sync.Once
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/a/3.m4s" {
			return false
		}
		stall := false
		first.Do(func() { stall = true })
		if !stall {
			return false
		}
		w.Header().Set("Content-Length", strconv.Itoa(s.segSize))
		w.Write(s.segment("a", "3")[:s.segSize/2])
		w.(http.Flusher).Flush()
		<-r.Context().Done() // the rest never comes
		return true
	})
	dst := filepath.Join(t.TempDir(), "a.m4a")
	var last, total atomic.Int64
	prog := func(done, tot int64) { last.Store(done); total.Store(tot) }
	start := time.Now()
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a"}
	if err := FetchDASH(context.Background(), http.DefaultClient, v, dst, 4, prog, false); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v: the stalled segment was waited for", took)
	}
	want := s.want("a")
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, want) {
		t.Fatal("file differs")
	}
	if n := s.hitCount("/a/3.m4s"); n != 2 {
		t.Errorf("the stalled segment was asked for %d times, want 2 (a second copy)", n)
	}
	if last.Load() != int64(len(want)) {
		t.Errorf("progress ended at %d bytes, want %d (no double counting)", last.Load(), len(want))
	}
}

// A DASH video and its audio share the download's connections, the audio first.
func TestDASHVideoAndAudioShareConnectionsAudioFirst(t *testing.T) {
	fastRetries(t)
	s := newDashServer(t, 24, 20000)
	var mu sync.Mutex
	var order []string
	lastAt := map[string]time.Time{}
	s.setHook(func(w http.ResponseWriter, r *http.Request) bool {
		rep := strings.Split(strings.Trim(r.URL.Path, "/"), "/")[0]
		mu.Lock()
		order = append(order, rep)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond) // a little time on the line, so they overlap
		mu.Lock()
		lastAt[rep] = time.Now()
		mu.Unlock()
		return false
	})
	parts := []detect.Variant{
		{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "v720"},
		{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a"},
	}
	dir := t.TempDir()
	tmps := []string{filepath.Join(dir, "v"), filepath.Join(dir, "a")}
	ct := &countingTransport{base: http.DefaultTransport, all: true}
	o := Options{Conns: 4, HTTP: &http.Client{Transport: ct}}
	if err := fetchTogether(context.Background(), o, parts, tmps, []string{"video", "audio"}, ""); err != nil {
		t.Fatal(err)
	}
	for i, rep := range []string{"v720", "a"} {
		if got, _ := os.ReadFile(tmps[i]); !bytes.Equal(got, s.want(rep)) {
			t.Fatalf("%s differs", rep)
		}
	}
	if m := ct.most.Load(); m > 4 {
		t.Errorf("%d requests at once, want at most the 4 connections set", m)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) == 0 || order[0] != "a" {
		t.Errorf("first segment request for %v, want the audio", order[:min(1, len(order))])
	}
	if !lastAt["a"].Before(lastAt["v720"]) {
		t.Errorf("the audio finished at %v, after the video at %v", lastAt["a"], lastAt["v720"])
	}
}

// Segments are fetched over HTTP/1.1, each on its own TCP connection, even
// from a server that offers HTTP/2 (where they would share one connection).
func TestSegmentsAvoidHTTP2(t *testing.T) {
	s := &dashServer{count: 4, segSize: 1000, hits: map[string]int{}}
	var h2 atomic.Int32
	s.hook = func(w http.ResponseWriter, r *http.Request) bool {
		if r.ProtoMajor == 2 {
			h2.Add(1)
		}
		return false
	}
	s.Server = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.EnableHTTP2 = true
	s.StartTLS()
	t.Cleanup(s.Close)
	v := detect.Variant{URL: s.URL + "/m.mpd", Protocol: "dash", Rep: "a"}
	dst := filepath.Join(t.TempDir(), "a.m4a")
	if err := FetchDASH(context.Background(), s.Client(), v, dst, 3, nil, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, s.want("a")) {
		t.Fatal("file differs")
	}
	if n := h2.Load(); n > 0 {
		t.Errorf("%d segment requests over HTTP/2", n)
	}
}
