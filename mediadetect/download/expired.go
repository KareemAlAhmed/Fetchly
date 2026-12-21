package download

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"mediadetect/detect"
)

// StatusError is an HTTP answer that was not the file.
type StatusError struct {
	Code       int
	Status     string        // "403 Forbidden"
	RetryAfter time.Duration // the server's Retry-After, 0 if none
}

func (e *StatusError) Error() string { return "server returned " + e.Status }

func statusErr(resp *http.Response) error {
	return &StatusError{Code: resp.StatusCode, Status: resp.Status,
		RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After"), time.Now())}
}

// ErrWebPage means the server answered with an HTML page where the file should
// be: typically a login or "link expired" page.
var ErrWebPage = errors.New("the server sent a web page instead of a file (it may need a login, cookies or a referer)")

// ffmpeg reports HTTP failures as text, e.g. "Server returned 403 Forbidden (access denied)".
var ffmpegDenied = regexp.MustCompile(`(?i)server returned (401|403|404|410)\b`)

// LinkExpired reports whether err means the media link itself stopped working
// (signed links that expired, a session that ended), as opposed to a network
// problem. Fetching the page again usually gives a working link.
func LinkExpired(err error) bool {
	if err == nil {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) {
		switch se.Code {
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
			return true
		}
		return false
	}
	if errors.Is(err, ErrWebPage) {
		return true
	}
	return ffmpegDenied.MatchString(err.Error())
}

// MatchParts finds, in a fresh scan of the same page, the variants that stand
// for the parts of an earlier download: same protocol and format (so the
// download's temp files fit), then the same format id, label, size, height and
// codec as far as they are known. It fails when a part has no convincing match,
// rather than continue a file with different content.
func MatchParts(old []detect.Variant, rows []detect.Choice) ([]detect.Variant, error) {
	out := make([]detect.Variant, len(old))
	for i, o := range old {
		best, bestScore := -1, 0
		for k, c := range rows {
			if s := matchScore(o, c.Variant); s > bestScore {
				best, bestScore = k, s
			}
		}
		if best < 0 || bestScore < minMatch {
			what := o.Label
			if what == "" {
				what = "this file"
			}
			return nil, fmt.Errorf("the page no longer offers %s", what)
		}
		out[i] = rows[best].Variant
	}
	return out, nil
}

const minMatch = 4

func matchScore(o, n detect.Variant) int {
	if tmpExt(o) != tmpExt(n) || !strings.EqualFold(o.Protocol, n.Protocol) {
		return 0
	}
	if o.Size > 0 && n.Size > 0 && o.Size != n.Size {
		return 0 // a different file; resuming would mix the two
	}
	if o.ID != "" && n.ID != "" && o.ID != n.ID {
		return 0
	}
	if o.Rep != n.Rep {
		return 0 // another quality in the same DASH manifest
	}
	s := 1
	if o.URL == n.URL {
		s += 8
	}
	if o.ID != "" && o.ID == n.ID {
		s += 8
	}
	if o.Rep != "" {
		s += 8 // the same Representation (checked above)
	}
	if o.Size > 0 && o.Size == n.Size {
		s += 4
	}
	if o.Label != "" && o.Label == n.Label {
		s += 3
	}
	if o.Height > 0 && o.Height == n.Height {
		s += 2
	}
	if o.Codec != "" && o.Codec == n.Codec {
		s++
	}
	if sameFile(o.URL, n.URL) {
		s += 3
	}
	return s
}

// sameFile compares two links without their query strings, where signatures
// and expiry times usually live.
func sameFile(a, b string) bool {
	strip := func(u string) string {
		if i := strings.IndexAny(u, "?#"); i >= 0 {
			return u[:i]
		}
		return u
	}
	return a != "" && strip(a) == strip(b)
}

// Stalled reports whether err means the server stopped serving the link: no answer, a timeout,
// a dropped connection or a server error (5xx, 429), after the retries gave up. Signed links
// (YouTube's above all) do this when the server behind them gives up on the client: like IDM's
// "refresh the download address", a fresh link from the page, often from another server,
// carries on from the bytes already on disk, where restarting with another tool would not.
// A cancel, a disk error or a failed merge is not a stall.
func Stalled(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) && !isNetErr(err) {
		return false
	}
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code == http.StatusTooManyRequests || se.Code >= 500
	}
	return isNetErr(err) || errors.Is(err, io.ErrUnexpectedEOF)
}

func isNetErr(err error) bool {
	var ue *url.Error
	var ne net.Error
	return errors.As(err, &ue) || errors.As(err, &ne)
}

// NeedsFreshLink reports whether a fresh link from the page may get a failed download going
// again: the link expired, or the server behind it stopped serving it.
func NeedsFreshLink(err error) bool { return LinkExpired(err) || Stalled(err) }
