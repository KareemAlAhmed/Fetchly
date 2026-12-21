package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os/exec"
	"sort"
	"strings"
	"time"

	"mediadetect/detect"
)

// YtDlp wraps the yt-dlp binary (must be on PATH). It handles YouTube and
// ~1000 other sites, including signature decoding and multi-resolution lists.
// If yt-dlp is not installed the plugin silently does nothing.
type YtDlp struct {
	Path string // path to yt-dlp; empty = $YTDLP_PATH, PATH, current folder
}

func (YtDlp) Name() string  { return "yt-dlp" }
func (YtDlp) Priority() int { return 5 } // most reliable source, wins on duplicates

type ytFormat struct {
	FormatID    string            `json:"format_id"`
	URL         string            `json:"url"`
	Ext         string            `json:"ext"`
	Protocol    string            `json:"protocol"`
	Width       int               `json:"width"`
	Height      int               `json:"height"`
	FPS         float64           `json:"fps"`
	TBR         float64           `json:"tbr"`
	ABR         float64           `json:"abr"`
	Filesize    int64             `json:"filesize"`
	FilesizeApx float64           `json:"filesize_approx"`
	VCodec      string            `json:"vcodec"`
	ACodec      string            `json:"acodec"`
	HTTPHeaders map[string]string `json:"http_headers"`
	ManifestURL string            `json:"manifest_url"`
	// The longest request the site serves at full speed (yt-dlp sets it for YouTube).
	DownloaderOptions struct {
		HTTPChunkSize int64 `json:"http_chunk_size"`
	} `json:"downloader_options"`
}

type ytSub struct {
	Ext  string `json:"ext"`
	Name string `json:"name"`
}

type ytInfo struct {
	Title     string             `json:"title"`
	Language  string             `json:"language"`
	Formats   []ytFormat         `json:"formats"`
	Subtitles map[string][]ytSub `json:"subtitles"`
	AutoSubs  map[string][]ytSub `json:"automatic_captions"`
}

// earlyHosts are sites whose pages are players: yt-dlp is what finds their media, so it starts
// at once instead of after Fetchly has downloaded the page (1–2 s on YouTube) for nothing.
var earlyHosts = []string{
	"youtube.com", "youtu.be", "vimeo.com", "dailymotion.com", "facebook.com", "fb.watch",
	"instagram.com", "tiktok.com", "twitter.com", "x.com", "twitch.tv", "soundcloud.com",
	"reddit.com", "bilibili.com", "streamable.com", "rumble.com", "kick.com",
}

// StartsEarly says whether yt-dlp should start before the page is fetched (see detect.EarlyDetector).
func (YtDlp) StartsEarly(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	for _, e := range earlyHosts {
		if h == e || strings.HasSuffix(h, "."+e) {
			return true
		}
	}
	return false
}

func (y YtDlp) Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error) {
	if detect.KindFromMIME(p.ContentType) != "" {
		return nil, nil // already a direct media file
	}
	if pickedInBrowser(p) {
		// The user picked files the browser already saw (the popup's list, a
		// download, links): they have their addresses, so asking yt-dlp about the
		// whole page only makes them wait (2 s to start, 20 s+ on some pages)
		// for choices nobody asked for. YouTube hand-offs come as a "page".
		return nil, nil
	}
	bin, err := y.Path, error(nil)
	if bin == "" {
		bin, err = detect.FindTool("yt-dlp", "YTDLP_PATH")
	}
	if err != nil {
		c.Log("[yt-dlp] not found - plugin skipped. Install it, or set YTDLP_PATH, or put yt-dlp.exe next to the project")
		return nil, nil
	}
	c.Log("[yt-dlp] using %s", bin)
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	page := p.URL.String()
	if detect.IsYouTube(p.URL) {
		// The quick look first (see detect.YouTubeQuickClient), without the login: most
		// videos need none, and that client cannot use one. Then the usual clients, with
		// the browser's login when it came along (age-restricted, members-only, private).
		items, login, err := y.run(ctx, bin, c, page, nil, "--extractor-args", "youtube:player_client="+detect.YouTubeQuickClient)
		if hasVideo(items) && err == nil {
			return items, nil
		}
		if login && len(c.Cookies) == 0 {
			// The usual clients would be told the same, only slower.
			c.Log("[yt-dlp] error: %s", detect.LoginNeeded)
			return nil, nil
		}
		c.Log("[yt-dlp] the quick YouTube look found no video; asking the usual way")
	}
	items, login, err := y.run(ctx, bin, c, page, c.Cookies)
	if login && len(items) == 0 {
		if len(c.Cookies) == 0 {
			c.Log("[yt-dlp] error: %s", detect.LoginNeeded)
		} else {
			c.Log("[yt-dlp] error: the site still wants a login with your browser's cookies. Check that you are signed in there, in the same browser.")
		}
	}
	return items, err
}

