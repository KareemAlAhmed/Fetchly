package download

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"mediadetect/detect"
)

// Retry policy for ranged downloads.
//
//   - A server that says it is busy (429, 503) is waited for as long as its
//     Retry-After asks (up to maxRetryWait), and the download drops one
//     parallel connection each time, down to one.
//   - Server errors (500, 502, 504, 408) and network trouble (resets,
//     timeouts, a body cut short) are retried with growing pauses: RetryDelay,
//     2x, 4x... up to maxBackoff, each with some randomness so parallel
//     connections do not all come back at the same moment.
//   - An attempt that got some bytes before failing resets the count: a
//     connection that keeps making progress is never given up on.
//   - Everything else (a dead link, 400, a full disk) fails at once.

var (
	// RetryDelay is the first pause before a retry; it doubles per failure.
	// Tests and tools may shorten it.
	RetryDelay   = time.Second
	maxBackoff   = 30 * time.Second // longest pause of our own choosing
	maxRetryWait = 5 * time.Minute  // longest Retry-After we accept
	maxAttempts  = 6                // failures in a row (without progress) before giving up
)

// diskError is a failure writing the file: retrying the download won't fix it.
type diskError struct{ err error }

func (e *diskError) Error() string { return "writing the file: " + e.err.Error() }
func (e *diskError) Unwrap() error { return e.err }

// retryPlan says whether err is worth another try, how long the server asked
// us to wait (0 = no wish), and whether the server said it was overloaded.
func retryPlan(err error) (retry bool, hint time.Duration, busy bool) {
	if err == nil || LinkExpired(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false, 0, false
	}
	var de *diskError
	if errors.As(err, &de) {
		return false, 0, false
	}
	var se *StatusError
	if errors.As(err, &se) {
		switch se.Code {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			return true, se.RetryAfter, true
		case http.StatusRequestTimeout, http.StatusInternalServerError, http.StatusBadGateway, http.StatusGatewayTimeout:
			return true, se.RetryAfter, false
		}
		return false, 0, false
	}
	// Transport-level: connection reset or refused, timeout, DNS, a body cut short.
	return true, 0, false
}

// backoff is the pause before retry number n (1-based), with ±25% jitter.
func backoff(n int) time.Duration {
	d := RetryDelay
	for i := 1; i < n && d < maxBackoff; i++ {
		d *= 2
	}
	d = min(d, maxBackoff)
	return time.Duration(float64(d) * (0.75 + rand.Float64()/2))
}

// parseRetryAfter reads a Retry-After header: seconds, or an HTTP date.
func parseRetryAfter(h string, now time.Time) time.Duration {
	h = strings.TrimSpace(h)
	if h == "" {
		return 0
	}
	if s, err := strconv.Atoi(h); err == nil {
		return max(time.Duration(s)*time.Second, 0)
	}
	if t, err := http.ParseTime(h); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}

