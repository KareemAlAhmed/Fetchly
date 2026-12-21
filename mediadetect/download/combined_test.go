package download

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mediadetect/detect"
)

// lockedProg records what the host is told, from any goroutine.
type lockedProg struct {
	mu     sync.Mutex
	starts []string
	dones  []int64
	total  int64
	ends   int
}

func (p *lockedProg) Start(role string) {
	p.mu.Lock()
	p.starts = append(p.starts, role)
	p.mu.Unlock()
}
func (p *lockedProg) Update(done, total int64) {
	p.mu.Lock()
	p.dones = append(p.dones, done)
	p.total = total
	p.mu.Unlock()
}
func (p *lockedProg) Finish() { p.mu.Lock(); p.ends++; p.mu.Unlock() }

// A video and its audio download at the same time, and the host sees one file:
// one Start, a count that only goes up, and the two sizes added up.
func TestVideoAndAudioDownloadTogetherAsOneFile(t *testing.T) {
	fastRetries(t)
	video, audio := testData(t, 3<<20), testData(t, 512<<10)
	var mu sync.Mutex
	var audioFirst, videoLast time.Time
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data := video
		if strings.HasSuffix(r.URL.Path, "/a") {
			data = audio
			mu.Lock()
			if audioFirst.IsZero() && r.Header.Get("Range") != "" {
				audioFirst = time.Now()
			}
			mu.Unlock()
		}
		time.Sleep(50 * time.Millisecond) // slow enough that the parts overlap
		http.ServeContent(w, r, "x", time.Time{}, bytes.NewReader(data))
		if data[0] == video[0] && len(data) == len(video) {
			mu.Lock()
			videoLast = time.Now()
			mu.Unlock()
		}
	}))
	defer srv.Close()

	parts := []detect.Variant{{URL: srv.URL + "/v", Size: int64(len(video))}, {URL: srv.URL + "/a"}}
	dir := t.TempDir()
	tmps := []string{filepath.Join(dir, "v"), filepath.Join(dir, "a")}
	host := &lockedProg{}
	one := newOneFile(host, "video", parts)
	o := Options{Conns: 4, HTTP: http.DefaultClient, Progress: one}
	if err := fetchTogether(context.Background(), o, parts, tmps, []string{"video", "audio"}, ""); err != nil {
		t.Fatal(err)
	}
	one.finish()

	for i, want := range [][]byte{video, audio} {
		if got, _ := os.ReadFile(tmps[i]); !bytes.Equal(got, want) {
			t.Fatalf("part %d differs", i)
		}
	}
	mu.Lock()
	if audioFirst.IsZero() || !audioFirst.Before(videoLast) {
		t.Errorf("the audio did not start while the video was downloading")
	}
	mu.Unlock()
	if len(host.starts) != 1 || host.starts[0] != "video" || host.ends != 1 {
		t.Fatalf("starts %v, finishes %d: want one file", host.starts, host.ends)
	}
	for i := 1; i < len(host.dones); i++ {
		if host.dones[i] < host.dones[i-1] {
			t.Fatalf("count went back: %d after %d", host.dones[i], host.dones[i-1])
		}
	}
	sum := int64(len(video) + len(audio))
	if last := host.dones[len(host.dones)-1]; last != sum || host.total != sum {
		t.Fatalf("ended at %d of %d, want %d of %d", last, host.total, sum, sum)
	}
}

// yt-dlp fetches the parts one after another; they still show as one file,
// counted on from where the video ended.
func TestSequentialPartsShowAsOneFile(t *testing.T) {
	host := &lockedProg{}
	one := newOneFile(host, "video", []detect.Variant{{}, {}})
	one.Start("video")
	one.Update(600, 1000)
	one.Update(1000, 1000)
	one.Finish()
	one.Start("audio")
	one.Update(100, 300)
	one.Update(300, 300)
	one.Finish()
	one.finish()
	if len(host.starts) != 1 || host.ends != 1 {
		t.Fatalf("starts %v, finishes %d", host.starts, host.ends)
	}
	want := []int64{0, 600, 1000, 1000, 1100, 1300}
	if len(host.dones) != len(want) {
		t.Fatalf("dones %v, want %v", host.dones, want)
	}
	for i := range want {
		if host.dones[i] != want[i] {
			t.Fatalf("dones %v, want %v", host.dones, want)
		}
	}
	if host.total != 1300 {
		t.Fatalf("total %d, want 1300", host.total)
	}
}
