package download

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mediadetect/detect"
)

// ---------- dynamic segmentation (the way IDM downloads) ----------
//
// Each connection owns a piece of the file: the bytes from where it is now to
// the end of its piece. A connection that finishes does not wait: it takes
// over part of the piece that would take longest to finish, half of it when
// both go at the same speed, and nearly all of it when the owner crawls. So a
// connection stuck on a slow server keeps losing its bytes to the fast ones,
// and the last bytes of the file are always shared, never left to the slowest
// connection alone. Within its piece a connection asks for at most ChunkSize
// bytes per request (some servers, YouTube's among them, slow down long requests).

var (
	minSteal int64 = 128 << 10 // a piece is split only if the new part has at least this much
	minKeep  int64 = 16 << 10  // the owner keeps at least this much, and about a second of its own speed

	idleRecheck = 300 * time.Millisecond // how often a connection with nothing to do looks for work again
)

// piece is one connection's share: bytes start..cur-1 are on disk, cur..end
// are still to fetch. end shrinks when another connection takes the tail.
type piece struct {
	start, cur, end int64
	rate            float64 // the owner's recent speed in bytes/s; 0 = not measured yet

	since                time.Time               // when a connection took it
	raced                bool                    // a second copy of its last bytes was started (tail racing)
	stopOwner, stopRacer context.CancelCauseFunc // the requests writing it now (nil = none)
}

func (p *piece) left() int64 { return p.end - p.cur + 1 }

// errPieceDone stops a request whose piece the other copy finished.
var errPieceDone = errors.New("piece finished by the other copy")

// finish stops the piece's requests once it is whole (with r.mu held).
func (p *piece) finish() {
	for _, stop := range []context.CancelCauseFunc{p.stopOwner, p.stopRacer} {
		if stop != nil {
			stop(errPieceDone)
		}
	}
}

// ---------- tail racing ----------
//
// At the end of a download the last bytes of each piece belong to one
// connection, too few to split. When one of them crawls (a slow server, a
// stalled connection) while the other connections have nothing left to do,
// an idle connection fetches the same bytes from where that piece is now, as
// XDM's tail racer does. Both write into the piece; whichever is ahead moves it
// on, and when it is whole the other is stopped.

var (
	raceTails     = true
	raceTailAfter = 2 * time.Second // race a piece expected to take longer than this (and running that long)
	maxRaceBytes  = int64(4 << 20)  // larger leftovers are split instead
)

