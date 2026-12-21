package download

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mediadetect/detect"
)

func encryptAES128(t *testing.T, key, iv, plain []byte) []byte {
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	p := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]byte, len(p))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, p)
	return out
}

// hlsServer serves a master playlist (/master.m3u8) with two qualities, each
// a VOD media playlist of count segments; the 720p one is AES-128 encrypted.
type hlsServer struct {
	*httptest.Server
	count int
	key   []byte
	mu    sync.Mutex
	hits  map[string]int
	hook  func(w http.ResponseWriter, r *http.Request) bool
	live  bool
}

func newHLSServer(t *testing.T, count int) *hlsServer {
	s := &hlsServer{count: count, key: []byte("0123456789abcdef"), hits: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)
	return s
}

func (s *hlsServer) plain(q string, i int) []byte {
	b := bytes.Repeat([]byte(fmt.Sprintf("[%s seg %03d]", q, i)), 1500+i*37)
	return b
}

func (s *hlsServer) want(q string) []byte {
	var out []byte
	for i := 0; i < s.count; i++ {
		out = append(out, s.plain(q, i)...)
	}
	return out
}

func (s *hlsServer) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.hits[r.URL.Path]++
	hook, live := s.hook, s.live
	s.mu.Unlock()
	if hook != nil && hook(w, r) {
		return
	}
	switch r.URL.Path {
	case "/master.m3u8":
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=400000,RESOLUTION=640x360\n360/index.m3u8?sig=1\n#EXT-X-STREAM-INF:BANDWIDTH=900000,RESOLUTION=1280x720\n720/index.m3u8?sig=1\n")
		return
	case "/key":
		w.Write(s.key)
		return
	}
	var q string
	var i int
	if _, err := fmt.Sscanf(r.URL.Path, "/%3s/index.m3u8", &q); err == nil && strings.HasSuffix(r.URL.Path, ".m3u8") {
		var b strings.Builder
		b.WriteString("#EXTM3U\n#EXT-X-TARGETDURATION:2\n#EXT-X-MEDIA-SEQUENCE:100\n")
		if q == "720" {
			b.WriteString("#EXT-X-KEY:METHOD=AES-128,URI=\"/key\"\n")
		}
		for i := 0; i < s.count; i++ {
			fmt.Fprintf(&b, "#EXTINF:2.0,\nseg%d.ts\n", i)
		}
		if !live {
			b.WriteString("#EXT-X-ENDLIST\n")
		}
		fmt.Fprint(w, b.String())
		return
	}
	if _, err := fmt.Sscanf(r.URL.Path, "/%3s/seg%d.ts", &q, &i); err != nil || i < 0 || i >= s.count {
		http.NotFound(w, r)
		return
	}
	data := s.plain(q, i)
	if q == "720" {
		iv := make([]byte, 16)
		iv[15] = byte(100 + i) // the media sequence number
		data = encryptAES128(&testing.T{}, s.key, iv, data)
	}
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

func (s *hlsServer) hitCount(p string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[p]
}

func TestFetchHLSDecryptsAndPicksTheQuality(t *testing.T) {
	fastRetries(t)
	s := newHLSServer(t, 20)
	var last [2]int64
	dst := filepath.Join(t.TempDir(), "o")
	// A master playlist: the variant's height says which quality.
	v := detect.Variant{URL: s.URL + "/master.m3u8", Protocol: "hls", Height: 720}
	if err := FetchHLS(context.Background(), http.DefaultClient, v, dst, 4, func(d, tt int64) { last = [2]int64{d, tt} }, false); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, s.want("720")) {
		t.Fatalf("decrypted file differs (%d bytes, want %d)", len(got), len(s.want("720")))
	}
	if last[0] != int64(len(got)) || last[1] != int64(len(got)) {
		t.Errorf("last report %v for %d bytes", last, len(got))
	}
	if n := s.hitCount("/key"); n != 1 {
		t.Errorf("key fetched %d times, want once", n)
	}
	// The media playlist directly, clear segments.
	dst2 := filepath.Join(t.TempDir(), "o2")
	if err := FetchHLS(context.Background(), http.DefaultClient, detect.Variant{URL: s.URL + "/360/index.m3u8", Protocol: "hls"}, dst2, 2, nil, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst2); !bytes.Equal(got, s.want("360")) {
		t.Fatal("clear file differs")
	}
}

