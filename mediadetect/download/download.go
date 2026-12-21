// Package download fetches chosen variants: parallel ranged HTTP, ffmpeg for
// HLS/DASH and merging, and yt-dlp as a fallback.
package download

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mediadetect/detect"
)

var (
	// ChunkSize is the most bytes one request asks for. A connection fetches its
	// piece of the file in requests of this size (see ranges.go).
	ChunkSize int64 = 8 << 20
)

const userAgent = "Mozilla/5.0 (compatible; mediadetect/0.1)"

type ProgressFunc func(done, total int64)

func newReq(ctx context.Context, v detect.Variant, rng string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.URL, nil)
	if err != nil {
		return nil, err
	}
	for k, val := range v.Headers {
		switch strings.ToLower(k) {
		case "accept-encoding", "host", "range", "content-length":
			continue
		}
		req.Header.Set(k, val)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", userAgent)
	}
	if v.Referer != "" && req.Header.Get("Referer") == "" {
		req.Header.Set("Referer", v.Referer)
	}
	if rng != "" {
		req.Header.Set("Range", rng)
	}
	return req, nil
}

// probe asks for the first byte to learn the total size, whether ranges work,
// and the file's validators (ETag, Last-Modified) for safe resuming.
func probe(ctx context.Context, hc *http.Client, v detect.Variant) (total int64, ranges bool, val validator, err error) {
	req, err := newReq(ctx, v, "bytes=0-0")
	if err != nil {
		return 0, false, val, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, false, val, err
	}
	defer resp.Body.Close()
	if ct := strings.ToLower(resp.Header.Get("Content-Type")); strings.HasPrefix(ct, "text/html") {
		return 0, false, val, ErrWebPage
	}
	val = validator{ETag: resp.Header.Get("ETag"), LastModified: resp.Header.Get("Last-Modified")}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		cr := resp.Header.Get("Content-Range") // "bytes 0-0/12345"
		if i := strings.LastIndex(cr, "/"); i >= 0 {
			if n, err := strconv.ParseInt(cr[i+1:], 10, 64); err == nil && n > 0 {
				return n, true, val, nil
			}
		}
		return 0, false, val, nil
	case http.StatusOK:
		return resp.ContentLength, false, val, nil
	default:
		return 0, false, val, statusErr(resp)
	}
}

// FetchHTTP downloads v.URL to dst using up to conns parallel ranged requests.
// Falls back to one plain stream if the server doesn't support ranges.
func FetchHTTP(ctx context.Context, hc *http.Client, v detect.Variant, dst string, conns int, prog ProgressFunc) error {
	return fetchHTTP(ctx, hc, v, dst, conns, prog, false)
}

// FetchHTTPResumable is FetchHTTP that can be stopped and continued: it keeps a
// record of the finished chunks next to dst ("<dst>.resume"), and when that
// record matches the file on the server it downloads only the missing chunks.
// On error or cancellation dst and its record stay for the next attempt; once
// complete the record says so (RemoveTemps or Run's success path clean up).
// A server without range support cannot be resumed: such a file starts over.
func FetchHTTPResumable(ctx context.Context, hc *http.Client, v detect.Variant, dst string, conns int, prog ProgressFunc) error {
	return fetchHTTP(ctx, hc, v, dst, conns, prog, true)
}

// stateSaveEvery is how often a resumable download syncs its file and saves its chunk record.
var stateSaveEvery = 2 * time.Second