// raceable picks the piece most worth a second copy of its last bytes: running
// at least raceTailAfter, with at most maxRaceBytes left, expected to need
// more than raceTailAfter more, and not raced yet. It marks it raced and
// returns it with the bytes to fetch; nil when none is worth it.
func (r *ranger) raceable() (*piece, int64, int64) {
	if !raceTails {
		return nil, 0, 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *piece
	worst := 0.0
	for _, p := range r.pieces {
		left := p.left()
		if left <= 0 || p.raced || left > maxRaceBytes || p.since.IsZero() || time.Since(p.since) < raceTailAfter {
			continue
		}
		eta := 1e9 // nothing measured after running a while: stalled
		if p.rate > 0 {
			eta = float64(left) / p.rate
		}
		if eta > raceTailAfter.Seconds() && eta > worst {
			best, worst = p, eta
		}
	}
	if best == nil {
		return nil, 0, 0
	}
	best.raced = true
	return best, best.cur, best.end
}

// race fetches bytes a..b of piece p a second time, holding the caller's
// connection. Its failures are its own: the owner carries on either way.
func (r *ranger) race(ctx context.Context, hc *http.Client, v detect.Variant, p *piece, a, b int64, report func(int64)) {
	if traceSlow {
		fmt.Fprintf(os.Stderr, "[race] bytes %d-%d (%d KB) crawl: fetching them a second time\n", a, b, (b-a+1)>>10)
	}
	_, err := r.fetchOnce(ctx, hc, v, p, a, b, report, false, true)
	r.mu.Lock()
	p.stopRacer = nil
	won := p.cur > p.end
	r.mu.Unlock()
	if traceSlow {
		if ue := (*url.Error)(nil); errors.As(err, &ue) {
			err = ue.Err // without the (signed) URL
		}
		fmt.Fprintf(os.Stderr, "[race] bytes %d-%d: done (whole: %v, racer's error: %v)\n", a, b, won, err)
	}
}

// ranger hands out pieces and writes what the connections fetch.
type ranger struct {
	mu     sync.Mutex
	f      *os.File
	have   [][2]int64 // ranges already on disk when this attempt began
	todo   []*piece   // pieces nobody has started yet (the gaps an earlier attempt left)
	pieces []*piece   // every piece started, finished ones too: the record is built from them

	s       *session // the connections (shared with the download's other part) and its data clock
	reqSize int64    // the most bytes one request asks for
}

// next gives a connection its next piece: a gap nobody has started, or part
// of the piece that would take longest to finish. own is the asking
// connection's last measured speed (0 = not known yet): a slow connection
// gets a small share, or none, so it does not slow down a fast one's bytes.
// nil: nothing worth taking.
func (r *ranger) next(own float64) *piece {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.todo) > 0 {
		p := r.todo[0]
		r.todo = r.todo[1:]
		p.since = time.Now()
		r.pieces = append(r.pieces, p)
		return p
	}
	// The average speed of the connections measured so far: what the
	// connection asking for work can expect.
	var sum float64
	var n int
	for _, p := range r.pieces {
		if p.rate > 0 { // finished pieces too: they show what a connection can do
			sum += p.rate
			n++
		}
	}
	avg := 0.0
	if n > 0 {
		avg = sum / float64(n)
	}
	var victim *piece
	worst := -1.0
	for _, p := range r.pieces {
		if p.left() <= 0 {
			continue
		}
		rate := p.rate
		if rate <= 0 {
			rate = avg
		}
		if rate <= 0 {
			rate = 1 // nothing measured yet: judge by size alone
		}
		if t := float64(p.left()) / rate; t > worst {
			victim, worst = p, t
		}
	}
	if victim == nil {
		return nil
	}
	// Split so that both parts finish at about the same time, at the speeds
	// each connection has shown (the average where one is not known yet).
	rem := victim.left()
	vr, tr := victim.rate, own
	if vr <= 0 {
		vr = avg
	}
	if tr <= 0 {
		tr = avg
	}
	keep := rem / 2
	if vr > 0 && tr > 0 {
		keep = int64(float64(rem) * vr / (vr + tr))
	}
	keep = max(keep, minKeep, int64(vr)) // what it will get in the next second or so
	if rem-keep < minSteal {
		return nil
	}
	if traceSlow {
		fmt.Fprintf(os.Stderr, "[steal] own=%.0f victim=%d-%d rate=%.0f avg=%.0f keep=%d\n", own, victim.cur, victim.end, victim.rate, avg, keep)
	}
	mid := victim.cur + keep
	np := &piece{start: mid, cur: mid, end: victim.end, since: time.Now()}
	victim.end = mid - 1
	r.pieces = append(r.pieces, np)
	return np
}

// setRate records a piece's latest measured speed.
func (r *ranger) setRate(p *piece, rate float64) {
	r.mu.Lock()
	p.rate = rate
	r.mu.Unlock()
}

// onDisk lists the ranges on disk, merged: the earlier attempt's and this one's.
func (r *ranger) onDisk() [][2]int64 {
	r.mu.Lock()
	rs := append([][2]int64(nil), r.have...)
	for _, p := range r.pieces {
		if p.cur > p.start {
			rs = append(rs, [2]int64{p.start, p.cur})
		}
	}
	r.mu.Unlock()
	return mergeRanges(rs)
}

// done reports whether every piece is fetched.
func (r *ranger) done() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.todo) > 0 {
		return false
	}
	for _, p := range r.pieces {
		if p.left() > 0 {
			return false
		}
	}
	return true
}

