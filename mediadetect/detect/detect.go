// Package detect is the core: types, HTTP client, plugin registry and scanner.
// It knows nothing about specific sites or formats; plugins do.
package detect

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type Kind string

const (
	KindVideo Kind = "video"
	KindAudio Kind = "audio"
	KindImage Kind = "image"
	// Kinds of other files, for what a user picked in the browser (a link, a
	// download the browser was about to make): page scans list media only.
	KindDocument Kind = "document"
	KindArchive  Kind = "archive"
	KindProgram  Kind = "program"
	KindFile     Kind = "file" // anything else
)

// Variant is one downloadable version of an item (a resolution, bitrate, size...).
type Variant struct {
	Label     string            `json:"label"` // "1080p", "640w", "original"
	URL       string            `json:"url"`
	Protocol  string            `json:"protocol"`         // http | hls | dash
	Format    string            `json:"format,omitempty"` // mp4, m3u8, jpg...
	Width     int               `json:"width,omitempty"`
	Height    int               `json:"height,omitempty"`
	Bitrate   int               `json:"bitrate,omitempty"` // bits/sec
	Size      int64             `json:"size,omitempty"`    // bytes, if known
	Referer   string            `json:"referer,omitempty"` // send this when downloading
	FPS       int               `json:"fps,omitempty"`
	Codec     string            `json:"codec,omitempty"`      // short name: h264, vp9, av1, aac, opus
	VideoOnly bool              `json:"video_only,omitempty"` // no audio track; needs merging
	Headers   map[string]string `json:"headers,omitempty"`    // extra request headers (UA, cookies...)
	Alts      []string          `json:"alts,omitempty"`       // other options at the same quality (set by Tidy)
	ID        string            `json:"id,omitempty"`         // extractor format id (e.g. yt-dlp "137")
	Rep       string            `json:"rep,omitempty"`        // DASH Representation id in the manifest at URL
	Lang      string            `json:"lang,omitempty"`       // audio language, when the source names it
	// ChunkSize is the most bytes one request should ask for, when the site
	// slows down longer ones (yt-dlp says 10 MiB for YouTube); 0 = the default.
	ChunkSize int64 `json:"chunk_size,omitempty"`
	// Cookies: the browser login the scan used, kept so the download (yt-dlp, a fresh
	// link) uses it too. Never shown to the app.
	Cookies []Cookie `json:"cookies,omitempty"`
}

type MediaItem struct {
	Kind     Kind      `json:"kind"`
	Title    string    `json:"title,omitempty"`
	Source   string    `json:"source"` // name of the detector that found it
	Variants []Variant `json:"variants"`
	// Subtitles: the languages the site has for it (yt-dlp). No links: the download
	// asks yt-dlp again for the ones chosen.
	Subtitles []Subtitle `json:"subtitles,omitempty"`
	// Picked: a file the user picked in the browser (a link, "Grab all links"). It is
	// listed as it is, in a row of its own: never folded into another file with the
	// same title, nor an image hidden or lumped with the page's pictures.
	Picked bool `json:"picked,omitempty"`
}

// Page is the fetched response for the URL the user supplied.
type Page struct {
	URL         *url.URL
	Body        []byte // empty when the URL itself is a media file
	ContentType string
	Size        int64
	Status      int // HTTP status of the page fetch (0 when the host supplied the page)
	// Title is the page's title as the host saw it (the browser tab), when it says.
	// It names videos found without a name of their own.
	Title string
	// Observed lets a host that already watched the page load (a browser, a
	// headless driver) hand over the network requests it saw.
	Observed []Request
}

// Request is one network request observed by the host.
type Request struct {
	URL     string
	MIME    string            // response Content-Type
	Size    int64             // total size in bytes if known (not the size of one range chunk)
	Headers map[string]string // request headers worth replaying: Cookie, Referer, User-Agent...
	// Wanted: the user picked this request itself (a link, a download the
	// browser was about to make), so it is listed whatever kind of file it is.
	Wanted bool
	Name   string // the file name the browser gave it, if any
}