func TestFetchHLSResumes(t *testing.T) {
	fastRetries(t)
	old := stateSaveEvery
	stateSaveEvery = 0
	t.Cleanup(func() { stateSaveEvery = old })
	s := newHLSServer(t, 30)
	var served atomic.Int64
	ctx, cancel := context.WithCancel(context.Background())
	s.hook = func(w http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, ".ts") && served.Add(1) == 10 {
			cancel()
		}
		return false
	}
	dst := filepath.Join(t.TempDir(), "o")
	v := detect.Variant{URL: s.URL + "/720/index.m3u8?sig=1", Protocol: "hls"}
	if err := FetchHLS(ctx, http.DefaultClient, v, dst, 2, nil, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	st := loadState(dst)
	if st == nil || st.SegDone == 0 {
		t.Fatalf("state %+v", st)
	}
	s.mu.Lock()
	s.hook = nil
	s.mu.Unlock()
	// A refreshed link (new signature) continues the same record.
	v.URL = s.URL + "/720/index.m3u8?sig=2"
	if err := FetchHLS(context.Background(), http.DefaultClient, v, dst, 2, nil, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, s.want("720")) {
		t.Fatal("resumed file differs")
	}
	if n := s.hitCount("/720/seg0.ts"); n != 1 {
		t.Errorf("first segment fetched %d times", n)
	}
}

func TestRunHLSLiveNeedsFFmpeg(t *testing.T) {
	fastRetries(t)
	s := newHLSServer(t, 3)
	s.live = true
	t.Setenv("FFMPEG_PATH", "")
	t.Setenv("PATH", t.TempDir())
	o := Options{OutDir: t.TempDir(), Conns: 2, Engine: "native", HTTP: http.DefaultClient}
	_, err := Run(context.Background(), o, Request{Title: "live", Kind: detect.KindVideo, Parts: []detect.Variant{{URL: s.URL + "/360/index.m3u8", Protocol: "hls"}}})
	if err == nil || !strings.Contains(err.Error(), "needs ffmpeg") {
		t.Fatalf("err %v", err)
	}
}

// makeHLS has ffmpeg write an HLS stream into a new folder; extra are
// output options. It skips the test when ffmpeg is missing.
func makeHLS(t *testing.T, extra ...string) (ffmpeg, dir string) {
	ffmpeg, _ = detect.FindTool("ffmpeg", "FFMPEG_PATH")
	if ffmpeg == "" {
		t.Skip("ffmpeg not installed")
	}
	dir = t.TempDir()
	args := []string{"-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=duration=6:size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=duration=6", "-c:v", "libx264", "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-c:a", "aac", "-f", "hls", "-hls_time", "1", "-hls_playlist_type", "vod"}
	args = append(append(args, extra...), "index.m3u8")
	cmd := exec.Command(ffmpeg, args...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("could not make a test stream: %v %s", err, out)
	}
	return ffmpeg, dir
}

func decodesCleanly(t *testing.T, ffmpeg, path string) {
	t.Helper()
	out, err := exec.Command(ffmpeg, "-v", "error", "-i", path, "-f", "null", "-").CombinedOutput()
	if err != nil || len(bytes.TrimSpace(out)) > 0 {
		t.Fatalf("%s does not decode cleanly: %v %s", filepath.Base(path), err, out)
	}
}

