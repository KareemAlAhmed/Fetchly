package download

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// A session is what the parts of one download share: one set of connections
// (so a video and its audio together keep to the connection setting) and the
// time data last arrived, which tells a refused connection from an expired link.
type session struct {
	gate *connGate

	mu       sync.Mutex
	lastData time.Time
	started  time.Time    // when this run began
	inFlight atomic.Int32 // requests sent and not ended yet (connecting or receiving)

	headHeld bool // a part is being kept first in line (holdHead)
	headTurn int
}

func newSession(conns int) *session {
	return &session{gate: newConnGate(conns), started: time.Now()}
}

type sessionKey struct{}
type turnKey struct{}

// withSession makes the downloads under ctx share s's connections and clock.
func withSession(ctx context.Context, s *session) context.Context {
	return context.WithValue(ctx, sessionKey{}, s)
}

// withTurn sets the place in the queue for connections: a lower turn gets a
// free connection first (the audio goes before the video).
func withTurn(ctx context.Context, turn int) context.Context {
	return context.WithValue(ctx, turnKey{}, turn)
}

// sessionOf is ctx's session, or a new one of conns connections for a download on its own.
func sessionOf(ctx context.Context, conns int) *session {
	if s, ok := ctx.Value(sessionKey{}).(*session); ok {
		return s
	}
	return newSession(conns)
}

func turnOf(ctx context.Context) int {
	t, _ := ctx.Value(turnKey{}).(int)
	return t
}

// StallAfter: a download that received nothing for this long is stalled, and
// a refusal then means the link expired. Tests and tools may shorten it.
var StallAfter = 15 * time.Second

func (s *session) onData() {
	s.mu.Lock()
	s.lastData = time.Now()
	s.mu.Unlock()
}

// limitNotExpiry reports whether a refusal (401, 403, 404, 410) is better read
// as the server turning away one connection too many than as an expired link:
// another request of the download is still under way (connecting or
// receiving), or data arrived within StallAfter. Some servers (YouTube's among
// them) answer a connection over their limit that way. With nothing else under
// way and nothing received for a while, the link expired.
func (s *session) limitNotExpiry() bool {
	if s.inFlight.Load() > 0 {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.lastData.IsZero() && time.Since(s.lastData) < StallAfter
}

// holdHead keeps turn's place at the front of the line before its part has
// started, so the parts after it do not take every connection in the moment
// the first one is still getting ready. releaseHead ends the hold, once:
// when turn's workers are in line, or when its part ended without needing them.
func (s *session) holdHead(turn int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.headHeld {
		return
	}
	s.headHeld, s.headTurn = true, turn
	s.gate.hold(turn)
}

func (s *session) releaseHead(turn int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.headHeld || s.headTurn != turn {
		return
	}
	s.headHeld = false
	s.gate.unhold(turn)
}

// refused reports whether err is the server refusing a request (401, 403,
// 404, 410): an expired link, or a connection over the server's limit.
func refused(err error) bool {
	var se *StatusError
	if !errors.As(err, &se) {
		return false
	}
	switch se.Code {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	}
	return false
}

// leaveLine gives up ctx's place at the front of the line, for a part that
// turns out not to use the shared connections (a server without ranges).
func leaveLine(ctx context.Context) {
	if s, ok := ctx.Value(sessionKey{}).(*session); ok {
		s.releaseHead(turnOf(ctx))
	}
}

// hadData reports whether this download received any data in this run.
func (s *session) hadData() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.lastData.IsZero()
}

// firstRefusals: a download that has received nothing yet takes this many
// refusals in a row on one connection as a limit (the other connections may
// still be getting their answers) before calling the link expired.
const firstRefusals = 3

// stalledFor reports whether the download has received nothing for at least d
// (counting from the first data, or from the start when none came yet).
func (s *session) stalledFor(d time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.lastData
	if last.IsZero() {
		last = s.started
	}
	return time.Since(last) >= d
}

// ---------- one retry policy for every request of a download ----------

// retrier decides, for one part of a download (a range piece, a segment),
// what happens after a failed request. The rules are the same for all:
//
//   - A refusal (401, 403, 404, 410) while the download is still under way is
//     a connection over the server's limit: wait, one connection fewer, ask again.
//     Otherwise the link expired, and the host gets a fresh one.
//   - A busy server (429, 503) is waited for as it asks (up to maxRetryWait),
//     with one connection fewer; server errors and network trouble are asked
//     again with growing pauses.
//   - A part gives up only when it failed maxAttempts times in a row without
//     progress AND the whole download has received nothing for StallAfter: a
//     part that fails while the others still download keeps trying.
//   - Anything else (a bad request, a full disk) ends the download at once.
type retrier struct {
	s                  *session
	failures, refusals int
}

// progressed: the request delivered data, so the count starts over.
func (rt *retrier) progressed() { rt.failures, rt.refusals = 0, 0 }

// next returns how long to wait before asking again, or the error to give up with.
func (rt *retrier) next(err error) (time.Duration, error) {
	if refused(err) {
		if rt.s.limitNotExpiry() && (rt.s.hadData() || rt.refusals < firstRefusals) {
			rt.refusals++
			if rt.refusals == 1 {
				rt.s.gate.shrink() // one connection fewer for the rest of this run
			}
			return backoff(rt.refusals), nil
		}
		return 0, err // the link expired
	}
	retry, hint, busy := retryPlan(err)
	if !retry {
		return 0, err
	}
	rt.failures++
	if rt.failures >= maxAttempts && rt.s.stalledFor(StallAfter) {
		return 0, err
	}
	if busy {
		rt.s.gate.shrink()
	}
	return waitBeforeRetry(rt.failures, hint, err)
}
