package plugins

import (
	"context"
	"html"
	"regexp"
	"strings"

	"mediadetect/detect"
)

// Direct handles (a) the URL itself being a media file and (b) media URLs
// hiding anywhere in the page text: inline JSON, JS configs, ld+json...
type Direct struct{}

func (Direct) Name() string  { return "direct" }
func (Direct) Priority() int { return 90 } // generic fallback, lowest priority

var jsonUnescape = strings.NewReplacer(`\/`, `/`, `\u0026`, `&`, `\u003d`, `=`, `\u003f`, `?`, `\u0025`, `%`)

var directRe = regexp.MustCompile(`(?i)https?://[^\s"'<>\\)]+?\.(?:mp4|webm|mkv|mov|mp3|m4a|aac|ogg|wav|flac|jpe?g|png|gif|webp|avif)(?:\?[^\s"'<>\\)]*)?`)

func (Direct) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	var items []detect.MediaItem

	if k := detect.KindFromMIME(p.ContentType); k != "" { // URL itself is media
		return []detect.MediaItem{{
			Kind: k,
			Variants: []detect.Variant{{
				Label: "original", URL: p.URL.String(), Protocol: "http",
				Format: detect.FormatOf(p.URL.String()), Size: p.Size,
			}},
		}}, nil
	}

	body := jsonUnescape.Replace(string(p.Body)) // un-escape JSON sequences
	body = html.UnescapeString(body)
	for _, m := range directRe.FindAllString(body, -1) {
		k := detect.KindFromURL(m)
		if k == "" || strings.ContainsAny(m, "${}") || strings.Contains(m, "favicon") {
			continue // skip URL templates and favicons
		}
		items = append(items, detect.MediaItem{
			Kind: k,
			Variants: []detect.Variant{{
				Label: "original", URL: m, Protocol: "http",
				Format: detect.FormatOf(m), Referer: p.URL.String(),
			}},
		})
	}
	return items, nil
}
