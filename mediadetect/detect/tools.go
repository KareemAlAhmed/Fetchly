package detect

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// FindTool locates an external program (yt-dlp, ffmpeg). Order: the env var,
// PATH, the current folder, then next to the running executable. (Go refuses to
// run programs from the current folder via PATH lookup alone, hence the explicit checks.)
func FindTool(name, envVar string) (string, error) {
	if p := os.Getenv(envVar); p != "" {
		return p, nil
	}
	if p, err := exec.LookPath(name); err == nil {
		return p, nil
	}
	dirs := []string{"."}
	if exe, err := os.Executable(); err == nil {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, d := range dirs {
		for _, n := range []string{name + ".exe", name} {
			if abs, err := filepath.Abs(filepath.Join(d, n)); err == nil {
				if st, err := os.Stat(abs); err == nil && !st.IsDir() {
					return abs, nil
				}
			}
		}
	}
	return "", exec.ErrNotFound
}

// JSRuntime is the JavaScript runtime yt-dlp is given for YouTube's challenges
// (without one, YouTube serves it fewer formats and refuses some downloads with
// 403): deno from $DENO_PATH, PATH, or next to this program. "" when there is none.
var JSRuntime = sync.OnceValue(func() string {
	p, err := FindTool("deno", "DENO_PATH")
	if err != nil {
		return ""
	}
	return p
})

// YtDlpArgs are the options every yt-dlp run gets: no "your yt-dlp is old"
// warnings (the host updates it), the JavaScript runtime if there is one, and
// ffmpeg's location if known (yt-dlp needs it to merge video and audio).
// YouTubeQuickClient is the YouTube client yt-dlp is asked to use first. Its answer
// needs neither YouTube's 2.5 MB player script (which yt-dlp downloads on every run)
// nor solving its JS challenge with deno, and still lists every format up to 1080p
// and the sound tracks with direct links: measured on the user's line, 5.4 s against
// 33.7 s for yt-dlp's default clients. When it finds no video the scan asks again
// with the default clients.
const YouTubeQuickClient = "visionos"

// YouTubeAllClients is for downloading through yt-dlp by format id: the quick client
// first, so the ids a quick scan listed are found, then the default ones.
const YouTubeAllClients = YouTubeQuickClient + ",default"

// IsYouTube reports whether u is a YouTube page.
func IsYouTube(u *url.URL) bool {
	h := strings.ToLower(u.Hostname())
	return h == "youtu.be" || h == "youtube.com" || strings.HasSuffix(h, ".youtube.com")
}

func YtDlpArgs(ffmpeg string) []string {
	args := []string{"--no-update"}
	if js := JSRuntime(); js != "" {
		args = append(args, "--js-runtimes", "deno:"+js)
	}
	if ffmpeg != "" {
		args = append(args, "--ffmpeg-location", ffmpeg)
	}
	// Always said, so yt-dlp never picks up a proxy of its own ("" = go direct).
	if u := Proxy(); u != nil {
		args = append(args, "--proxy", u.String())
	} else {
		args = append(args, "--proxy", "")
	}
	return args
}