// Detector is the plugin interface.
type Detector interface {
	Name() string
	Priority() int // lower wins when two plugins find the same URL
	Detect(ctx context.Context, p *Page, c *Client) ([]MediaItem, error)
}

// ---------- scanner ----------

// Scanner runs a set of detectors. Create one per host; it holds no global state.
type Scanner struct {
	Client    *Client
	detectors []Detector
}

// NewScanner builds a scanner. A nil client means NewClient().
func NewScanner(c *Client, ds ...Detector) *Scanner {
	if c == nil {
		c = NewClient()
	}
	return &Scanner{Client: c, detectors: ds}
}

// Register adds detectors (your own plugins, or plugins.Defaults()).
func (s *Scanner) Register(ds ...Detector) { s.detectors = append(s.detectors, ds...) }

// EarlyDetector is a detector that needs only the link, not the page (yt-dlp fetches the
// page itself). For links it claims (player sites such as YouTube), Scan runs it first and
// skips fetching the page when it finds media: the page is of no use there, and on a slow
// line downloading it (1.3 MB on YouTube) slows yt-dlp down. The page is fetched only when
// the early detectors find nothing.
type EarlyDetector interface {
	Detector
	StartsEarly(u *url.URL) bool
}

type earlyResult struct {
	items []MediaItem
	err   error
}

// Scan fetches rawURL, then runs ScanPage on the result. Detectors that need only the
// link (EarlyDetector) run first; when they find media the page is not fetched at all.
func (s *Scanner) Scan(ctx context.Context, rawURL string) ([]MediaItem, error) {
	early := map[int]chan earlyResult{} // by index in s.detectors
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		for k, d := range s.detectors {
			e, ok := d.(EarlyDetector)
			if !ok || !e.StartsEarly(u) {
				continue
			}
			ch := make(chan earlyResult, 1)
			early[k] = ch
			go func(d Detector) {
				items, err := d.Detect(ctx, &Page{URL: u}, s.Client)
				ch <- earlyResult{items, err}
			}(d)
		}
		if len(early) > 0 {
			found := false
			for _, ch := range early {
				r := <-ch
				ch <- r // scanPage reads it again
				found = found || len(r.items) > 0
			}
			if found {
				s.Client.Log("[scan] %s: found by the link alone; the page is not fetched", u)
				return s.scanPage(ctx, &Page{URL: u}, early)
			}
		}
	}

	page, err := s.Client.Get(ctx, rawURL, "")
	if err != nil {
		if len(early) == 0 {
			return nil, err
		}
		// The page itself failed, but the early detectors may still find the media.
		s.Client.Log("[scan] page fetch failed (%v); waiting for the link-only detectors", err)
		u, _ := url.Parse(rawURL)
		page = &Page{URL: u}
	} else {
		s.Client.Log("[scan] %s -> HTTP %d, %s, %d bytes", page.URL, page.Status, page.ContentType, len(page.Body))
		if page.Status >= 400 {
			s.Client.Log("[scan] warning: the site refused the request (HTTP %d); it may be blocking scripts or need cookies", page.Status)
		}
	}
	return s.scanPage(ctx, page, early)
}

// ScanPage runs every detector concurrently on a page the caller already has,
// then merges and dedupes. Use this when the host has already loaded the page.
func (s *Scanner) ScanPage(ctx context.Context, page *Page) ([]MediaItem, error) {
	return s.scanPage(ctx, page, nil)
}