// fetchRanges downloads the bytes of f (total long) that are not in have,
// over conns connections. save (may be nil) is given the ranges on disk now
// and then, after f was synced, so it never records bytes not stored yet.
func fetchRanges(ctx context.Context, hc *http.Client, v detect.Variant, f *os.File, total int64, have [][2]int64,
	conns int, report func(int64), save func([][2]int64)) error {
	conns = max(conns, 1)
	hc = rangeClient(hc, conns)
	s := sessionOf(ctx, conns) // shared with the download's other part, if any
	turn := turnOf(ctx)
	reqSize := ChunkSize
	if v.ChunkSize > 0 {
		reqSize = max(v.ChunkSize, 64<<10) // the site's own limit (yt-dlp knows it)
	}
	r := &ranger{f: f, have: have, s: s, reqSize: reqSize}
	at := int64(0)
	for _, h := range have {
		if h[0] > at {
			r.todo = append(r.todo, &piece{start: at, cur: at, end: h[0] - 1})
		}
		at = max(at, h[1])
	}
	if at < total {
		r.todo = append(r.todo, &piece{start: at, cur: at, end: total - 1})
	}

	parent := ctx
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg       sync.WaitGroup
		once     sync.Once
		firstErr error
	)
	fail := func(e error) { once.Do(func() { firstErr = e; cancel() }) }

	saveNow := func() {
		if save == nil {
			return
		}
		rs := r.onDisk()
		if f.Sync() == nil {
			save(rs)
		}
	}
	saverDone := make(chan struct{})
	if save != nil {
		saveNow() // the record exists from the start, so even a crash in the first seconds leaves a resumable file
		go func() {
			defer close(saverDone)
			t := time.NewTicker(stateSaveEvery)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					saveNow()
				case <-ctx.Done():
					return
				}
			}
		}()
	} else {
		close(saverDone)
	}

	if traceSlow {
		go func() { // each running piece's speed now and then, in KB/s
			t := time.NewTicker(5 * time.Second)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					r.mu.Lock()
					var b strings.Builder
					for _, p := range r.pieces {
						if p.cur <= p.end {
							fmt.Fprintf(&b, " %d@%dMB", int(p.rate/1024), p.cur>>20)
						}
					}
					r.mu.Unlock()
					fmt.Fprintf(os.Stderr, "\n[rates]%s\n", b.String())
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	var lined sync.WaitGroup // the workers that have lined up for a connection
	lined.Add(conns)
	for w := 0; w < conns; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			own := 0.0 // this connection's speed on its last piece
			var once sync.Once
			inLine := func() { once.Do(lined.Done) }
			defer inLine() // a worker that ends before queueing counts as in line
			held := false  // this worker holds one of the session's connections
			defer func() {
				if held {
					s.gate.release()
				}
			}()
			for {
				if r.done() {
					return
				}
				// A connection first, then the work: bytes are only taken over by a
				// connection that can start on them at once. One already held is kept
				// from piece to piece, unless an earlier part is waiting for it.
				if held {
					if s.gate.yield(ctx, turn) != nil {
						held = false
						return
					}
				} else {
					if s.gate.acquireQueued(ctx, turn, inLine) != nil {
						return
					}
					held = true
				}
				p := r.next(own)
				if p == nil {
					// Nothing to split: a crawling last stretch may be worth a second copy.
					if rp, a, b := r.raceable(); rp != nil {
						r.race(ctx, hc, v, rp, a, b, report)
						continue
					}
					// Nothing worth taking now. The pieces still running may turn out
					// slow once their speed is measured: look again in a moment.
					s.gate.release()
					held = false
					if r.done() {
						return
					}
					if sleepCtx(ctx, idleRecheck) != nil {
						return
					}
					continue
				}
				if err := r.fetchPiece(ctx, hc, v, p, report, turn, &held); err != nil {
					fail(err)
					return
				}
				r.mu.Lock()
				own = p.rate
				r.mu.Unlock()
			}
		}()
	}
	lined.Wait()
	s.releaseHead(turn) // in line: the part after this one may ask for connections now
	wg.Wait()
	cancel() // stops the saver
	<-saverDone

	if firstErr == nil && !r.done() {
		firstErr = parent.Err() // the caller cancelled
		if firstErr == nil {
			firstErr = errors.New("download stopped with bytes missing")
		}
	}
	if firstErr != nil {
		saveNow() // keep every byte that did arrive
		return firstErr
	}
	return nil
}

