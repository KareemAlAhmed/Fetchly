package plugins

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	"mediadetect/dash"
	"mediadetect/detect"
	"mediadetect/hls"
)

// HLS finds .m3u8 playlists. A master playlist becomes one video variant per
// quality, plus an audio item for audio tracks kept in their own playlists
// (so a quality is paired with its audio when saved, the default track first).
type HLS struct{}

func (HLS) Name() string  { return "hls" }
func (HLS) Priority() int { return 10 }

var m3u8Re = regexp.MustCompile(`(?i)https?://[^\s"'<>\\)]+?\.m3u8(?:\?[^\s"'<>\\)]*)?`)

func (HLS) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	var playlists []string
	if strings.Contains(strings.ToLower(p.URL.Path), ".m3u8") {
		playlists = append(playlists, p.URL.String())
	}
	body := strings.ReplaceAll(string(p.Body), `\/`, `/`)
	seen := map[string]bool{}
	for _, m := range m3u8Re.FindAllString(body, -1) {
		if !seen[m] {
			seen[m] = true
			playlists = append(playlists, m)
		}
	}

	for _, r := range p.Observed {
		if (strings.Contains(strings.ToLower(r.URL), ".m3u8") || strings.Contains(strings.ToLower(r.MIME), "mpegurl")) && !seen[r.URL] {
			seen[r.URL] = true
			playlists = append(playlists, r.URL)
		}
	}

	var items []detect.MediaItem
	for _, pl := range playlists {
		// As the browser asked for it: a playlist behind a login or a signed
		// cookie answers only with the browser's cookies, Referer and Origin.
		h := detect.ReplayHeaders(p, c, pl)
		page, err := c.GetWith(ctx, pl, p.URL.String(), h)
		if err != nil {
			continue
		}
		text := string(page.Body)
		if hls.IsMaster(text) {
			hdrs := func(to string) map[string]string { return detect.HeadersFor(h, pl, to, c.Cookies) }
			items = append(items, masterItems(page.URL, text, p.URL.String(), hdrs)...)
		} else if strings.Contains(text, "#EXTINF") { // plain media playlist, single quality
			items = append(items, detect.MediaItem{Kind: detect.KindVideo, Variants: []detect.Variant{{
				Label: mediaLabel(page.URL, text), URL: pl, Protocol: "hls", Format: "m3u8", Referer: p.URL.String(), Headers: h,
			}}})
		}
	}
	return items, nil
}

// masterItems lists a master playlist's qualities and separate audio tracks.
// hdrs gives the headers to replay for a quality's playlist (nil: none).
func masterItems(base *url.URL, body, referer string, hdrs func(to string) map[string]string) []detect.MediaItem {
	if hdrs == nil {
		hdrs = func(string) map[string]string { return nil }
	}
	m, err := hls.ParseMaster(body, base)
	if err != nil {
		return nil
	}
	// Audio groups whose tracks live in their own playlists.
	separate := map[string]bool{}
	for _, r := range m.Renditions {
		if r.Type == "AUDIO" && r.URL != "" {
			separate[r.Group] = true
		}
	}
	video := detect.MediaItem{Kind: detect.KindVideo}
	audio := detect.MediaItem{Kind: detect.KindAudio}
	audioCodec := map[string]string{} // group -> codec, from the variants that use it
	for _, hv := range m.Variants {
		vc, ac := splitCodecs(hv.Codecs)
		if hv.Audio != "" && ac != "" {
			audioCodec[hv.Audio] = ac
		}
		v := detect.Variant{
			URL: hv.URL, Protocol: "hls", Format: "m3u8", Referer: referer,
			Width: hv.Width, Height: hv.Height, Bitrate: hv.Bandwidth, Codec: vc,
			VideoOnly: separate[hv.Audio], Headers: hdrs(hv.URL),
		}
		if vc == "" && ac != "" && hv.Height == 0 {
			// An audio-only quality ("mp4a.40.2" and no picture): usually a fallback for
			// slow connections, left out when there are proper audio tracks.
			if len(separate) > 0 {
				continue
			}
			v.Codec, v.Format, v.VideoOnly = ac, "m4a", false
			v.Label = kbps(hv.Bandwidth)
			audio.Variants = append(audio.Variants, v)
			continue
		}
		v.Label = videoLabel(hv)
		if hv.FPS > 30 {
			v.FPS = int(hv.FPS + 0.5)
		}
		video.Variants = append(video.Variants, v)
	}

	var tracks []detect.Variant
	seen := map[string]bool{}
	for _, r := range m.Renditions {
		if r.Type != "AUDIO" || r.URL == "" || seen[r.URL] {
			continue
		}
		seen[r.URL] = true
		v := detect.Variant{
			URL: r.URL, Protocol: "hls", Format: "m4a", Referer: referer,
			Codec: audioCodec[r.Group], Lang: r.Language, Label: audioLabel(r), Headers: hdrs(r.URL),
		}
		if r.Default {
			tracks = append([]detect.Variant{v}, tracks...) // the default track is the one paired
		} else {
			tracks = append(tracks, v)
		}
	}
	audio.Variants = append(audio.Variants, tracks...)

	var items []detect.MediaItem
	if len(video.Variants) > 0 {
		items = append(items, video)
	}
	if len(audio.Variants) > 0 {
		items = append(items, audio)
	}
	return items
}

// splitCodecs picks the video and audio codec out of a CODECS attribute.
func splitCodecs(codecs string) (video, audio string) {
	for _, c := range strings.Split(codecs, ",") {
		switch s := dash.ShortCodec(c); s {
		case "":
		case "aac", "opus", "mp3", "ac3", "eac3", "flac", "mp4a":
			if audio == "" {
				audio = s
			}
		default:
			if video == "" {
				video = s
			}
		}
	}
	return video, audio
}

func videoLabel(v hls.Variant) string {
	label := "stream"
	switch {
	case v.Height > 0:
		label = fmt.Sprintf("%dp", shortSide(v.Width, v.Height))
	case v.Bandwidth > 0:
		return kbps(v.Bandwidth)
	}
	if v.FPS > 30 {
		label += fmt.Sprint(int(v.FPS + 0.5))
	}
	return label
}

func kbps(bw int) string {
	if bw <= 0 {
		return "audio"
	}
	return fmt.Sprintf("%dkbps", (bw+500)/1000)
}

func audioLabel(r hls.Rendition) string {
	switch {
	case r.Name != "":
		return r.Name
	case r.Language != "":
		return r.Language
	}
	return "audio"
}

// mediaLabel names a single-quality playlist: from a resolution in its
// address ("720p", "1280x720"), or "stream".
var resInPath = regexp.MustCompile(`(?i)(?:^|[^0-9])(\d{3,4})p(?:[^0-9a-z]|$)|(\d{3,4})x(\d{3,4})`)

func mediaLabel(u *url.URL, _ string) string {
	if m := resInPath.FindStringSubmatch(path.Dir(u.Path) + "/" + path.Base(u.Path)); m != nil {
		if m[1] != "" {
			return m[1] + "p"
		}
		var w, h int
		fmt.Sscan(m[2], &w)
		fmt.Sscan(m[3], &h)
		return fmt.Sprintf("%dp", shortSide(w, h))
	}
	return "stream"
}