// run asks yt-dlp for the formats of pageURL, with extra arguments and the browser's
// cookies (nil for none). login: yt-dlp said the site wants a signed-in account.
func (YtDlp) run(ctx context.Context, bin string, c *detect.Client, pageURL string, cookies []detect.Cookie, extra ...string) (items []detect.MediaItem, login bool, err error) {
	args := append(detect.YtDlpArgs(""), extra...)
	if len(cookies) > 0 {
		path, remove, werr := detect.WriteCookieFile(cookies)
		if werr != nil {
			c.Log("[yt-dlp] could not pass on the browser's login: %v", werr)
		} else {
			defer remove()
			args = append(args, "--cookies", path)
			c.Log("[yt-dlp] with the browser's login (%d cookies)", len(cookies))
		}
	}
	args = append(args, "-J", "--no-playlist", pageURL)
	cmd := exec.CommandContext(ctx, bin, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		c.Log("[yt-dlp] failed: %v\n%s", err, strings.TrimSpace(stderr.String()))
		return nil, detect.SaysLoginNeeded(stderr.String()), nil // unsupported page: let the other plugins try
	}
	if w := strings.TrimSpace(stderr.String()); w != "" {
		c.Log("[yt-dlp] warnings:\n%s", w)
	}
	items, err = parseYtDlp(out, pageURL)
	c.Log("[yt-dlp] parsed %d item(s)", len(items))
	withCookies(items, cookies)
	return items, false, err
}

// withCookies keeps the login on every format, for the download, and puts it in the
// request headers of the formats whose links the browser would send it to.
func withCookies(items []detect.MediaItem, cookies []detect.Cookie) {
	if len(cookies) == 0 {
		return
	}
	for i := range items {
		for j := range items[i].Variants {
			v := &items[i].Variants[j]
			v.Cookies = cookies
			u, err := url.Parse(v.URL)
			if err != nil {
				continue
			}
			if h := detect.CookieHeader(cookies, u); h != "" {
				hs := make(map[string]string, len(v.Headers)+1)
				for k, val := range v.Headers {
					hs[k] = val
				}
				hs["Cookie"] = h
				v.Headers = hs
			}
		}
	}
}

func hasVideo(items []detect.MediaItem) bool {
	for _, it := range items {
		if it.Kind == detect.KindVideo && len(it.Variants) > 0 {
			return true
		}
	}
	return false
}

