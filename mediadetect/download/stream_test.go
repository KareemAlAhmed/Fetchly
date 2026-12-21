package download

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mediadetect/detect"
)

func TestHLSDuration(t *testing.T) {
	media := "#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:6.0,\na.ts\n#EXTINF:6.000,\nb.ts\n#EXTINF:2.5,title\nc.ts\n#EXT-X-ENDLIST\n"
	d, final, next := hlsDuration(media)
	if d != 14500*time.Millisecond || !final || next != "" {
		t.Fatalf("media: %v %v %q", d, final, next)
	}
	live := "#EXTM3U\n#EXTINF:6.0,\na.ts\n#EXTINF:6.0,\nb.ts\n"
	if _, final, _ := hlsDuration(live); final {
		t.Error("live playlist taken as complete")
	}
	vod := "#EXTM3U\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:4,\na.ts\n"
	if d, final, _ := hlsDuration(vod); !final || d != 4*time.Second {
		t.Errorf("VOD type: %v %v", d, final)
	}
	master := "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360\nlow/index.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=2000000\nhigh/index.m3u8\n"
	if _, _, next := hlsDuration(master); next != "low/index.m3u8" {
		t.Errorf("master: next %q", next)
	}
}

func TestDASHDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"PT1H2M3.5S": time.Hour + 2*time.Minute + 3500*time.Millisecond,
		"PT0H10M0S":  10 * time.Minute,
		"PT634.566S": 634566 * time.Millisecond,
		"P1DT1S":     24*time.Hour + time.Second,
	}
	for in, want := range cases {
		if got, ok := parseISODuration(in); !ok || got != want {
			t.Errorf("%s: %v %v, want %v", in, got, ok, want)
		}
	}
	for _, bad := range []string{"", "PT", "1H", "PTxS"} {
		if _, ok := parseISODuration(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if d, ok := dashDuration(`<MPD type="static" mediaPresentationDuration="PT30S">`); !ok || d != 30*time.Second {
		t.Errorf("static MPD: %v %v", d, ok)
	}
	if _, ok := dashDuration(`<MPD type="dynamic" mediaPresentationDuration="PT30S">`); ok {
		t.Error("live MPD given a length")
	}
}

func TestStreamReporterEstimates(t *testing.T) {
	var done, total int64
	r := &streamReporter{length: 100 * time.Second, prog: func(d, tt int64) { done, total = d, tt }}
	feed := func(size, us string) {
		for _, l := range []string{"total_size=" + size, "out_time_us=" + us, "out_time_ms=" + us, "progress=continue"} {
			r.line(l)
		}
	}
	feed("100000", "1000000") // 1 s of 100: too early to estimate
	if done != 100000 || total != 0 {
		t.Fatalf("early: %d / %d", done, total)
	}
	feed("1000000", "10000000") // 10 s: 1 MB, so about 10 MB in all
	if done != 1000000 || total != 10000000 {
		t.Fatalf("estimate: %d / %d", done, total)
	}
	feed("N/A", "20000000") // a size ffmpeg could not tell keeps the last one
	if done != 1000000 {
		t.Fatalf("N/A size: %d", done)
	}

	unknown := &streamReporter{prog: func(d, tt int64) { done, total = d, tt }}
	unknown.line("total_size=5000")
	unknown.line("out_time_us=90000000")
	unknown.line("progress=continue")
	if done != 5000 || total != 0 {
		t.Fatalf("live: %d / %d", done, total)
	}
}

// A real run through ffmpeg: an HLS stream made by ffmpeg, served over HTTP.
func TestFetchStreamReportsProgress(t *testing.T) {
	ffmpeg, _ := detect.FindTool("ffmpeg", "FFMPEG_PATH")
	if ffmpeg == "" {
		t.Skip("ffmpeg not installed")
	}
	src := t.TempDir()
	gen := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi",
		"-i", "testsrc=duration=12:size=1280x720:rate=25", "-c:v", "mpeg2video", "-q:v", "2",
		"-f", "hls", "-hls_time", "1", "-hls_playlist_type", "vod", filepath.Join(src, "index.m3u8"))
	if out, err := gen.CombinedOutput(); err != nil {
		t.Skipf("could not make a test stream: %v %s", err, out)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond) // spread the download out, so progress is seen along the way
		http.FileServer(http.Dir(src)).ServeHTTP(w, r)
	}))
	defer srv.Close()

	var mu sync.Mutex
	var calls [][2]int64
	dst := filepath.Join(t.TempDir(), "o.mp4")
	v := detect.Variant{URL: srv.URL + "/index.m3u8", Protocol: "hls"}
	err := FetchStream(context.Background(), http.DefaultClient, ffmpeg, v, dst, func(d, tt int64) {
		mu.Lock()
		calls = append(calls, [2]int64{d, tt})
		mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) < 3 {
		t.Fatalf("only %d progress reports", len(calls))
	}
	t.Logf("file %d bytes; reports (done, estimated total): %v", fi.Size(), calls)
	last := calls[len(calls)-1]
	if last[0] != fi.Size() || last[1] != fi.Size() {
		t.Fatalf("last report %v, file is %d bytes", last, fi.Size())
	}
	estimated := 0
	for _, c := range calls[:len(calls)-1] {
		if c[1] > 0 {
			estimated++
			if c[0] > c[1] {
				t.Fatalf("done %d above total %d", c[0], c[1])
			}
			if c[1] < fi.Size()/3 || c[1] > fi.Size()*3 {
				t.Errorf("estimate %d far from the real %d", c[1], fi.Size())
			}
		}
	}
	if estimated < 3 {
		t.Fatalf("only %d reports with an estimated total: %v", estimated, calls)
	}
}