func (s *Scanner) scanPage(ctx context.Context, page *Page, early map[int]chan earlyResult) ([]MediaItem, error) {
	// Run order by priority; early is keyed by the index in s.detectors.
	order := make([]int, len(s.detectors))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return s.detectors[order[a]].Priority() < s.detectors[order[b]].Priority() })
	ds := make([]Detector, len(order))
	for i, k := range order {
		ds[i] = s.detectors[k]
	}

	results := make([][]MediaItem, len(ds))
	var wg sync.WaitGroup
	for i, d := range ds {
		wg.Add(1)
		go func(i int, d Detector) {
			defer wg.Done()
			var items []MediaItem
			var err error
			if ch, ok := early[order[i]]; ok {
				r := <-ch // started before the page fetch
				items, err = r.items, r.err
			} else {
				items, err = d.Detect(ctx, page, s.Client)
			}
			if err != nil {
				s.Client.Log("[%s] error: %v", d.Name(), err)
				return // one broken plugin must not break the scan
			}
			for k := range items {
				items[k].Source = d.Name()
			}
			results[i] = items
		}(i, d)
	}
	wg.Wait()

	// Merge: the highest-priority detector to claim a URL keeps it.
	type ref struct{ item, variant int }
	seen := map[string]ref{}
	var out []MediaItem
	for _, items := range results {
		for _, it := range items {
			var keep []Variant
			var keys []string
			for _, v := range it.Variants {
				k := mergeKey(v)
				if v.URL == "" {
					continue
				}
				if r, ok := seen[k]; ok {
					// The same stream from another detector: keep what the winner lacks.
					if w := &out[r.item].Variants[r.variant]; w.Rep == "" && v.Rep != "" {
						w.Rep = v.Rep
					}
					continue
				}
				if keys != nil && contains(keys, k) {
					continue
				}
				keys = append(keys, k)
				keep = append(keep, v)
			}
			if len(keep) > 0 {
				it.Variants = keep
				out = append(out, it)
				for j, k := range keys {
					seen[k] = ref{len(out) - 1, j}
				}
			}
		}
	}
	inferQualities(out)

	// Name video/audio after the page when its own name says nothing (none, "master",
	// an id), so downloads get a sensible file name.
	// Files picked from a list of links keep their own names: they are different
	// files, and one name for all of them would say nothing.
	picked := 0
	for _, it := range out {
		if it.Picked && it.Kind != KindImage {
			picked++
		}
	}
	if t := bestPageTitle(page); t != "" {
		for i := range out {
			if out[i].Kind != KindImage && MeaninglessName(out[i].Title) && !(out[i].Picked && picked > 1) {
				out[i].Title = t
			}
		}
	}
	return out, ctx.Err()
}

var titleRe = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func pageTitle(body []byte) string {
	m := titleRe.FindSubmatch(body)
	if m == nil {
		return ""
	}
	return strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " ")
}

// ---------- HTTP client ----------

type Client struct {
	HTTP      *http.Client                     // supply your own for cookies (Jar), proxies, TLS settings
	UserAgent string                           // defaults to a generic UA when empty
	Headers   map[string]string                // extra headers sent on every page fetch
	Logf      func(format string, args ...any) // optional diagnostics (nil = silent)
	// Cookies are the browser's cookies for the page being scanned, when the user sent
	// it from the browser (nil otherwise). Plugins that hand the page to another program
	// (yt-dlp) pass them on, so sites that need a login work.
	Cookies []Cookie
}

// Log is safe to call when Logf is nil.
func (c *Client) Log(format string, args ...any) {
	if c.Logf != nil {
		c.Logf(format, args...)
	}
}

func NewClient() *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		UserAgent: "Mozilla/5.0 (compatible; mediadetect/0.1)",
	}
}

// Get fetches a URL. If it is a media file, the body is NOT downloaded.
func (c *Client) Get(ctx context.Context, rawURL, referer string) (*Page, error) {
	return c.GetWith(ctx, rawURL, referer, nil)
}