func fetchHTTP(ctx context.Context, hc *http.Client, v detect.Variant, dst string, conns int, prog ProgressFunc, resumable bool) error {
	noteEstimate(ctx, false)
	if resumable && prog != nil {
		// Show what an earlier attempt saved straight away, not after the probe's round trip.
		// If the probe finds the file changed, progress drops back to 0 below.
		if old := loadState(dst); old != nil && !old.Complete && old.Total > 0 {
			prog(old.savedBytes(), old.Total)
		}
	}
	total, ranges, val, err := probeRetrying(ctx, hc, v)
	if err != nil {
		return err
	}

	var done atomic.Int64
	report := func(n int64) {
		d := done.Add(n)
		if prog != nil {
			prog(d, total)
		}
	}

	if !ranges || total <= 0 {
		leaveLine(ctx)   // one stream, no connections from the shared set: the next part need not wait
		removeState(dst) // a plain stream always starts over
		f, err := os.Create(dst)
		if err != nil {
			return err
		}
		defer f.Close()
		return fetchStream(ctx, hc, v, f, report)
	}

	// Continue an earlier attempt when its record and file still fit, else start fresh.
	var f *os.File
	var have [][2]int64
	if resumable {
		if old := loadState(dst); old != nil && old.fits(total, val) {
			if rf, err := os.OpenFile(dst, os.O_RDWR, 0); err == nil {
				if fi, err := rf.Stat(); err == nil && fi.Size() == total {
					f, have = rf, old.haveRanges()
				} else {
					rf.Close()
				}
			}
		}
	}
	if f == nil {
		removeState(dst)
		if f, err = os.Create(dst); err != nil {
			return err
		}
		if err := preallocate(f, total); err != nil {
			f.Close()
			return err
		}
	}
	defer f.Close()

	if already := sumRanges(have); already > 0 {
		report(already) // the bar starts where the last attempt stopped
	} else if prog != nil {
		prog(0, total)
	}
	var save func([][2]int64)
	if resumable {
		save = func(rs [][2]int64) {
			saveState(dst, &partState{Total: total, ETag: val.ETag, LastModified: val.LastModified, Have: rs})
		}
	}
	if err := fetchRanges(ctx, hc, v, f, total, have, conns, report, save); err != nil {
		return err
	}
	finishPrealloc(f)
	if resumable {
		if err := f.Sync(); err != nil {
			return err
		}
		return saveState(dst, &partState{Complete: true})
	}
	return nil
}

// rangeClient returns a copy of hc whose requests go over HTTP/1.1, one TCP
// connection each. Over HTTP/2 all parallel ranges would be multiplexed onto a
// single connection, which adds no bandwidth. It also keeps enough idle
// connections per host that workers reuse them instead of re-dialing (and
// redoing TLS) for every chunk. A client whose Transport is not an
// *http.Transport is returned unchanged: there is no way to configure it.
func rangeClient(hc *http.Client, conns int) *http.Client {
	var tr *http.Transport
	switch t := hc.Transport.(type) {
	case nil:
		tr = http.DefaultTransport.(*http.Transport)
	case *http.Transport:
		tr = t
	default:
		return hc
	}
	t := tr.Clone() // keeps proxy, dialer, TLS roots and timeouts
	t.ForceAttemptHTTP2 = false
	t.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{} // non-nil, empty: HTTP/2 off
	if t.TLSClientConfig != nil {
		var protos []string
		for _, p := range t.TLSClientConfig.NextProtos {
			if p != "h2" {
				protos = append(protos, p)
			}
		}
		t.TLSClientConfig.NextProtos = protos
	}
	t.MaxIdleConnsPerHost = max(t.MaxIdleConnsPerHost, conns)
	c := *hc // keeps Jar, CheckRedirect, Timeout
	c.Transport = t
	return &c
}

func fetchStream(ctx context.Context, hc *http.Client, v detect.Variant, w io.Writer, report func(int64)) error {
	req, err := newReq(ctx, v, "")
	if err != nil {
		return err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusErr(resp)
	}
	buf := make([]byte, 64<<10)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return werr
			}
			report(int64(n))
		}
		if rerr == io.EOF {
			return nil
		}
		if rerr != nil {
			return rerr
		}
	}
}