// A real encrypted MPEG-TS stream made by ffmpeg: downloaded natively,
// decrypted, and turned into an MP4.
func TestRunHLSRealEncryptedTS(t *testing.T) {
	fastRetries(t)
	keyDir := t.TempDir()
	keyFile := filepath.Join(keyDir, "k.bin")
	os.WriteFile(keyFile, []byte("fedcba9876543210"), 0o600)
	info := filepath.Join(keyDir, "k.info")
	os.WriteFile(info, []byte("k.bin\n"+keyFile+"\n"), 0o600)
	ffmpeg, src := makeHLS(t, "-hls_key_info_file", info)
	os.WriteFile(filepath.Join(src, "k.bin"), []byte("fedcba9876543210"), 0o600)
	srv := httptest.NewServer(http.FileServer(http.Dir(src)))
	defer srv.Close()

	var logs []string
	o := Options{OutDir: t.TempDir(), Conns: 3, Engine: "native", FFmpegPath: ffmpeg, HTTP: http.DefaultClient,
		Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}
	out, err := Run(context.Background(), o, Request{Title: "enc", Kind: detect.KindVideo, Parts: []detect.Variant{{URL: srv.URL + "/index.m3u8", Protocol: "hls"}}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(logs, "\n"), "with ffmpeg instead") {
		t.Fatalf("fell back to ffmpeg: %v", logs)
	}
	if filepath.Ext(out) != ".mp4" || sniffContainer(out) != "mp4" {
		t.Fatalf("output %s is %q", out, sniffContainer(out))
	}
	decodesCleanly(t, ffmpeg, out)
	if left, _ := filepath.Glob(filepath.Join(o.OutDir, "*.part*")); len(left) > 0 {
		t.Errorf("temp files left: %v", left)
	}
}

// Without ffmpeg an MPEG-TS stream is saved as .ts, not as a misnamed .mp4.
func TestRunHLSTSWithoutFFmpeg(t *testing.T) {
	fastRetries(t)
	ffmpeg, src := makeHLS(t)
	srv := httptest.NewServer(http.FileServer(http.Dir(src)))
	defer srv.Close()
	t.Setenv("FFMPEG_PATH", "")
	t.Setenv("PATH", t.TempDir())
	o := Options{OutDir: t.TempDir(), Conns: 2, Engine: "native", HTTP: http.DefaultClient}
	out, err := Run(context.Background(), o, Request{Title: "plain", Kind: detect.KindVideo, Parts: []detect.Variant{{URL: srv.URL + "/index.m3u8", Protocol: "hls"}}})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(out) != ".ts" {
		t.Fatalf("output %s", out)
	}
	decodesCleanly(t, ffmpeg, out)
}

// fMP4 segments join into an MP4 directly.
func TestRunHLSRealFMP4(t *testing.T) {
	fastRetries(t)
	ffmpeg, src := makeHLS(t, "-hls_segment_type", "fmp4")
	srv := httptest.NewServer(http.FileServer(http.Dir(src)))
	defer srv.Close()
	t.Setenv("PATH", t.TempDir()) // no ffmpeg needed for this one
	t.Setenv("FFMPEG_PATH", "")
	o := Options{OutDir: t.TempDir(), Conns: 2, Engine: "native", HTTP: http.DefaultClient}
	out, err := Run(context.Background(), o, Request{Title: "fmp4", Kind: detect.KindVideo, Parts: []detect.Variant{{URL: srv.URL + "/index.m3u8", Protocol: "hls"}}})
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(out) != ".mp4" || sniffContainer(out) != "mp4" {
		t.Fatalf("output %s is %q", out, sniffContainer(out))
	}
	decodesCleanly(t, ffmpeg, out)
}

func TestDecryptRejectsWrongKey(t *testing.T) {
	enc := encryptAES128(t, []byte("0123456789abcdef"), make([]byte, 16), []byte("some segment data"))
	if _, err := decryptAES128([]byte("fedcba9876543210"), make([]byte, 16), enc); err == nil {
		t.Error("a wrong key went unnoticed") // padding check; may rarely pass by chance, but not with this data
	}
	if got, err := decryptAES128([]byte("0123456789abcdef"), make([]byte, 16), enc); err != nil || string(got) != "some segment data" {
		t.Errorf("%q %v", got, err)
	}
}

func TestFetchHLSSeparateAudioGoesToFFmpeg(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "#EXTM3U\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"en\",URI=\"a.m3u8\"\n#EXT-X-STREAM-INF:BANDWIDTH=1,AUDIO=\"a\"\nv.m3u8\n")
	}))
	defer srv.Close()
	err := FetchHLS(context.Background(), http.DefaultClient, detect.Variant{URL: srv.URL + "/m.m3u8", Protocol: "hls"}, filepath.Join(t.TempDir(), "o"), 1, nil, false)
	if !nativeUnsupported(err) {
		t.Fatalf("err %v", err)
	}
}
