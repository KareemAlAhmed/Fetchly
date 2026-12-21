package download

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"
)

// Bar renders a one-line progress display. Safe for concurrent Update calls.
type Bar struct {
	mu          sync.Mutex
	w           io.Writer
	label       string
	start, last time.Time
	done, total int64
}

func NewBar(w io.Writer) *Bar { return &Bar{w: w} }

func (b *Bar) Start(label string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.label, b.start, b.last, b.done, b.total = label, time.Now(), time.Time{}, 0, 0
}

func (b *Bar) Update(done, total int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.done, b.total = max(done, 0), total
	if time.Since(b.last) < 150*time.Millisecond {
		return
	}
	b.render()
}

func (b *Bar) Finish() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.render()
	fmt.Fprintln(b.w)
}

func (b *Bar) render() {
	b.last = time.Now()
	secs := max(time.Since(b.start).Seconds(), 0.001)
	speed := Human(int64(float64(b.done)/secs)) + "/s"
	if b.total > 0 {
		pct := min(int(b.done*100/b.total), 100)
		const width = 24
		fill := pct * width / 100
		fmt.Fprintf(b.w, "\r  %-6s [%s%s] %3d%%  %s / %s  %s   ",
			b.label, strings.Repeat("#", fill), strings.Repeat("-", width-fill), pct, Human(b.done), Human(b.total), speed)
		return
	}
	fmt.Fprintf(b.w, "\r  %-6s %s  %s   ", b.label, Human(b.done), speed)
}

// Human formats a byte count; "-" when unknown.
func Human(n int64) string {
	if n <= 0 {
		return "-"
	}
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGT"[exp])
}
