package download

import (
	"context"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// SpeedLimit caps how fast all downloads together read from the network, in
// bytes per second (0 = no limit). It is applied on the connections that
// DefaultHTTPClient dials, so every connection of every download shares it,
// and yt-dlp downloads get it as --limit-rate when they start. Scans are not
// limited. ffmpeg-fetched streams (rare: HLS/DASH the native fetcher refuses)
// are not limited either.
var SpeedLimit = &limiter{}

// MinSpeedLimit is the lowest limit accepted: below it a download's connections
// would each wait so long for their share that they would look stalled.
const MinSpeedLimit = 8 << 10

type limiter struct {
	rate atomic.Int64 // bytes per second; 0 = no limit
	gen  atomic.Int64 // bumped on every change, so waits booked at the old rate end

	mu   sync.Mutex
	next time.Time // when the bytes booked so far are paid for
}

// Set changes the limit; 0 turns it off. Waits booked at the old rate end at once.
func (l *limiter) Set(bps int64) {
	l.mu.Lock()
	l.rate.Store(max(bps, 0))
	l.next = time.Time{}
	l.gen.Add(1)
	l.mu.Unlock()
}

// Get returns the limit in bytes per second, 0 when there is none.
func (l *limiter) Get() int64 { return l.rate.Load() }

// chunk is how many bytes one read may take at rate: about a tenth of a
// second's worth, so the connections take turns often and evenly.
func chunk(rate int64) int {
	return int(min(max(rate/10, 1<<10), 64<<10))
}

// burst is how much unused time may be saved up and spent at once.
const burst = 200 * time.Millisecond

// book records n bytes read at rate and returns how long the reader must wait
// before reading more. Readers are paid for in the order they book, which shares
// the limit fairly between the connections.
func (l *limiter) book(n int, rate int64) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if l.next.Before(now.Add(-burst)) {
		l.next = now.Add(-burst)
	}
	l.next = l.next.Add(time.Duration(float64(n) / float64(rate) * float64(time.Second)))
	return l.next.Sub(now)
}

// wait books n bytes and sleeps until they are paid for. It returns early when
// the limit changes or done reports true (the connection was closed).
func (l *limiter) wait(n int, rate int64, done func() bool) {
	gen := l.gen.Load()
	d := l.book(n, rate)
	for d > 0 {
		s := min(d, 100*time.Millisecond)
		time.Sleep(s)
		d -= s
		if l.gen.Load() != gen || done() {
			return
		}
	}
}

// limitedConn is a connection whose reads go through SpeedLimit.
type limitedConn struct {
	net.Conn
	closed atomic.Bool
}

func (c *limitedConn) Read(p []byte) (int, error) {
	rate := SpeedLimit.Get()
	if rate == 0 {
		return c.Conn.Read(p)
	}
	if k := chunk(rate); len(p) > k {
		p = p[:k]
	}
	n, err := c.Conn.Read(p)
	if n > 0 {
		SpeedLimit.wait(n, rate, c.closed.Load)
	}
	return n, err
}

func (c *limitedConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

type dialFunc = func(ctx context.Context, network, addr string) (net.Conn, error)

// limitedDial wraps dial so its connections obey SpeedLimit.
func limitedDial(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &limitedConn{Conn: c}, nil
	}
}
