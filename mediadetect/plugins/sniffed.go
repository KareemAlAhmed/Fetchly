package plugins

import (
	"context"
	"net/url"
	"path"
	"strings"

	"mediadetect/detect"
)

// Sniffed turns network requests the host observed (Page.Observed) into media
// items. Its variants carry the request headers (cookies, referer, UA) so the
// downloader can replay them. This is the equivalent of IDM's network sniffer,
// and a browser host gets it almost for free.
type Sniffed struct{}

func (Sniffed) Name() string  { return "sniffed" }
func (Sniffed) Priority() int { return 15 }

func (Sniffed) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	var items []detect.MediaItem
	for _, r := range p.Observed {
		if isManifest(r) {
			continue // a stream's playlist: HLS and DASH list its qualities; the playlist itself is no file to keep
		}
		k := detect.KindFromMIME(r.MIME)
		if k == "" {
			k = detect.KindFromURL(r.URL)
		}
		format := detect.FormatOf(r.URL)
		var title string
		if r.Wanted {
			// Picked by the user: listed whatever it is. Its name (from the
			// browser) says more than a URL like .../download?id=5.
			if r.Name != "" {
				if nk := detect.KindOfFile(r.Name); nk != detect.KindFile || k == "" {
					k = nk
				}
				if f := strings.TrimPrefix(strings.ToLower(path.Ext(r.Name)), "."); f != "" {
					format = f
				}
				title = strings.TrimSuffix(r.Name, path.Ext(r.Name))
			} else {
				if k == "" {
					k = detect.KindOfFile(r.URL)
				}
				title = fileStem(r.URL) // the name in the link, as the download will be saved
			}
		}
		if k == "" || (k == detect.KindImage && r.Size > 0 && r.Size < 2048) { // skip tracking pixels
			continue
		}
		items = append(items, detect.MediaItem{Kind: k, Title: title, Picked: r.Wanted, Variants: []detect.Variant{{
			Label: "original", URL: r.URL, Protocol: "http", Format: format,
			Size: r.Size, Headers: r.Headers, Referer: p.URL.String(),
		}}})
	}
	return items, nil
}

// fileStem is the file name in a link without its extension ("" for none).
func fileStem(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if base == "/" || base == "." || !strings.Contains(base, ".") {
		return ""
	}
	if s, err := url.PathUnescape(base); err == nil {
		base = s
	}
	return strings.TrimSuffix(base, path.Ext(base))
}

// isManifest: an HLS playlist or a DASH manifest.
func isManifest(r detect.Request) bool {
	m, u := strings.ToLower(r.MIME), strings.ToLower(r.URL)
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	return strings.Contains(m, "mpegurl") || strings.Contains(m, "dash+xml") ||
		strings.HasSuffix(u, ".m3u8") || strings.HasSuffix(u, ".mpd")
}
