package download

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mediadetect/detect"
)

// Segmented streams (DASH and HLS): segments are fetched several at a time,
// each with the usual retries, and appended to the file in order.

// errSegUnsupported: the server or the segment list can't be handled natively;
// the caller may hand the stream to ffmpeg.
var errSegUnsupported = errors.New("segments can't be fetched natively")

// segment is one piece of a stream: a URL, a byte range of it ("first-last",
// empty = all), and an AES-128 key to decrypt it with (nil = clear).
type segment struct {
	URL   string
	Range string
	Key   *segKey
}

type segKey struct {
	URL string
	IV  [16]byte
}

// segResult is a fetched segment waiting to be written. On an error, data is
// what had arrived of it (raw, still encrypted), kept if the download stops.
type segResult struct {
	idx   int
	data  []byte
	err   error
	racer bool // from a second copy (see take in fetchSegments)
}

// loadHeld reads the segments a stopped download kept; nil when there are
// none or the file does not match its record.
func loadHeld(dst string, held []heldSeg, from, n int) map[int]segResult {
	if len(held) == 0 {
		return nil
	}
	b, err := os.ReadFile(heldPath(dst))
	if err != nil {
		return nil
	}
	out := map[int]segResult{}
	off := int64(0)
	for _, h := range held {
		if h.Idx < from || h.Idx >= n || h.N <= 0 || off+h.N > int64(len(b)) {
			return nil
		}
		r := segResult{idx: h.Idx, data: b[off : off+h.N : off+h.N]}
		if !h.Whole {
			r.err = errPartial
		}
		out[h.Idx] = r
		off += h.N
	}
	if off != int64(len(b)) {
		return nil
	}
	return out
}

// errPartial marks a held segment that is only begun.
var errPartial = errors.New("segment only partly downloaded")

// saveHeld writes the kept segments to the .held file (synced, then renamed
// into place) and returns their record; nil if there are none or it failed.
func saveHeld(dst string, rs []segResult) []heldSeg {
	var held []heldSeg
	var size int
	for _, r := range rs {
		if len(r.data) > 0 && r.idx >= 0 {
			held = append(held, heldSeg{Idx: r.idx, N: int64(len(r.data)), Whole: r.err == nil})
			size += len(r.data)
		}
	}
	if len(held) == 0 {
		os.Remove(heldPath(dst))
		return nil
	}
	buf := make([]byte, 0, size)
	for _, r := range rs {
		if len(r.data) > 0 && r.idx >= 0 {
			buf = append(buf, r.data...)
		}
	}
	tmp := heldPath(dst) + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return nil
	}
	_, err = f.Write(buf)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil || os.Rename(tmp, heldPath(dst)) != nil {
		os.Remove(tmp)
		return nil
	}
	return held
}

