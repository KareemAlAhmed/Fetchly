package server

import (
	"context"
	"fmt"
	"time"

	"mediadetect/detect"
	"mediadetect/download"
)

// Signed media links (CDNs, yt-dlp sites) stop working after a while, so a
// download that is paused, queued or simply long can find its link dead. When
// that happens the page is scanned again, the same file is picked out of the
// fresh result (download.MatchParts) and the download continues from its temp
// files with the new link.

const maxRefreshes = 3 // per run; a link that dies again at once is not worth chasing

const refreshNote = "the link stopped working; continued with a fresh one from the page"

// runWithRefresh runs the download, refreshing expired links. expired reports
// that the final error is a dead link (the job fails with "link_expired").
func (s *Server) runWithRefresh(ctx context.Context, j *job, opts download.Options, req *download.Request) (path string, expired bool, err error) {
	for refreshes := 0; ; refreshes++ {
		// The last run may fall back to yt-dlp when the link stalls again.
		opts.RefreshLinks = opts.PageURL != "" && refreshes < maxRefreshes
		path, err = download.Run(ctx, opts, *req)
		if err == nil || ctx.Err() != nil || !download.NeedsFreshLink(err) {
			return path, false, err
		}
		expired := download.LinkExpired(err)
		if opts.PageURL == "" || refreshes == maxRefreshes {
			if !expired {
				return path, false, err
			}
			return path, true, fmt.Errorf("The link stopped working (%v). Open the page again to get a new one.", err)
		}

		if expired {
			j.logf("The link expired. Getting a fresh one from the page...")
		} else {
			j.logf("The server stopped sending (%v). Getting a fresh link from the page...", redact(err.Error()))
		}
		s.hub.publish("job", j.view())
		parts, rerr := s.freshParts(ctx, opts.PageURL, req.Parts)
		if rerr != nil {
			if ctx.Err() != nil {
				return "", false, ctx.Err()
			}
			if !expired {
				return path, false, err // the server stopped and no fresh link: the first failure says why
			}
			return "", true, fmt.Errorf("The link expired, and %v.", rerr)
		}
		req.Parts = parts

		j.mu.Lock()
		j.req.Parts, j.parts = parts, parts
		// The next run reports its parts from the start again.
		j.partIdx, j.active, j.role = 0, false, ""
		j.done, j.total, j.fDone, j.fTotal = 0, 0, 0, 0
		j.lastUnsized = false
		j.etaT0, j.etaB0 = time.Time{}, 0
		j.message = ""
		if !hasNote(j.notes, refreshNote) {
			j.notes = append(j.notes, refreshNote)
		}
		j.mu.Unlock()
		s.publishJob(j) // saves the new links, so a restart uses them too
	}
}

// freshParts scans pageURL again and finds the variants standing for parts.
func (s *Server) freshParts(ctx context.Context, pageURL string, parts []detect.Variant) ([]detect.Variant, error) {
	// The login the parts were found with, so a members-only video refreshes too.
	var cookies []detect.Cookie
	for _, p := range parts {
		if len(p.Cookies) > 0 {
			cookies = p.Cookies
			break
		}
	}
	sc, e := s.doScan(ctx, scanRequest{URL: pageURL, cookies: cookies})
	if e != nil {
		return nil, fmt.Errorf("the page could not be read again (%s)", e.Message)
	}
	return download.MatchParts(parts, sc.rows)
}

func hasNote(notes []string, n string) bool {
	for _, x := range notes {
		if x == n {
			return true
		}
	}
	return false
}