// fetchPiece downloads a piece until it is done (or its tail was all taken by
// other connections), retrying as retry.go describes. It is called holding one
// of the session's connections (*held) and keeps it from request to request,
// handing it over only to an earlier part waiting (the audio before the video),
// and giving it back while it waits to retry.
//
// A refusal (401, 403, 404, 410) while the download is still receiving data
// is the server turning away one connection too many: this one waits, the
// download goes on with one connection fewer, and it asks again. Only once the
// whole download has received nothing for StallAfter is it an expired link.
func (r *ranger) fetchPiece(ctx context.Context, hc *http.Client, v detect.Variant, p *piece, report func(int64), turn int, held *bool) error {
	gate := r.s.gate
	letGo := func() {
		if *held {
			gate.release()
			*held = false
		}
	}
	rt := &retrier{s: r.s}
	rescues := 0
	first := true
	for {
		r.mu.Lock()
		a, e := p.cur, p.end
		r.mu.Unlock()
		if a > e {
			return nil
		}
		b := min(e, a+r.reqSize-1)
		switch {
		case !*held:
			if err := gate.acquireAt(ctx, turn); err != nil {
				return err
			}
			*held = true
		case !first:
			if err := gate.yield(ctx, turn); err != nil {
				*held = false
				return err
			}
		}
		first = false
		judge := rescues < maxRescues // asked again often enough: let this request finish at its pace
		n, err := r.fetchOnce(ctx, hc, v, p, a, b, report, judge, false)
		if n > 0 {
			rt.progressed()
		}
		if err == nil {
			rescues = 0
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		r.mu.Lock()
		whole := p.cur > p.end // the racer finished it (and stopped this request)
		r.mu.Unlock()
		if whole {
			return nil
		}
		if errors.Is(err, errSlowRequest) {
			rescues++
			if traceSlow {
				fmt.Fprintf(os.Stderr, "[slow] bytes %d-%d: stopped a slow request after %d bytes; asking again (%d)\n", a, b, n, rescues)
			}
			continue // at once: the point is to reach a faster server
		}
		wait, gerr := rt.next(err)
		if gerr != nil {
			if gerr == err {
				return fmt.Errorf("bytes %d-%d: %w", a, b, err)
			}
			return gerr
		}
		if traceSlow {
			fmt.Fprintf(os.Stderr, "[retry] bytes %d-%d: %v; asking again in %v\n", a, b, err, wait.Round(time.Millisecond))
		}
		notifyRetry(ctx, wait, err)
		letGo() // the others may use the connection meanwhile
		if err := sleepCtx(ctx, wait); err != nil {
			return err
		}
	}
}

// fetchOnce makes one request for bytes a..b of piece p and writes what
// arrives, stopping early where p's end moved to (another connection took the
// rest). It returns the bytes it wrote; nil error once it reached its end.
//
// A racer (racer = true) is a second copy of the piece's last bytes: it
// writes the same way but leaves the piece's speed to the owner's requests.
func (r *ranger) fetchOnce(ctx context.Context, hc *http.Client, v detect.Variant, p *piece, a, b int64, report func(int64), judge, racer bool) (int64, error) {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r.mu.Lock()
	if p.cur > p.end {
		r.mu.Unlock()
		return 0, nil
	}
	if racer {
		p.stopRacer = cancel
	} else {
		p.stopOwner = cancel
	}
	r.mu.Unlock()
	req, err := newReq(ctx, v, fmt.Sprintf("bytes=%d-%d", a, b))
	if err != nil {
		return 0, err
	}
	begun := time.Now()
	var got atomic.Int64
	stop := make(chan struct{})
	defer close(stop)
	var floor func() float64
	if judge {
		floor = func() float64 { return r.slowFloor(p) }
	}
	r.s.inFlight.Add(1) // sent and not ended: a refusal elsewhere meanwhile is a limit, not an expiry
	defer r.s.inFlight.Add(-1)
	onRate := func(rate float64) { r.setRate(p, rate) }
	if racer {
		onRate = func(float64) {} // the piece's speed is its owner's
	}
	go watchRequest(floor, &got, onRate, cancel, stop)

	resp, err := hc.Do(req)
	if err != nil {
		return 0, stoppedErr(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent {
		return 0, statusErr(resp)
	}
	// off is where in the file the next byte of this response goes. It is
	// p.cur at first; when a racer copy of the piece is ahead (p.cur > off),
	// the bytes it already wrote are skipped, and whichever copy is ahead
	// moves the piece on.
	off := a
	var written int64
	buf := make([]byte, 64<<10)
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			r.mu.Lock()
			pos, lim := p.cur, min(b, p.end)
			if pos > lim {
				r.mu.Unlock()
				return written, nil // the rest of this range was taken by another connection
			}
			if off > pos { // cannot happen: nobody moves a piece back
				r.mu.Unlock()
				return written, fmt.Errorf("bytes %d-%d: lost track of the position", a, b)
			}
			end := min(off+int64(k)-1, lim) // the last byte of this read to keep
			var k2 int64
			if end >= pos {
				k2 = end - pos + 1
				if _, werr := r.f.WriteAt(buf[pos-off:pos-off+k2], pos); werr != nil {
					r.mu.Unlock()
					return written, &diskError{werr}
				}
				p.cur += k2
				if p.cur > p.end {
					p.finish() // whole: the other copy, if racing, stops
				}
			}
			off += int64(k)
			r.mu.Unlock()
			written += k2
			got.Store(written)
			r.s.onData()
			if k2 > 0 {
				report(k2)
			}
			if off > lim {
				break // reached the end (which may have moved closer)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return written, stoppedErr(ctx, rerr)
		}
	}
	if written >= 64<<10 && !racer {
		// A request too quick for the watchdog to measure still shows this connection's speed.
		rate := float64(written) / time.Since(begun).Seconds()
		r.setRate(p, rate)
	}
	r.mu.Lock()
	reached := p.cur > min(b, p.end)
	r.mu.Unlock()
	if !reached {
		return written, io.ErrUnexpectedEOF
	}
	return written, nil
}

// ---------- slow requests ----------

// A server can answer one request far slower than the rest. YouTube's nearby
// cache, for one, sends a range it does not have yet to a distant server that
// may crawl at a few KB/s, while asking again a moment later is answered by
// the cache at full speed. The other connections take most of a slow piece
// over (above); a request that falls far behind what this download has shown
// it can do is also stopped (keeping what it got) and asked again, a few times.

var (
	slowAfter   = 6 * time.Second // how long a request runs before it can be judged
	slowWindow  = 6 * time.Second // the stretch of time its speed is judged over
	slowShare   = 0.25            // "slow": below this share of the best request speed seen
	slowMinBest = 64.0 * 1024     // below this best speed nothing counts as slow (a slow link, not a slow server)
	maxRescues  = 5               // asked again at most this often in a row
)

// traceSlow prints each slow request stopped (MEDIADETECT_TRACE_SLOW=1), for checking this against real servers.
var traceSlow = os.Getenv("MEDIADETECT_TRACE_SLOW") != ""

// errSlowRequest: the request was stopped for being far slower than the others.
var errSlowRequest = errors.New("request much slower than the others; asking again")

// slowFloor is the speed below which piece p's request counts as slow; 0 = none
// does. A request is judged against the other connections' speeds right now,
// never against an earlier best: when several connections share one line, each
// gets a part of it, and that is no reason to stop any. And when all of them
// are slow (a slow link), there is nothing faster to hope for.
func (r *ranger) slowFloor(p *piece) float64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	sum, n := 0.0, 0
	for _, q := range r.pieces {
		if q != p && q.cur <= q.end && q.rate > 0 { // running, measured, not this one
			sum += q.rate
			n++
		}
	}
	if n == 0 {
		return 0
	}
	if avg := sum / float64(n); avg >= slowMinBest {
		return avg * slowShare
	}
	return 0
}

// watchRequest follows one request until stop is closed. It reports the
// request's recent speed to onRate, and, when floor is not nil, stops the
// request (cancel with errSlowRequest) once it has run slowAfter and delivered
// less than floor() per second over the last slowWindow.
func watchRequest(floor func() float64, got *atomic.Int64, onRate func(float64), cancel context.CancelCauseFunc, stop <-chan struct{}) {
	const every = 250 * time.Millisecond
	start := time.Now()
	type mark struct {
		t time.Time
		n int64
	}
	var hist []mark
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case now := <-t.C:
			n := got.Load()
			age := now.Sub(start)
			hist = append(hist, mark{now, n})
			for len(hist) > 1 && now.Sub(hist[1].t) >= slowWindow {
				hist = hist[1:]
			}
			span := now.Sub(hist[0].t)
			if span < time.Second {
				continue // too little history to tell a speed
			}
			rate := float64(n-hist[0].n) / span.Seconds()
			onRate(rate)
			if floor == nil || age < slowAfter || span < slowWindow-every {
				continue
			}
			if f := floor(); f > 0 && rate < f {
				cancel(errSlowRequest)
				return
			}
		}
	}
}

// stoppedErr is errSlowRequest when the watchdog stopped the request, else err.
func stoppedErr(ctx context.Context, err error) error {
	if errors.Is(context.Cause(ctx), errSlowRequest) {
		return errSlowRequest
	}
	return err
}

// ---------- the record of ranges on disk ----------

// mergeRanges sorts ranges ([from, to), to exclusive) and joins those that
// touch or overlap; empty ones are dropped.
func mergeRanges(rs [][2]int64) [][2]int64 {
	var in [][2]int64
	for _, x := range rs {
		if x[1] > x[0] {
			in = append(in, x)
		}
	}
	sort.Slice(in, func(i, j int) bool { return in[i][0] < in[j][0] })
	var out [][2]int64
	for _, x := range in {
		if n := len(out); n > 0 && x[0] <= out[n-1][1] {
			out[n-1][1] = max(out[n-1][1], x[1])
			continue
		}
		out = append(out, x)
	}
	return out
}

// sumRanges is the bytes ranges cover (merged ranges, so nothing twice).
func sumRanges(rs [][2]int64) int64 {
	var n int64
	for _, x := range rs {
		n += x[1] - x[0]
	}
	return n
}