// GetWith is Get with headers of its own for this request (those the browser
// sent for it: see ReplayHeaders). They win over the client's own.
func (c *Client) GetWith(ctx context.Context, rawURL, referer string, h map[string]string) (*Page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	ua := c.UserAgent
	if ua == "" {
		ua = "Mozilla/5.0 (compatible; mediadetect/0.1)"
	}
	req.Header.Set("User-Agent", ua)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	for k, v := range h {
		switch strings.ToLower(k) {
		case "accept-encoding", "host", "range", "content-length":
			continue
		}
		req.Header.Set(k, v)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	p := &Page{
		URL:         resp.Request.URL,
		ContentType: resp.Header.Get("Content-Type"),
		Size:        resp.ContentLength,
		Status:      resp.StatusCode,
	}
	if KindFromMIME(p.ContentType) != "" {
		return p, nil
	}
	p.Body, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	return p, err
}

// ---------- helpers shared by plugins ----------

var extKinds = map[string]Kind{
	".mp4": KindVideo, ".webm": KindVideo, ".mkv": KindVideo, ".mov": KindVideo,
	".mp3": KindAudio, ".m4a": KindAudio, ".aac": KindAudio, ".ogg": KindAudio,
	".wav": KindAudio, ".flac": KindAudio,
	".jpg": KindImage, ".jpeg": KindImage, ".png": KindImage, ".gif": KindImage,
	".webp": KindImage, ".avif": KindImage, ".svg": KindImage,
}

func KindFromURL(raw string) Kind {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return extKinds[strings.ToLower(path.Ext(u.Path))]
}

func KindFromMIME(ct string) Kind {
	ct = strings.ToLower(ct)
	switch {
	case strings.HasPrefix(ct, "video/"):
		return KindVideo
	case strings.HasPrefix(ct, "audio/") && !strings.Contains(ct, "mpegurl"):
		return KindAudio
	case strings.HasPrefix(ct, "image/"):
		return KindImage
	}
	return ""
}

// Resolve turns a possibly-relative reference into an absolute URL ("" if unusable).
func Resolve(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" || strings.HasPrefix(ref, "data:") || strings.HasPrefix(ref, "javascript:") || strings.HasPrefix(ref, "blob:") {
		return ""
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ""
	}
	return base.ResolveReference(r).String()
}

func FormatOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.ToLower(path.Ext(u.Path)), ".")
}

// mergeKey says when two variants are the same stream. Usually the URL; the
// qualities of a DASH manifest share its URL, so for them the quality counts too.
func mergeKey(v Variant) string {
	if v.Protocol != "dash" {
		return v.URL
	}
	return fmt.Sprintf("%s|%d|%s|%d", v.URL, v.Height, v.Codec, (v.Bitrate+500)/1000)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

var fileExtKinds = map[string]Kind{
	".pdf": KindDocument, ".epub": KindDocument, ".doc": KindDocument, ".docx": KindDocument,
	".xls": KindDocument, ".xlsx": KindDocument, ".ppt": KindDocument, ".pptx": KindDocument,
	".txt": KindDocument, ".rtf": KindDocument, ".odt": KindDocument, ".csv": KindDocument,
	".zip": KindArchive, ".rar": KindArchive, ".7z": KindArchive, ".tar": KindArchive,
	".gz": KindArchive, ".tgz": KindArchive, ".bz2": KindArchive, ".xz": KindArchive,
	".iso": KindArchive, ".img": KindArchive,
	".exe": KindProgram, ".msi": KindProgram, ".msix": KindProgram, ".apk": KindProgram,
	".dmg": KindProgram, ".pkg": KindProgram, ".deb": KindProgram, ".rpm": KindProgram, ".appimage": KindProgram,
	".m4v": KindVideo, ".avi": KindVideo, ".flv": KindVideo, ".wmv": KindVideo, ".3gp": KindVideo,
	".opus": KindAudio, ".wma": KindAudio,
}

// KindOfFile is the kind of any file by its name or URL path: the media kinds,
// then documents, archives and programs; KindFile when nothing is known.
func KindOfFile(name string) Kind {
	if u, err := url.Parse(name); err == nil && u.Path != "" {
		name = u.Path
	}
	ext := strings.ToLower(path.Ext(name))
	if k := extKinds[ext]; k != "" {
		return k
	}
	if k := fileExtKinds[ext]; k != "" {
		return k
	}
	return KindFile
}

// Subtitle is a language a video has subtitles in.
type Subtitle struct {
	Lang string `json:"lang"`           // yt-dlp's key: "en", "pt-BR", "en-orig" for automatic captions
	Name string `json:"name,omitempty"` // "English", as the site names it
	Auto bool   `json:"auto,omitempty"` // made by the site's speech recognition
}
