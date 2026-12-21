package detect

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type ProbeOptions struct {
	Concurrency int           // parallel requests (default 8)
	Timeout     time.Duration // per request (default 10s)
	Images      bool          // also probe images (default: skip them)
}

// ProbeSizes asks the server for the size of every plain-HTTP variant that has
// none, using a one-byte ranged request (no body is downloaded). It replays each
// variant's headers and referer, as a real download would. Variants that are
// clearly dead (404/410) or are really web pages or JSON are removed.
// Items are updated in place; use the returned slice. Failures other than those
// leave the row alone with its size unknown.
func ProbeSizes(ctx context.Context, c *Client, items []MediaItem, o ProbeOptions) []MediaItem {
	if o.Concurrency <= 0 {
		o.Concurrency = 8
	}
	if o.Timeout <= 0 {
		o.Timeout = 10 * time.Second
	}
	type task struct{ i, j int }
	var tasks []task
	for i, it := range items {
		if it.Kind == KindImage && !o.Images {
			continue
		}
		for j, v := range it.Variants {
			if v.Size == 0 && (v.Protocol == "http" || v.Protocol == "") {
				tasks = append(tasks, task{i, j})
			}
		}
	}

	type result struct {
		size   int64
		reason string // non-empty: this variant looks dead or is not media
	}
	res := make([]result, len(tasks))
	sem := make(chan struct{}, o.Concurrency)
	var wg sync.WaitGroup
	for n, t := range tasks {
		wg.Add(1)
		sem <- struct{}{}
		go func(n int, t task) {
			defer wg.Done()
			defer func() { <-sem }()
			rctx, cancel := context.WithTimeout(ctx, o.Timeout)
			defer cancel()
			v := items[t.i].Variants[t.j]
			size, reason, err := probeOne(rctx, c, v, items[t.i].Kind)
			if err != nil {
				c.Log("[probe] %s: %v", v.URL, err)
			}
			res[n] = result{size, reason}
		}(n, t)
	}
	wg.Wait()

	total := 0
	for _, it := range items {
		total += len(it.Variants)
	}
	dropped := map[[2]int]bool{}
	for n, t := range tasks {
		switch {
		case res[n].reason != "":
			c.Log("[probe] dropping %s: %s", items[t.i].Variants[t.j].URL, res[n].reason)
			dropped[[2]int{t.i, t.j}] = true
		case res[n].size > 0:
			items[t.i].Variants[t.j].Size = res[n].size
		}
	}
	if len(dropped) == total && total > 0 {
		// A check that rejects everything is more likely a blocked probe than a page
		// full of dead links. Keep the rows rather than show an empty list.
		c.Log("[probe] every link failed the check; keeping them all, unverified")
		return items
	}
	if len(dropped) == 0 {
		return items
	}
	var out []MediaItem
	for i, it := range items {
		var keep []Variant
		for j, v := range it.Variants {
			if !dropped[[2]int{i, j}] {
				keep = append(keep, v)
			}
		}
		if len(keep) > 0 {
			it.Variants = keep
			out = append(out, it)
		}
	}
	return out
}

func probeOne(ctx context.Context, c *Client, v Variant, kind Kind) (size int64, reason string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.URL, nil)
	if err != nil {
		return 0, "", err
	}
	for k, val := range v.Headers {
		switch strings.ToLower(k) {
		case "accept-encoding", "host", "range", "content-length":
			continue
		}
		req.Header.Set(k, val)
	}
	if req.Header.Get("User-Agent") == "" {
		ua := c.UserAgent
		if ua == "" {
			ua = "Mozilla/5.0 (compatible; mediadetect/0.1)"
		}
		req.Header.Set("User-Agent", ua)
	}
	if v.Referer != "" && req.Header.Get("Referer") == "" {
		req.Header.Set("Referer", v.Referer)
	}
	req.Header.Set("Range", "bytes=0-0")

	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close() // headers only: the body is never read

	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusGone:
		return 0, "HTTP " + strconv.Itoa(resp.StatusCode), nil
	case http.StatusPartialContent:
		if cr := resp.Header.Get("Content-Range"); strings.Contains(cr, "/") { // "bytes 0-0/12345"
			if n, e := strconv.ParseInt(cr[strings.LastIndex(cr, "/")+1:], 10, 64); e == nil && n > 0 {
				size = n
			}
		}
	case http.StatusOK: // server ignored the range: Content-Length is the whole file
		if resp.ContentLength > 0 {
			size = resp.ContentLength
		}
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if (kind == KindVideo || kind == KindAudio) && (strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "application/json")) {
		return 0, "the server sent a web page (" + ct + "), not a media file", nil
	}
	return size, "", nil
}
