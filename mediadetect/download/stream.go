package download

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mediadetect/dash"
	"mediadetect/detect"
)

// Progress for HLS and DASH streams.
//
// ffmpeg reports how many bytes it has written and how much of the media's
// time that covers. The stream's length comes from its playlist (the sum of
// the HLS segment durations, or the DASH presentation duration), so the
// total size can be estimated as bytes × length ÷ time done. That estimate
// settles quickly for constant-bitrate streams and is only shown once a few
// seconds of media have arrived; until then, and for live streams, the total
// is reported as unknown.

const maxPlaylist = 8 << 20

// streamDuration reads the length of a stream from its playlist or manifest.
// ok is false for live streams and anything it cannot read.
func streamDuration(ctx context.Context, hc *http.Client, v detect.Variant) (time.Duration, bool) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	body, base, err := fetchText(ctx, hc, v)
	if err != nil {
		return 0, false
	}
	if v.Protocol == "dash" || strings.Contains(body, "<MPD") {
		return dashDuration(body)
	}
	d, final, next := hlsDuration(body)
	if next != "" {
		// A master playlist: every rendition has the same length, so read the first.
		u, err := base.Parse(next)
		if err != nil {
			return 0, false
		}
		sub := at(v, u.String())
		if body, _, err = fetchText(ctx, hc, sub); err != nil {
			return 0, false
		}
		d, final, _ = hlsDuration(body)
	}
	return d, final && d > 0
}

func fetchText(ctx context.Context, hc *http.Client, v detect.Variant) (string, *url.URL, error) {
	req, err := newReq(ctx, v, "")
	if err != nil {
		return "", nil, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, statusErr(resp)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylist))
	if err != nil {
		return "", nil, err
	}
	return string(b), resp.Request.URL, nil
}

// hlsDuration sums the #EXTINF durations of a media playlist. final is true
// when the playlist is complete (#EXT-X-ENDLIST, or a VOD playlist type); a
// live playlist keeps growing, so its length means nothing. For a master
// playlist it returns the first rendition's URI in next instead.
func hlsDuration(body string) (d time.Duration, final bool, next string) {
	var secs float64
	expectURI := false
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXTINF:"):
			f := strings.TrimPrefix(line, "#EXTINF:")
			if i := strings.IndexByte(f, ','); i >= 0 {
				f = f[:i]
			}
			if s, err := strconv.ParseFloat(strings.TrimSpace(f), 64); err == nil && s > 0 {
				secs += s
			}
		case line == "#EXT-X-ENDLIST", line == "#EXT-X-PLAYLIST-TYPE:VOD":
			final = true
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF"):
			expectURI = true
		case expectURI && line != "" && !strings.HasPrefix(line, "#"):
			if next == "" {
				next = line
			}
			expectURI = false
		}
	}
	return time.Duration(secs * float64(time.Second)), final, next
}

var (
	mpdDuration = regexp.MustCompile(`mediaPresentationDuration="([^"]+)"`)
	mpdDynamic  = regexp.MustCompile(`type="dynamic"`)
)

// dashDuration reads mediaPresentationDuration ("PT1H2M3.5S") from an MPD.
func dashDuration(mpd string) (time.Duration, bool) {
	if mpdDynamic.MatchString(mpd) {
		return 0, false // live
	}
	m := mpdDuration.FindStringSubmatch(mpd)
	if m == nil {
		return 0, false
	}
	return parseISODuration(m[1])
}

func parseISODuration(s string) (time.Duration, bool) { return dash.ParseDuration(s) }

// streamReporter turns ffmpeg's -progress output into ProgressFunc calls.
type streamReporter struct {
	length  time.Duration // 0 = unknown
	prog    ProgressFunc
	size    int64
	at      time.Duration
	est     int64 // estimated total, 0 = none yet
	estSize int64 // the size est was last computed at
}

// minEstimate is how much of the stream must be in before a total is
// estimated from it: the first seconds are too noisy (headers, a key frame).
func (r *streamReporter) minEstimate() time.Duration {
	return min(max(r.length/100, 3*time.Second), 30*time.Second, r.length)
}

// line handles one "key=value" line of ffmpeg's progress output.
func (r *streamReporter) line(l string) {
	k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
	if !ok {
		return
	}
	switch k {
	case "total_size":
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			r.size = n
		}
	case "out_time_us", "out_time_ms": // both are microseconds (ffmpeg's naming quirk)
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			r.at = time.Duration(n) * time.Microsecond
		}
	case "progress": // ends a block
		r.report()
	}
}

// minEstimateBytes: output smaller than this is mostly container headers.
const minEstimateBytes = 64 << 10

func (r *streamReporter) report() {
	if r.prog == nil {
		return
	}
	// ffmpeg's muxers buffer: the written size moves in steps while the media
	// time moves on smoothly. Size and time only line up when the size has just
	// changed, so the estimate is recomputed then and kept in between.
	if r.size != r.estSize {
		r.estSize = r.size
		if r.length > 0 && r.at >= r.minEstimate() && r.size >= minEstimateBytes {
			r.est = int64(float64(r.size) * float64(r.length) / float64(r.at))
		}
	}
	var total int64
	if r.est > 0 {
		total = max(r.est, r.size)
	}
	r.prog(r.size, total)
}

// read consumes ffmpeg's progress output until it ends.
func (r *streamReporter) read(rd io.Reader) {
	sc := bufio.NewScanner(rd)
	for sc.Scan() {
		r.line(sc.Text())
	}
}