// FetchStream downloads an HLS/DASH stream through ffmpeg, copying without
// re-encoding. prog (may be nil) gets the bytes written and an estimated total
// (0 while unknown, e.g. for live streams); hc reads the playlist for its length.
func FetchStream(ctx context.Context, hc *http.Client, ffmpeg string, v detect.Variant, dst string, prog ProgressFunc) error {
	noteEstimate(ctx, true)
	rep := &streamReporter{prog: prog}
	if prog != nil && hc != nil {
		if d, ok := streamDuration(ctx, hc, v); ok {
			rep.length = d
		}
		prog(0, 0)
	}
	var h strings.Builder
	for k, val := range v.Headers {
		switch strings.ToLower(k) {
		case "accept-encoding", "host", "range", "content-length":
			continue
		}
		fmt.Fprintf(&h, "%s: %s\r\n", k, val)
	}
	if _, ok := v.Headers["User-Agent"]; !ok {
		fmt.Fprintf(&h, "User-Agent: %s\r\n", userAgent)
	}
	if v.Referer != "" {
		fmt.Fprintf(&h, "Referer: %s\r\n", v.Referer)
	}
	pargs, err := detect.FFmpegProxyArgs(v.URL)
	if err != nil {
		return err
	}
	args := append([]string{"-y", "-hide_banner", "-loglevel", "error", "-nostats", "-progress", "pipe:1"}, pargs...)
	args = append(args, "-headers", h.String(), "-i", v.URL, "-c", "copy",
		"-flush_packets", "1", // write as packets arrive, so the reported size (and speed) moves smoothly
		dst)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	tail := &tailBuffer{max: 4 << 10}
	cmd.Stderr = io.MultiWriter(os.Stderr, tail)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	rep.read(out) // until ffmpeg closes its output
	if err := cmd.Wait(); err != nil {
		if msg := tail.lastLine(); msg != "" && ctx.Err() == nil {
			return fmt.Errorf("%w: %s", err, msg) // e.g. "Server returned 403 Forbidden", which LinkExpired recognises
		}
		return err
	}
	if prog != nil {
		if fi, err := os.Stat(dst); err == nil {
			prog(fi.Size(), fi.Size()) // the real size, replacing the estimate
		}
	}
	return nil
}

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	b   []byte
	max int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = t.b[len(t.b)-t.max:]
	}
	t.mu.Unlock()
	return len(p), nil
}