// fetchSegments downloads segs (init segment first, if any) and appends them
// to dst in order. guess is a size estimate from the manifest (0 = none).
func fetchSegments(ctx context.Context, hc *http.Client, v detect.Variant, segs []segment, rep, dst string, conns int, guess int64, prog ProgressFunc, resumable bool) error {
	noteEstimate(ctx, true)
	n := len(segs)
	start, written := 0, int64(0)
	var held map[int]segResult // segments a stopped download kept, by index
	if resumable {
		if st := loadState(dst); st != nil && !st.Complete && st.Rep == rep && st.Segments == n && st.SegDone >= 0 && st.SegDone <= n {
			if fi, err := os.Stat(dst); err == nil && fi.Size() >= st.Written {
				start, written = st.SegDone, st.Written
				held = loadHeld(dst, st.Held, start, n)
			}
		}
	}
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return &diskError{err}
	}
	defer f.Close()
	if err := f.Truncate(written); err != nil {
		return &diskError{err}
	}
	if _, err := f.Seek(written, io.SeekStart); err != nil {
		return &diskError{err}
	}

	conns = max(conns, 1)
	// HTTP/1.1, one TCP connection per request, as for ranges: over HTTP/2 all
	// the "connections" would be streams of one TCP connection, sharing its
	// speed, and one reset would stop them all.
	hc = rangeClient(hc, conns)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	sess := sessionOf(ctx, conns)
	base := turnOf(ctx)
	keys := &keyCache{keys: map[string][]byte{}}

	// Progress: bytes on disk plus bytes received for segments not written yet.
	var inflight atomic.Int64
	var progMu sync.Mutex
	done := start
	report := func() {
		if prog == nil {
			return
		}
		progMu.Lock()
		defer progMu.Unlock()
		have := written + inflight.Load()
		total := guess
		if done >= min(3, n) && done > 0 {
			// The average segment so far, times the count: closer than the manifest's
			// bandwidth, which is usually a peak.
			total = written * int64(n) / int64(done)
		}
		if total > 0 {
			total = max(total, have)
		}
		prog(have, total)
	}
	got := func(k int64) {
		inflight.Add(k)
		report()
	}
	for _, r := range held {
		inflight.Add(int64(len(r.data))) // counted as received already
	}
	report()

	// save records the segments on disk and, when the download stops, keeps
	// the ones still being fetched (stopped = those results).
	save := func(stopped []segResult) {
		if !resumable {
			return
		}
		if f.Sync() == nil {
			st := &partState{Rep: rep, Segments: n, SegDone: done, Written: written}
			if stopped != nil {
				st.Held = saveHeld(dst, stopped)
			}
			saveState(dst, st)
		}
	}

	// The dispatcher starts segment fetches in order, at most window ahead of
	// the writer; the writer takes them in the same order. Each segment waits
	// for a connection with its own turn (base + index), so the earliest
	// segments, and an audio part's before a video part's, get them first.
	window := 2 * conns
	order := make(chan *segJob, window)
	finished := make([]atomic.Bool, n) // fetched whole, by any copy
	var wg sync.WaitGroup
	fetch := func(j *segJob, copyCtx context.Context, buf []byte, count func(int64), racer bool) {
		defer wg.Done()
		data, err := fetchSegment(copyCtx, hc, v, segs[j.idx], j.idx, sess, base, keys, buf, count)
		if err == nil {
			finished[j.idx].Store(true)
		}
		j.ch <- segResult{j.idx, data, err, racer}
	}
	go func() {
		defer close(order)
		for i := start; i < n; i++ {
			jctx, jcancel := context.WithCancel(ctx)
			j := &segJob{idx: i, ch: make(chan segResult, 2), ctx: jctx, cancel: jcancel}
			select {
			case order <- j:
			case <-ctx.Done():
				jcancel()
				return
			}
			if h, ok := held[i]; ok && h.err == nil {
				finished[i].Store(true)
				j.ch <- h // kept whole by the last run: nothing to fetch
				continue
			}
			j.count.n = int64(len(held[i].data)) // a begun segment from the last run, counted already
			wg.Add(1)
			go fetch(j, jctx, held[i].data, func(k int64) { j.count.add(k, got) }, false)
		}
	}()

	// take waits for job j's segment. When it falls behind (the writer has
	// waited raceAfter for it while later segments are already in), a second
	// copy is fetched from the start; the first copy to finish is kept and
	// the other stopped. Progress counts the original until a racer wins.
	need := max(1, conns/2)
	take := func(j *segJob) segResult {
		pending, raced := 1, false
		var tick <-chan time.Time
		if raceSegments {
			t := time.NewTicker(raceAfter / 4)
			defer t.Stop()
			tick = t.C
		}
		began := time.Now()
		var orig, other *segResult
		for pending > 0 {
			select {
			case r := <-j.ch:
				pending--
				if r.err == nil {
					if r.racer {
						j.count.takeOver(int64(len(r.data)), got)
						if traceSlow {
							fmt.Fprintf(os.Stderr, "[race] segment %d: the second copy won\n", j.idx+1)
						}
					}
					j.cancel()
					return r
				}
				if r.racer {
					other = &r
				} else {
					orig = &r
				}
			case <-tick:
				if raced || pending == 0 || ctx.Err() != nil || time.Since(began) < raceAfter {
					continue
				}
				ahead := 0
				for k := j.idx + 1; k < min(n, j.idx+1+window); k++ {
					if finished[k].Load() {
						ahead++
					}
				}
				// Behind: later segments are in while this one is not, or it has
				// received nothing for a while although the download still does.
				stuck := j.count.quietFor(began) >= 2*raceAfter && !sess.stalledFor(raceAfter)
				if ahead < need && !stuck {
					continue
				}
				raced = true
				pending++
				if traceSlow {
					fmt.Fprintf(os.Stderr, "[race] segment %d is behind (%d later ones in): fetching a second copy\n", j.idx+1, ahead)
				}
				wg.Add(1)
				go fetch(j, j.ctx, nil, func(int64) {}, true)
			}
		}
		j.cancel()
		// Both copies failed (or there was one): the original's result keeps
		// what it got, and its error says why, unless it was only stopped.
		if orig == nil {
			return *other
		}
		if other != nil && errors.Is(orig.err, context.Canceled) && ctx.Err() == nil {
			orig.err = other.err
		}
		return *orig
	}

	var failure error
	var stopped []segResult // the segments not written when the download stopped
	lastSave := time.Now()
	for j := range order {
		r := take(j)
		if r.err != nil {
			failure = r.err
			stopped = append(stopped, r)
			break
		}
		if _, err := f.Write(r.data); err != nil {
			failure = &diskError{err}
			stopped = append(stopped, r)
			break
		}
		progMu.Lock()
		written += int64(len(r.data))
		inflight.Add(-int64(len(r.data)))
		done++
		progMu.Unlock()
		report()
		if time.Since(lastSave) >= stateSaveEvery {
			save(nil)
			lastSave = time.Now()
		}
	}
	cancel()
	for j := range order { // let the fetches stop; keep what each got
		stopped = append(stopped, take(j))
	}
	wg.Wait()

	if failure == nil && done < n {
		failure = ctx.Err() // cancelled from outside
		if failure == nil {
			failure = context.Canceled
		}
	}
	if failure != nil {
		save(stopped)
		return failure
	}
	if err := f.Sync(); err != nil {
		return &diskError{err}
	}
	if resumable {
		saveState(dst, &partState{Complete: true})
		os.Remove(heldPath(dst))
	}
	if prog != nil {
		prog(written, written)
	}
	return nil
}

