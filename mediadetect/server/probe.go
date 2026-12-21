package server

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// probeTimeout bounds the check of a download the browser hands over: the browser's own
// download waits (paused) meanwhile.
const probeTimeout = 15 * time.Second

// probeDownload checks that Fetchly can fetch a download the browser was about to make,
// before the browser lets go of it: one request with the browser's headers (its cookies,
// referer, user agent), for the first byte only. A link that works only in the browser
// (a form posted to the server, a one-time page, a login the cookies do not carry) gives
// an error status or a web page instead of the file: then the error says why, and the
// extension lets the browser download it after all.
//
// What the server says fills in what the browser did not know yet: the file name
// (Content-Disposition), its type and its size.
func probeDownload(ctx context.Context, it *browserItem) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, it.URL, nil)
	if err != nil {
		return fmt.Errorf("the link cannot be read: %v", err)
	}
	for k, v := range it.Headers {
		switch strings.ToLower(k) {
		case "range", "host", "content-length", "accept-encoding", "connection":
		default:
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Range", "bytes=0-0")
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := (&http.Client{}).Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("the server did not answer within %d s", int(probeTimeout/time.Second))
		}
		return fmt.Errorf("the server could not be reached: %v", unwrapURLError(err))
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK, resp.StatusCode == http.StatusPartialContent:
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		return nil // an empty file: nothing to learn, nothing wrong
	default:
		return fmt.Errorf("the server answered %d %s to Fetchly", resp.StatusCode, http.StatusText(resp.StatusCode))
	}

	ct := strings.ToLower(strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0]))
	name := dispositionName(resp.Header.Get("Content-Disposition"))
	if isHTML(ct) && !isHTML(strings.ToLower(it.MIME)) && !htmlName(name) && !htmlName(it.Filename) && !htmlName(urlPath(resp.Request.URL)) {
		return fmt.Errorf("the server sent Fetchly a web page instead of the file (the link works only in the browser)")
	}
	if it.Filename == "" && name != "" {
		it.Filename = name
	}
	if it.MIME == "" && ct != "" {
		it.MIME = ct
	}
	if size := probedSize(resp); size > 0 {
		it.Size = size
	}
	return nil
}

func isHTML(ct string) bool {
	ct = strings.TrimSpace(strings.Split(ct, ";")[0])
	return ct == "text/html" || ct == "application/xhtml+xml"
}

func htmlName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".html" || ext == ".htm" || ext == ".xhtml" || ext == ".mhtml"
}

func urlPath(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Path
}

// dispositionName is the file name in a Content-Disposition header ("" for none);
// filename* (RFC 5987, any language) wins over filename.
func dispositionName(cd string) string {
	if cd == "" {
		return ""
	}
	_, params, err := mime.ParseMediaType(cd)
	if err != nil {
		return ""
	}
	return baseName(params["filename"])
}

// probedSize is the file's whole size: from Content-Range for a 206, from
// Content-Length for a 200 (a server that ignored the range).
func probedSize(resp *http.Response) int64 {
	if resp.StatusCode == http.StatusPartialContent {
		cr := resp.Header.Get("Content-Range")
		if i := strings.LastIndexByte(cr, '/'); i >= 0 {
			if n, err := strconv.ParseInt(strings.TrimSpace(cr[i+1:]), 10, 64); err == nil {
				return n
			}
		}
		return 0
	}
	return resp.ContentLength
}

func unwrapURLError(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}
