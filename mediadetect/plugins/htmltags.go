package plugins

import (
	"context"
	"html"
	"regexp"
	"strconv"
	"strings"

	"mediadetect/detect"
)

// HTMLTags reads <img srcset>, <video>, <audio>, <source>, <a href> and og:/twitter: meta tags.
type HTMLTags struct{}

func (HTMLTags) Name() string  { return "html" }
func (HTMLTags) Priority() int { return 20 }

var (
	tagRe  = regexp.MustCompile(`(?is)<(img|video|audio|source|meta|a)\b[^>]*>`)
	attrRe = regexp.MustCompile(`(?is)([a-zA-Z_:][a-zA-Z0-9_:.-]*)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

func attrs(tag string) map[string]string {
	m := map[string]string{}
	for _, a := range attrRe.FindAllStringSubmatch(tag, -1) {
		v := a[2]
		if v == "" {
			v = a[3]
		}
		m[strings.ToLower(a[1])] = html.UnescapeString(v)
	}
	return m
}

func (HTMLTags) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	var items []detect.MediaItem
	ref := p.URL.String()

	for _, m := range tagRe.FindAllStringSubmatch(string(p.Body), -1) {
		name := strings.ToLower(m[1])
		a := attrs(m[0])

		switch name {
		case "meta":
			var kind detect.Kind
			switch strings.ToLower(a["property"] + a["name"]) {
			case "og:image", "twitter:image", "og:image:url":
				kind = detect.KindImage
			case "og:video", "og:video:url", "og:video:secure_url", "twitter:player:stream":
				kind = detect.KindVideo
			case "og:audio", "og:audio:url":
				kind = detect.KindAudio
			default:
				continue
			}
			u := detect.Resolve(p.URL, a["content"])
			// og:video is often an embed *page* (e.g. youtube.com/embed/ID), not a file
			if u == "" || (kind != detect.KindImage && detect.KindFromURL(u) == "") {
				continue
			}
			items = append(items, single(kind, u, ref))

		case "a":
			u := detect.Resolve(p.URL, a["href"])
			if k := detect.KindFromURL(u); k != "" {
				items = append(items, single(k, u, ref))
			}

		default: // img, video, audio, source
			it := detect.MediaItem{Kind: tagKind(name, a), Title: a["alt"]}

			// srcset = several sizes of the same image
			for _, part := range strings.Split(a["srcset"], ",") {
				f := strings.Fields(part)
				if len(f) == 0 {
					continue
				}
				v := detect.Variant{URL: detect.Resolve(p.URL, f[0]), Protocol: "http", Referer: ref, Label: "srcset"}
				if len(f) > 1 {
					v.Label = f[1]
					if strings.HasSuffix(f[1], "w") {
						v.Width, _ = strconv.Atoi(strings.TrimSuffix(f[1], "w"))
					}
				}
				v.Format = detect.FormatOf(v.URL)
				it.Variants = append(it.Variants, v)
			}
			for _, key := range []string{"src", "data-src", "data-original", "poster"} {
				u := detect.Resolve(p.URL, a[key])
				if u == "" {
					continue
				}
				if key == "poster" { // a poster is a picture, not a video file
					items = append(items, single(detect.KindImage, u, ref))
					continue
				}
				label := "original"
				if l := firstNonEmpty(a["label"], a["res"], a["title"]); l != "" && key == "src" {
					label = l
				}
				it.Variants = append(it.Variants, detect.Variant{
					Label: label, URL: u, Protocol: "http", Format: detect.FormatOf(u), Referer: ref,
				})
			}
			if len(it.Variants) > 0 {
				items = append(items, it)
			}
		}
	}
	return items, nil
}

func tagKind(name string, a map[string]string) detect.Kind {
	switch name {
	case "img":
		return detect.KindImage
	case "video":
		return detect.KindVideo
	case "audio":
		return detect.KindAudio
	}
	if k := detect.KindFromMIME(a["type"]); k != "" { // <source type="video/mp4">
		return k
	}
	if k := detect.KindFromURL(a["src"]); k != "" {
		return k
	}
	return detect.KindImage // <source srcset> inside <picture>
}

func single(k detect.Kind, u, ref string) detect.MediaItem {
	return detect.MediaItem{Kind: k, Variants: []detect.Variant{{
		Label: "original", URL: u, Protocol: "http", Format: detect.FormatOf(u), Referer: ref,
	}}}
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}