// segJob is one segment on its way to the writer: its copies (the original
// fetch, and a racer if it fell behind) send their results to ch.
type segJob struct {
	idx    int
	ch     chan segResult
	ctx    context.Context
	cancel context.CancelFunc
	count  segCount
}

// segCount is the progress counted for a segment's original fetch, so a racer
// that wins replaces it instead of adding to it.
type segCount struct {
	mu   sync.Mutex
	n    int64
	at   time.Time // when the original last received data
	dead bool
}

func (c *segCount) add(k int64, got func(int64)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if k > 0 {
		c.at = time.Now()
	}
	if !c.dead {
		c.n += k
		got(k)
	}
}

// quietFor is how long the original has received nothing (counting from
// since when it received nothing yet).
func (c *segCount) quietFor(since time.Time) time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.at.After(since) {
		since = c.at
	}
	return time.Since(since)
}

// takeOver: a racer of size bytes won; the original counts no more.
func (c *segCount) takeOver(size int64, got func(int64)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dead {
		c.dead = true
		got(size - c.n)
		c.n = size
	}
}

// Segment racing: a segment the writer has waited raceAfter for, while
// later ones are already in, is fetched a second time.
var (
	raceSegments = true
	raceAfter    = 3 * time.Second
)

// fetchSegment downloads one segment whole, retrying like a ranged span: a
// connection that drops keeps what it got and asks for the rest. buf is the
// start of the segment from an earlier run (raw), or nil. On an error it
// returns what it has of the segment, raw, so a stopped download can keep it.
// idx -1 is a key. It waits for a connection of sess with turn base+idx+1.
func fetchSegment(ctx context.Context, hc *http.Client, v detect.Variant, s segment, idx int, sess *session, base int, keys *keyCache, buf []byte, got func(int64)) ([]byte, error) {
	sv := at(v, s.URL)
	gate := sess.gate
	turn := base + idx + 1
	rt := &retrier{s: sess}
	for {
		// In line: a hold at the front for this part (holdHead) has done its job.
		if err := gate.acquireQueued(ctx, turn, func() { sess.releaseHead(base) }); err != nil {
			return buf, err
		}
		before := len(buf)
		var err error
		buf, err = fetchSegmentOnce(ctx, hc, sv, s.Range, buf, sess, got)
		gate.release()
		if err == nil {
			if s.Key == nil {
				return buf, nil
			}
			out, err := keys.decrypt(ctx, hc, v, sess, base, s.Key, buf)
			if err != nil {
				return nil, err // whole but not decrypted: nothing worth keeping
			}
			got(int64(len(out) - len(buf))) // padding removed: keep the progress count exact
			return out, nil
		}
		if ctx.Err() != nil {
			return buf, ctx.Err()
		}
		if errors.Is(err, errSegUnsupported) {
			return nil, err
		}
		if len(buf) > before {
			rt.progressed()
		}
		wait, gerr := rt.next(err)
		if gerr != nil {
			if gerr == err {
				return buf, fmt.Errorf("segment %d: %w", idx+1, err)
			}
			return buf, gerr
		}
		if traceSlow {
			fmt.Fprintf(os.Stderr, "[retry] segment %d: %v; asking again in %v\n", idx+1, err, wait.Round(time.Millisecond))
		}
		notifyRetry(ctx, wait, err)
		if err := sleepCtx(ctx, wait); err != nil {
			return buf, err
		}
	}
}