func (t *tailBuffer) lastLine() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := strings.Split(strings.TrimSpace(string(t.b)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// Merge combines a video file and an audio file into out without re-encoding.
func Merge(ctx context.Context, ffmpeg, video, audio, out string) error {
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", video, "-i", audio, "-map", "0:v:0", "-map", "1:a:0", "-c", "copy"}
	if strings.HasSuffix(strings.ToLower(out), ".mp4") {
		args = append(args, "-movflags", "+faststart")
	}
	args = append(args, out)
	cmd := exec.CommandContext(ctx, ffmpeg, args...)
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

// ViaYtDlp lets yt-dlp do the whole job for the given format ids.
// cookies (nil for none) is the browser login the scan used; yt-dlp gets it as a cookies file.
func ViaYtDlp(ctx context.Context, ytdlp, ffmpeg, pageURL string, ids []string, ext, out string, cookies []detect.Cookie, prog Progress, logf func(format string, args ...any)) error {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	args := append(detect.YtDlpArgs(ffmpeg), "--no-playlist", "--newline", "--no-colors",
		"--progress-template", "download:mdprog %(progress.downloaded_bytes)s %(progress.total_bytes)s %(progress.total_bytes_estimate)s",
		"-f", strings.Join(ids, "+"), "-o", out)
	if len(ids) > 1 {
		args = append(args, "--merge-output-format", ext)
	}
	if u, err := url.Parse(pageURL); err == nil && detect.IsYouTube(u) {
		// The ids may come from the quick scan's client: let yt-dlp find them there first.
		args = append(args, "--extractor-args", "youtube:player_client="+detect.YouTubeAllClients)
	}
	if bps := SpeedLimit.Get(); bps > 0 {
		// yt-dlp fetches by itself: it gets the limit as it stands now. (If another
		// download runs at the same time, the two together can go over it.)
		args = append(args, "--limit-rate", strconv.FormatInt(bps, 10))
	}
	if len(cookies) > 0 {
		path, remove, err := detect.WriteCookieFile(cookies)
		if err != nil {
			return fmt.Errorf("could not pass the browser's login to yt-dlp: %w", err)
		}
		defer remove()
		args = append(args, "--cookies", path)
	}
	args = append(args, pageURL)

	cmd := exec.CommandContext(ctx, ytdlp, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}

	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		tail []string // last stderr lines, for the error message
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		roles := []string{"video", "audio"}
		if len(ids) == 1 {
			roles = []string{"file"}
		}
		track := ytTracker{prog: prog, roles: roles}
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if rest, ok := strings.CutPrefix(line, "mdprog "); ok {
				track.update(rest)
				continue
			}
			if strings.TrimSpace(line) != "" {
				logf("yt-dlp: %s", line)
			}
		}
		track.finish()
	}()
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			line := sc.Text()
			if strings.TrimSpace(line) == "" {
				continue
			}
			logf("yt-dlp: %s", line)
			mu.Lock()
			if tail = append(tail, line); len(tail) > 3 {
				tail = tail[1:]
			}
			mu.Unlock()
		}
	}()
	wg.Wait()
	if err := cmd.Wait(); err != nil {
		mu.Lock()
		defer mu.Unlock()
		if len(tail) > 0 {
			return fmt.Errorf("yt-dlp: %w: %s", err, strings.Join(tail, "; "))
		}
		return fmt.Errorf("yt-dlp: %w", err)
	}
	return nil
}

// ytTracker turns yt-dlp's per-stream progress lines into Progress events.
// A drop in the downloaded byte count means yt-dlp moved on to the next stream.
type ytTracker struct {
	prog   Progress
	roles  []string
	idx    int
	active bool
	last   int64
}

func (t *ytTracker) update(rest string) {
	if t.prog == nil {
		return
	}
	f := strings.Fields(rest)
	if len(f) < 3 {
		return
	}
	done, _ := strconv.ParseInt(f[0], 10, 64)
	total, _ := strconv.ParseInt(f[1], 10, 64) // "NA" -> 0
	if total == 0 {
		total, _ = strconv.ParseInt(f[2], 10, 64)
	}
	if t.active && done < t.last {
		t.prog.Finish()
		t.active = false
		t.idx++
	}
	if !t.active {
		role := "file"
		if t.idx < len(t.roles) {
			role = t.roles[t.idx]
		}
		t.prog.Start(role)
		t.active = true
	}
	t.last = done
	t.prog.Update(done, total)
}

func (t *ytTracker) finish() {
	if t.prog != nil && t.active {
		t.prog.Finish()
		t.active = false
	}
}

// DefaultHTTPClient suits downloads: no overall timeout (that would cut long
// transfers short), but a limit on waiting for response headers.
func DefaultHTTPClient(conns int) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	// A media server that is serving answers in a second or two. One that has not
	// answered in 12 s has stopped serving this link (googlevideo does this): failing
	// sooner lets the download get a fresh link instead of waiting half a minute.
	tr.ResponseHeaderTimeout = 12 * time.Second
	tr.MaxIdleConnsPerHost = max(conns, 2)
	// Every connection reads through SpeedLimit (no-op while there is no limit).
	tr.DialContext = limitedDial((&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext)
	return &http.Client{Transport: tr}
}

// at is v asking for u instead (a quality's playlist, a segment, a key), with
// the headers moved over as a browser would: a site's cookies and login stay
// on that site (see detect.HeadersFor).
func at(v detect.Variant, u string) detect.Variant {
	sv := v
	sv.URL = u
	sv.Headers = detect.HeadersFor(v.Headers, v.URL, u, nil)
	return sv
}