func parseYtDlp(raw []byte, pageURL string) ([]detect.MediaItem, error) {
	var info ytInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, err
	}
	video := detect.MediaItem{Kind: detect.KindVideo, Title: info.Title}
	audio := detect.MediaItem{Kind: detect.KindAudio, Title: info.Title}

	// yt-dlp lists worst -> best; show best first.
	for i := len(info.Formats) - 1; i >= 0; i-- {
		f := info.Formats[i]
		hasV, hasA := f.VCodec != "none" && f.VCodec != "", f.ACodec != "none" && f.ACodec != ""
		if f.URL == "" || (!hasV && !hasA) || f.Ext == "mhtml" { // skip storyboards
			continue
		}
		v := detect.Variant{
			URL: f.URL, Format: f.Ext, Width: f.Width, Height: f.Height, ID: f.FormatID, Headers: f.HTTPHeaders,
			Bitrate: int(f.TBR * 1000), Size: f.Filesize, Referer: f.HTTPHeaders["Referer"],
			Protocol: "http", ChunkSize: f.DownloaderOptions.HTTPChunkSize,
		}
		if v.Size == 0 {
			v.Size = int64(f.FilesizeApx)
		}
		if strings.HasPrefix(f.Protocol, "m3u8") {
			v.Protocol = "hls"
		} else if strings.Contains(f.Protocol, "dash") {
			v.Protocol = "dash"
			if f.ManifestURL != "" {
				v.URL = f.ManifestURL // the native DASH download reads the manifest
			}
		}
		switch {
		case hasV:
			v.Label = fmt.Sprintf("%dp", shortSide(f.Width, f.Height)) // vertical videos: 1080x1920 is "1080p"
			if f.FPS > 30 {
				v.Label += fmt.Sprintf("%d", int(f.FPS+0.5))
				v.FPS = int(f.FPS + 0.5)
			}
			v.Codec = shortCodec(f.VCodec)
			v.VideoOnly = !hasA // needs merging with an audio variant
			video.Variants = append(video.Variants, v)
		default:
			v.Label = fmt.Sprintf("%.0fkbps", f.ABR)
			if f.ABR > 0 {
				v.Bitrate = int(f.ABR * 1000)
			}
			v.Codec = shortCodec(f.ACodec)
			audio.Variants = append(audio.Variants, v)
		}
	}
	video.Subtitles = subtitles(info)
	var items []detect.MediaItem
	if len(video.Variants) > 0 {
		items = append(items, video)
	}
	if len(audio.Variants) > 0 {
		items = append(items, audio)
	}
	return items, nil
}

func shortSide(w, h int) int {
	if w > 0 && w < h {
		return w
	}
	return h
}

func shortCodec(c string) string {
	c = strings.ToLower(c)
	switch {
	case strings.HasPrefix(c, "avc1"):
		return "h264"
	case strings.HasPrefix(c, "vp09"), strings.HasPrefix(c, "vp9"):
		return "vp9"
	case strings.HasPrefix(c, "av01"):
		return "av1"
	case strings.HasPrefix(c, "hev1"), strings.HasPrefix(c, "hvc1"):
		return "h265"
	case strings.HasPrefix(c, "mp4a"):
		return "aac"
	}
	if i := strings.IndexByte(c, '.'); i > 0 {
		c = c[:i]
	}
	return c
}

// subtitles lists the video's subtitle languages: every language people wrote, and the
// automatic captions in the language spoken only (the site machine-translates those into
// a hundred more, which are of little use and would bury the list).
func subtitles(info ytInfo) []detect.Subtitle {
	var subs []detect.Subtitle
	have := map[string]bool{}
	keys := func(m map[string][]ytSub) []string {
		ks := make([]string, 0, len(m))
		for k := range m {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		return ks
	}
	name := func(list []ytSub) string {
		for _, s := range list {
			if s.Name != "" {
				return s.Name
			}
		}
		return ""
	}
	for _, k := range keys(info.Subtitles) {
		if k == "live_chat" || len(info.Subtitles[k]) == 0 {
			continue
		}
		subs = append(subs, detect.Subtitle{Lang: k, Name: name(info.Subtitles[k])})
		have[baseLang(k)] = true
	}
	var auto string
	for _, k := range keys(info.AutoSubs) {
		if strings.HasSuffix(k, "-orig") {
			auto = k // YouTube marks the spoken language's own captions
			break
		}
	}
	if auto == "" && info.Language != "" && len(info.AutoSubs[info.Language]) > 0 {
		auto = info.Language
	}
	if auto != "" && !have[baseLang(auto)] {
		n := strings.TrimSuffix(strings.TrimSuffix(name(info.AutoSubs[auto]), " (Original)"), " (original)")
		subs = append(subs, detect.Subtitle{Lang: auto, Name: n, Auto: true})
	}
	return subs
}

// baseLang is the language of a subtitle key without the marks: "en-orig" -> "en".
func baseLang(k string) string { return strings.TrimSuffix(k, "-orig") }

// pickedInBrowser: the page came from the browser with files the user picked
// (detect.Request.Wanted), so there is nothing for yt-dlp to find for them.
func pickedInBrowser(p *detect.Page) bool {
	for _, r := range p.Observed {
		if r.Wanted {
			return true
		}
	}
	return false
}