// fetchSegmentOnce makes one request for a segment, appending to buf what it
// got so far (it continues after buf's bytes when buf is not empty).
func fetchSegmentOnce(ctx context.Context, hc *http.Client, v detect.Variant, rng string, buf []byte, sess *session, got func(int64)) ([]byte, error) {
	var a, b int64 = 0, -1 // the segment's range in the file; b = -1: to the end
	if rng != "" {
		x, y, ok := strings.Cut(rng, "-")
		var err1, err2 error
		a, err1 = strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		b, err2 = strconv.ParseInt(strings.TrimSpace(y), 10, 64)
		if !ok || err1 != nil || err2 != nil || b < a {
			return buf, fmt.Errorf("%w: bad segment range %q", errSegUnsupported, rng)
		}
	}
	from := a + int64(len(buf))
	header := ""
	switch {
	case b >= 0:
		header = fmt.Sprintf("bytes=%d-%d", from, b)
	case from > 0:
		header = fmt.Sprintf("bytes=%d-", from)
	}
	req, err := newReq(ctx, v, header)
	if err != nil {
		return buf, err
	}
	sess.inFlight.Add(1) // sent and not ended: a refusal elsewhere meanwhile is a limit, not an expiry
	defer sess.inFlight.Add(-1)
	resp, err := hc.Do(req)
	if err != nil {
		return buf, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
	case http.StatusOK:
		if from > 0 && rng == "" {
			// Asked to continue, got the whole segment again: start it over.
			got(-int64(len(buf)))
			buf = buf[:0]
		} else if header != "" {
			return buf, fmt.Errorf("%w: the server ignores byte ranges", errSegUnsupported)
		}
	default:
		return buf, statusErr(resp)
	}
	chunk := make([]byte, 64<<10)
	for {
		k, rerr := resp.Body.Read(chunk)
		if k > 0 {
			if len(buf)+k > maxSegmentBytes {
				return buf, fmt.Errorf("%w: segment larger than %d MB", errSegUnsupported, maxSegmentBytes>>20)
			}
			buf = append(buf, chunk[:k]...)
			sess.onData()
			got(int64(k))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return buf, rerr
		}
	}
	if b >= 0 && int64(len(buf)) != b-a+1 {
		return buf, io.ErrUnexpectedEOF
	}
	return buf, nil
}

// keyCache fetches each AES-128 key once.
type keyCache struct {
	mu   sync.Mutex
	keys map[string][]byte
}

func (c *keyCache) get(ctx context.Context, hc *http.Client, v detect.Variant, sess *session, base int, u string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock() // one fetch per key; the others wait for it
	if k, ok := c.keys[u]; ok {
		return k, nil
	}
	k, err := fetchSegment(ctx, hc, v, segment{URL: u}, -1, sess, base, c, nil, func(int64) {})
	if err != nil {
		return nil, fmt.Errorf("the decryption key: %w", err)
	}
	if len(k) != 16 {
		return nil, fmt.Errorf("the decryption key is %d bytes, not 16 (a key system with DRM?)", len(k))
	}
	c.keys[u] = k
	return k, nil
}

// decrypt undoes AES-128 (CBC, PKCS#7 padding) on a whole segment.
func (c *keyCache) decrypt(ctx context.Context, hc *http.Client, v detect.Variant, sess *session, base int, k *segKey, data []byte) ([]byte, error) {
	key, err := c.get(ctx, hc, v, sess, base, k.URL)
	if err != nil {
		return nil, err
	}
	return decryptAES128(key, k.IV[:], data)
}

func decryptAES128(key, iv, data []byte) ([]byte, error) {
	if len(data) == 0 || len(data)%aes.BlockSize != 0 {
		return nil, fmt.Errorf("encrypted segment of %d bytes is not whole blocks", len(data))
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > aes.BlockSize || pad > len(out) {
		return nil, errors.New("segment did not decrypt (wrong key?)")
	}
	for _, b := range out[len(out)-pad:] {
		if int(b) != pad {
			return nil, errors.New("segment did not decrypt (wrong key?)")
		}
	}
	return out[:len(out)-pad], nil
}
