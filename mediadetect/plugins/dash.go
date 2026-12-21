package plugins

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"mediadetect/dash"
	"mediadetect/detect"
)

// DASH finds .mpd manifests and lists their qualities: one video variant per
// video Representation, and the audio Representations as a separate audio
// item, so a video quality is paired with the best audio when saved.
// DRM-protected Representations are left out: they can't be saved.
type DASH struct{}

func (DASH) Name() string  { return "dash" }
func (DASH) Priority() int { return 10 }

var mpdRe = regexp.MustCompile(`(?i)https?://[^\s"'<>\\)]+?\.mpd(?:\?[^\s"'<>\\)]*)?`)

func (DASH) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	var manifests []string
	seen := map[string]bool{}
	add := func(u string) {
		if !seen[u] {
			seen[u] = true
			manifests = append(manifests, u)
		}
	}
	if strings.HasSuffix(strings.ToLower(p.URL.Path), ".mpd") || strings.Contains(strings.ToLower(p.ContentType), "dash+xml") {
		add(p.URL.String())
	}
	body := strings.ReplaceAll(string(p.Body), `\/`, `/`)
	for _, m := range mpdRe.FindAllString(body, -1) {
		add(strings.ReplaceAll(m, "&amp;", "&"))
	}
	for _, r := range p.Observed {
		if strings.Contains(strings.ToLower(r.URL), ".mpd") || strings.Contains(strings.ToLower(r.MIME), "dash+xml") {
			add(r.URL)
		}
	}

	var items []detect.MediaItem
	for _, mu := range manifests {
		h := detect.ReplayHeaders(p, c, mu) // as the browser asked for it (see HLS)
		page, err := c.GetWith(ctx, mu, p.URL.String(), h)
		if err != nil {
			continue
		}
		m, err := dash.Parse(page.Body)
		if err != nil {
			c.Log("[dash] %v", err)
			continue
		}
		items = append(items, dashItems(m, mu, p.URL.String(), h, c)...)
	}
	return items, nil
}

func dashItems(m *dash.MPD, manifest, referer string, h map[string]string, c *detect.Client) []detect.MediaItem {
	video := detect.MediaItem{Kind: detect.KindVideo}
	audio := detect.MediaItem{Kind: detect.KindAudio}
	protected := 0
	for _, r := range m.Reps() {
		if r.Protected {
			protected++
			continue
		}
		v := detect.Variant{
			URL: manifest, Protocol: "dash", Rep: r.ID, Referer: referer, Headers: h,
			Width: r.Width, Height: r.Height, Bitrate: r.Bandwidth, Codec: dash.ShortCodec(r.Codecs),
		}
		switch r.Kind {
		case "video":
			v.Format = "mp4"
			if strings.Contains(r.MimeType, "webm") {
				v.Format = "webm"
			}
			v.Label = "stream"
			if h := shortSide(r.Width, r.Height); h > 0 {
				v.Label = fmt.Sprintf("%dp", h)
			}
			if r.FPS > 30 {
				v.FPS = int(r.FPS + 0.5)
				v.Label += fmt.Sprint(v.FPS)
			}
			v.VideoOnly = !strings.Contains(r.Codecs, ",") // "avc1...,mp4a..." carries its own audio
			video.Variants = append(video.Variants, v)
		case "audio":
			v.Format = "m4a"
			if strings.Contains(r.MimeType, "webm") {
				v.Format = "webm"
			}
			v.Label = fmt.Sprintf("%dkbps", (r.Bandwidth+500)/1000)
			audio.Variants = append(audio.Variants, v)
		}
	}
	if protected > 0 {
		c.Log("[dash] skipped %d DRM-protected stream(s)", protected)
	}
	// A manifest with no separate audio: the video carries it, or there is none.
	if len(audio.Variants) == 0 {
		for i := range video.Variants {
			video.Variants[i].VideoOnly = false
		}
	}
	var items []detect.MediaItem
	if len(video.Variants) > 0 {
		items = append(items, video)
	}
	if len(audio.Variants) > 0 {
		items = append(items, audio)
	}
	return items
}
