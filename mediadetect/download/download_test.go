package download

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediadetect/detect"
)

func testData(t *testing.T, n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFetchHTTPChunked(t *testing.T) {
	data := testData(t, 5<<20+123)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	old := ChunkSize
	ChunkSize = 1 << 20
	defer func() { ChunkSize = old }()

	dst := filepath.Join(t.TempDir(), "out.bin")
	var last atomic.Int64
	err := FetchHTTP(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 4,
		func(done, total int64) { last.Store(done) })
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes differ from source")
	}
	if last.Load() != int64(len(data)) {
		t.Fatalf("progress ended at %d, want %d", last.Load(), len(data))
	}
}

func TestFetchHTTPNoRangeSupport(t *testing.T) {
	data := testData(t, 300_000)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write(data) // ignores Range, always 200
	}))
	defer srv.Close()

	dst := filepath.Join(t.TempDir(), "out.bin")
	if err := FetchHTTP(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 4, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("bytes differ")
	}
}

func TestFetchHTTPRetriesAFailedChunk(t *testing.T) {
	data := testData(t, 3<<20)
	var failed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=0-0" && failed.CompareAndSwap(false, true) {
			http.Error(w, "boom", http.StatusInternalServerError) // first real chunk fails once
			return
		}
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	oldC, oldD := ChunkSize, RetryDelay
	ChunkSize, RetryDelay = 1<<20, 0
	defer func() { ChunkSize, RetryDelay = oldC, oldD }()

	dst := filepath.Join(t.TempDir(), "out.bin")
	if err := FetchHTTP(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, dst, 2, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("bytes differ after retry")
	}
}

func TestFetchHTTPReplaysHeaders(t *testing.T) {
	var gotUA, gotCookie atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUA.Store(r.Header.Get("User-Agent"))
		gotCookie.Store(r.Header.Get("Cookie"))
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader([]byte("hello")))
	}))
	defer srv.Close()
	v := detect.Variant{URL: srv.URL, Headers: map[string]string{"User-Agent": "Browsely/1", "Cookie": "s=1"}}
	if err := FetchHTTP(context.Background(), http.DefaultClient, v, filepath.Join(t.TempDir(), "o"), 1, nil); err != nil {
		t.Fatal(err)
	}
	if gotUA.Load() != "Browsely/1" || gotCookie.Load() != "s=1" {
		t.Fatalf("headers not replayed: ua=%v cookie=%v", gotUA.Load(), gotCookie.Load())
	}
}

func TestOutputExt(t *testing.T) {
	cases := []struct {
		v, a, want string
	}{
		{"h264", "aac", "mp4"}, {"av1", "aac", "mp4"}, {"vp9", "opus", "webm"},
		{"av1", "opus", "webm"}, {"h264", "opus", "mkv"}, {"vp9", "aac", "mkv"}, {"", "", "mkv"},
	}
	for _, c := range cases {
		got := OutputExt([]detect.Variant{{Codec: c.v}, {Codec: c.a}})
		if got != c.want {
			t.Errorf("%s+%s: got %s want %s", c.v, c.a, got, c.want)
		}
	}
	if OutputExt([]detect.Variant{{Protocol: "hls"}}) != "mp4" || OutputExt([]detect.Variant{{Format: "jpg"}}) != "jpg" {
		t.Error("single-part extension wrong")
	}
}

func TestSafeName(t *testing.T) {
	if got := SafeName(`a<b>:"c"/d\e|f?g*  h.`); got != "a_b___c__d_e_f_g_ h" {
		t.Fatalf("got %q", got)
	}
}

func TestFetchHTTPCancelStopsPromptly(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") == "bytes=0-0" {
			w.Header().Set("Content-Range", "bytes 0-0/10485760")
			w.WriteHeader(http.StatusPartialContent)
			w.Write([]byte{0})
			return
		}
		select { // stall every real chunk
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := FetchHTTP(ctx, http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "o"), 4, nil)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("want a prompt error after cancel, got err=%v after %v", err, time.Since(start))
	}
}

func TestFetchHTTPRefusesAWebPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<html>sign in</html>"))
	}))
	defer srv.Close()
	err := FetchHTTP(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL}, filepath.Join(t.TempDir(), "o"), 2, nil)
	if err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("want a clear 'web page' error, got %v", err)
	}
}

type recProg struct{ events []string }

func (r *recProg) Start(role string) { r.events = append(r.events, "start:"+role) }
func (r *recProg) Update(done, total int64) {
	r.events = append(r.events, fmt.Sprintf("u:%d/%d", done, total))
}
func (r *recProg) Finish() { r.events = append(r.events, "finish") }

// A fake yt-dlp (shell script) checks that progress lines are parsed, that
// nothing is printed by the library, and that stderr ends up in the error.
func TestViaYtDlpProgressAndErrors(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script as a fake yt-dlp")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "yt-dlp")
	script := "#!/bin/sh\n" +
		"echo 'mdprog 100 1000 NA'\necho 'mdprog 1000 1000 NA'\n" + // video stream
		"echo 'mdprog 50 NA 400'\necho 'mdprog 400 NA 400'\n" + // audio stream, only an estimate
		"echo '[Merger] merging' \n"
	os.WriteFile(fake, []byte(script), 0o755)

	var logs []string
	p := &recProg{}
	err := ViaYtDlp(context.Background(), fake, "", "https://x/y", []string{"137", "140"}, "mp4", filepath.Join(dir, "o.mp4"), nil, p,
		func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) })
	if err != nil {
		t.Fatal(err)
	}
	want := "start:video u:100/1000 u:1000/1000 finish start:audio u:50/400 u:400/400 finish"
	if got := strings.Join(p.events, " "); got != want {
		t.Errorf("events:\n got %s\nwant %s", got, want)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], "[Merger]") {
		t.Errorf("logs %v", logs)
	}

	os.WriteFile(fake, []byte("#!/bin/sh\necho 'ERROR: Video unavailable' >&2\nexit 1\n"), 0o755)
	err = ViaYtDlp(context.Background(), fake, "", "https://x/y", []string{"18"}, "mp4", filepath.Join(dir, "o.mp4"), nil, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "Video unavailable") {
		t.Errorf("error should carry yt-dlp's message, got %v", err)
	}
}