// waitBeforeRetry decides the pause after a failure. It returns an error when
// the server asks for a longer wait than we accept.
func waitBeforeRetry(failures int, hint time.Duration, err error) (time.Duration, error) {
	if hint > maxRetryWait {
		return 0, fmt.Errorf("the server is busy and asked to wait %s; try again later: %w", hint.Round(time.Second), err)
	}
	return max(backoff(failures), hint), nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// ---------- telling the host about waits ----------

type retryNoticeKey struct{}

// RetryNotice is told when a download pauses before retrying: how long, and
// why ("the server is busy", "the connection dropped").
type RetryNotice func(wait time.Duration, reason string)

// WithRetryNotice returns a context whose downloads report their retry pauses to fn.
func WithRetryNotice(ctx context.Context, fn RetryNotice) context.Context {
	return context.WithValue(ctx, retryNoticeKey{}, fn)
}

func notifyRetry(ctx context.Context, wait time.Duration, err error) {
	fn, _ := ctx.Value(retryNoticeKey{}).(RetryNotice)
	if fn == nil {
		return
	}
	_, _, busy := retryPlan(err)
	reason := "the connection dropped"
	var se *StatusError
	switch {
	case busy:
		reason = "the server is busy"
	case refused(err):
		reason = "the server turned away a connection (too many at once)"
	case errors.As(err, &se):
		reason = "the server had a problem (" + se.Status + ")"
	}
	fn(wait, reason)
}

// ---------- parallel connections that back off ----------

// connGate limits how many ranged requests are in flight. It starts at the
// requested number of connections and shrinks when the server says it is
// busy, so the download carries on with fewer instead of being refused.
type connGate struct {
	mu      sync.Mutex
	allowed int
	active  int
	wake    chan struct{}
	waiting map[int]int // waiters by turn (acquireAt)
}

func newConnGate(n int) *connGate {
	return &connGate{allowed: max(n, 1), wake: make(chan struct{}), waiting: map[int]int{}}
}

func (g *connGate) acquire(ctx context.Context) error { return g.acquireAt(ctx, 0) }

// acquireAt takes a connection, giving a free one to the lowest turn waiting.
// Segments wait with their index, so they are fetched in order: the writer,
// which needs them in order, is not left waiting on an early segment while
// later ones hold the connections, and a pause throws away less.
func (g *connGate) acquireAt(ctx context.Context, turn int) error {
	return g.acquireQueued(ctx, turn, nil)
}

// acquireQueued is acquireAt that calls queued (when not nil) once it is in line.
func (g *connGate) acquireQueued(ctx context.Context, turn int, queued func()) error {
	g.mu.Lock()
	g.waiting[turn]++
	g.mu.Unlock()
	if queued != nil {
		queued()
	}
	defer func() {
		g.mu.Lock()
		if g.waiting[turn]--; g.waiting[turn] <= 0 {
			delete(g.waiting, turn)
		}
		g.broadcastLocked() // a later turn may go now
		g.mu.Unlock()
	}()
	for {
		g.mu.Lock()
		if g.active < g.allowed && g.firstLocked() >= turn {
			g.active++
			g.mu.Unlock()
			return nil
		}
		ch := g.wake
		g.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// firstLocked is the lowest turn waiting.
func (g *connGate) firstLocked() int {
	first, found := 0, false
	for t := range g.waiting {
		if !found || t < first {
			first, found = t, true
		}
	}
	return first
}

func (g *connGate) broadcastLocked() {
	close(g.wake)
	g.wake = make(chan struct{})
}

func (g *connGate) release() {
	g.mu.Lock()
	g.active--
	g.broadcastLocked()
	g.mu.Unlock()
}

// shrink drops one connection (never below one).
func (g *connGate) shrink() {
	g.mu.Lock()
	if g.allowed > 1 {
		g.allowed--
	}
	g.mu.Unlock()
}

func (g *connGate) limit() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.allowed
}

// probeRetrying is probe with the same retry policy as the ranged requests.
func probeRetrying(ctx context.Context, hc *http.Client, v detect.Variant) (int64, bool, validator, error) {
	for failures := 1; ; failures++ {
		total, ranges, val, err := probe(ctx, hc, v)
		if err == nil || ctx.Err() != nil {
			return total, ranges, val, err
		}
		retry, hint, _ := retryPlan(err)
		if !retry || failures >= maxAttempts {
			return 0, false, val, err
		}
		wait, werr := waitBeforeRetry(failures, hint, err)
		if werr != nil {
			return 0, false, val, werr
		}
		notifyRetry(ctx, wait, err)
		if err := sleepCtx(ctx, wait); err != nil {
			return 0, false, val, err
		}
	}
}

// hold counts as one waiter of turn: no later turn gets a connection until unhold.
func (g *connGate) hold(turn int) {
	g.mu.Lock()
	g.waiting[turn]++
	g.mu.Unlock()
}

func (g *connGate) unhold(turn int) {
	g.mu.Lock()
	if g.waiting[turn]--; g.waiting[turn] <= 0 {
		delete(g.waiting, turn)
	}
	g.broadcastLocked()
	g.mu.Unlock()
}

// yield is for a holder of one of the connections between two of its
// requests: it keeps the connection unless an earlier turn is waiting, in
// which case it hands the connection over and waits for its own turn again.
// (Giving it back and asking again would let any waiter slip in between.)
func (g *connGate) yield(ctx context.Context, turn int) error {
	g.mu.Lock()
	if len(g.waiting) == 0 || g.firstLocked() >= turn {
		if g.active <= g.allowed { // not over a limit that shrank meanwhile
			g.mu.Unlock()
			return nil
		}
	}
	g.active--
	g.broadcastLocked()
	g.mu.Unlock()
	return g.acquireAt(ctx, turn)
}
