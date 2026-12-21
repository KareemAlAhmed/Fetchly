package download

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strings"

	"mediadetect/dash"
	"mediadetect/detect"
)

// Native DASH download.
//
// The manifest names one Representation (quality) of the stream: either as a
// single file, which is fetched like any other file (ranged, parallel,
// resumable), or as a list of segments. Segments are fetched several at a
// time, each with the usual retries, and appended to the file in order: the
// result is a fragmented MP4 (or WebM) that plays as it is and merges with
// ffmpeg like any other part.
//
// A resumable download records how many segments are on disk; the next
// attempt cuts the file back to that point and carries on from the next one.
// Manifests this cannot handle (live, several periods) report
// dash.ErrUnsupported, and the caller hands the stream to ffmpeg instead.

// maxSegmentBytes guards memory: a segment is held whole before it is written.
const maxSegmentBytes = 512 << 20

// FetchDASH downloads the Representation v names from the manifest at v.URL into dst.
func FetchDASH(ctx context.Context, hc *http.Client, v detect.Variant, dst string, conns int, prog ProgressFunc, resumable bool) error {
	if prog != nil {
		// Show what an earlier attempt saved straight away, not after the manifest's round trip.
		var saved int64
		if resumable {
			if st := loadState(dst); st != nil && !st.Complete {
				saved = st.segSaved()
			}
		}
		prog(saved, 0)
	}
	body, base, err := fetchTextRetrying(ctx, hc, v)
	if err != nil {
		return err
	}
	if looksLikeHTML(body) {
		return ErrWebPage
	}
	m, err := dash.Parse([]byte(body))
	if err != nil {
		return fmt.Errorf("%w: %v", dash.ErrUnsupported, err)
	}
	r, err := pickRep(m, v)
	if err != nil {
		return err
	}
	plan, err := m.Segments(base, r.ID)
	if err != nil {
		return err
	}
	if plan.Single != nil {
		sv := at(v, plan.Single.URL)
		sv.Protocol, sv.Size = "http", 0
		return fetchHTTP(ctx, hc, sv, dst, conns, prog, resumable)
	}
	var segs []segment
	if plan.Init != nil {
		segs = append(segs, segment{URL: plan.Init.URL, Range: plan.Init.Range})
	}
	for _, s := range plan.Media {
		segs = append(segs, segment{URL: s.URL, Range: s.Range})
	}
	var guess int64
	if length, ok := m.Length(); ok && r.Bandwidth > 0 {
		guess = int64(float64(r.Bandwidth) / 8 * length.Seconds())
	}
	return fetchSegments(ctx, hc, v, segs, r.ID, dst, conns, guess, prog, resumable)
}

func looksLikeHTML(body string) bool {
	head := strings.ToLower(strings.TrimSpace(body[:min(len(body), 512)]))
	return strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html")
}

// fetchTextRetrying reads a manifest with the same retry policy as the downloads.
func fetchTextRetrying(ctx context.Context, hc *http.Client, v detect.Variant) (string, *url.URL, error) {
	for failures := 1; ; failures++ {
		body, base, err := fetchText(ctx, hc, v)
		if err == nil || ctx.Err() != nil {
			return body, base, err
		}
		retry, hint, _ := retryPlan(err)
		if !retry || failures >= maxAttempts {
			return "", nil, err
		}
		wait, werr := waitBeforeRetry(failures, hint, err)
		if werr != nil {
			return "", nil, werr
		}
		notifyRetry(ctx, wait, err)
		if err := sleepCtx(ctx, wait); err != nil {
			return "", nil, err
		}
	}
}

// pickRep finds the Representation a variant stands for. The DASH detector
// names it (v.Rep); a variant found by yt-dlp carries yt-dlp's format id, which
// is the Representation id, often behind a prefix ("dash-video=1500000").
// Failing that, the Representation of the same kind, height, codec and
// bitrate is taken, if exactly one fits.
func pickRep(m *dash.MPD, v detect.Variant) (dash.Rep, error) {
	reps := m.Reps()
	byID := func(id string) (dash.Rep, bool) {
		for _, r := range reps {
			if id != "" && r.ID == id {
				return r, true
			}
		}
		return dash.Rep{}, false
	}
	ids := []string{v.Rep, v.ID}
	if _, rest, ok := strings.Cut(v.ID, "-"); ok {
		ids = append(ids, rest)
	}
	for _, id := range ids {
		if r, ok := byID(id); ok {
			return r, nil
		}
	}

	kind := "audio"
	if v.Height > 0 || v.Width > 0 || v.VideoOnly {
		kind = "video"
	}
	var fits []dash.Rep
	for _, r := range reps {
		if r.Kind != kind || (v.Height > 0 && r.Height != v.Height) ||
			(v.Codec != "" && dash.ShortCodec(r.Codecs) != v.Codec) {
			continue
		}
		if v.Bitrate > 0 && r.Bandwidth > 0 && math.Abs(float64(r.Bandwidth-v.Bitrate)) > 0.15*float64(v.Bitrate) {
			continue
		}
		fits = append(fits, r)
	}
	if len(fits) == 1 {
		return fits[0], nil
	}
	if len(fits) > 1 && v.Bitrate > 0 {
		// The closest bitrate, if no other is as close.
		dist := func(r dash.Rep) int { return abs(r.Bandwidth - v.Bitrate) }
		best, tie := fits[0], false
		for _, r := range fits[1:] {
			switch d := dist(r); {
			case d < dist(best):
				best, tie = r, false
			case d == dist(best):
				tie = true
			}
		}
		if !tie {
			return best, nil
		}
	}
	return dash.Rep{}, fmt.Errorf("%w: can't tell which quality in the manifest was chosen (%d match)", dash.ErrUnsupported, len(fits))
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
