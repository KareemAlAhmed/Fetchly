package download

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"mediadetect/detect"
)

// Progress is how a host observes a download. Start is called once per file
// (role is "video", "audio", "image"...), Update many times, Finish once.
type Progress interface {
	Start(role string)
	Update(done, total int64)
	Finish()
}

type Options struct {
	OutDir  string
	Conns   int
	Keep    bool   // keep temp files
	Engine  string // auto | native | ytdlp
	PageURL string // original page, needed for the yt-dlp engine
	HTTP    *http.Client
	// Progress receives events; leave nil for silent. *Bar implements it for terminals.
	Progress Progress
	Logf     func(format string, args ...any)
	// Optional explicit tool paths. Empty = $FFMPEG_PATH/$YTDLP_PATH, PATH, current folder.
	FFmpegPath string
	YtDlpPath  string

	// OutPath is the exact file to write. Empty = a free name in OutDir built from
	// the title. A host that may resume a download must set it, so the next
	// attempt finds the same temp files (see UniquePath).
	OutPath string
	// Resumable keeps the temp files and their chunk records when a download
	// fails or is cancelled, and continues from them on the next Run with the
	// same OutPath. The host removes them with RemoveTemps when the download is
	// discarded. Applies to the native engine; ffmpeg streams restart the part
	// that was interrupted, and the yt-dlp engine relies on yt-dlp's own resume.
	Resumable bool
	// RefreshLinks says the host will fetch a fresh link from the page when this one
	// expires or stalls (see NeedsFreshLink) and run again from the temp files. Run then
	// returns such an error instead of starting over with yt-dlp. A host sets it false on
	// its last refresh, so that run may still fall back to yt-dlp.
	RefreshLinks bool
}

// Request is one thing to save: a single file, or a video+audio pair to merge.
type Request struct {
	Title  string
	Kind   detect.Kind
	Parts  []detect.Variant // 1 part, or [video, audio]
	Source string           // detector that found it ("yt-dlp" enables the fallback)
}

func (o Options) logf(f string, a ...any) {
	if o.Logf != nil {
		o.Logf(f, a...)
	}
}

// Run downloads r and returns the output path.
func Run(ctx context.Context, o Options, r Request) (string, error) {
	if len(r.Parts) == 0 || len(r.Parts) > 2 {
		return "", fmt.Errorf("need one file, or one video plus one audio")
	}
	if err := os.MkdirAll(o.OutDir, 0o755); err != nil {
		return "", err
	}
	ext := OutputExt(r.Parts)
	out := o.OutPath
	if out == "" {
		out = uniquePath(filepath.Join(o.OutDir, BuildName(r, ext)))
	}

	ytdlp, ffmpeg := o.YtDlpPath, o.FFmpegPath
	if ytdlp == "" {
		ytdlp, _ = detect.FindTool("yt-dlp", "YTDLP_PATH")
	}
	if ffmpeg == "" {
		ffmpeg, _ = detect.FindTool("ffmpeg", "FFMPEG_PATH")
	}
	if o.HTTP == nil {
		o.HTTP = DefaultHTTPClient(o.Conns)
	}
	ids := formatIDs(r.Parts)
	// A video with separate audio is shown as the one file it becomes, whichever
	// way its parts are fetched.
	var one *oneFile
	if o.Progress != nil && len(r.Parts) > 1 {
		role := string(r.Kind)
		if role == "" {
			role = "video"
		}
		one = newOneFile(o.Progress, role, r.Parts)
		o.Progress = one
		defer one.finish()
	}

	if o.Engine == "ytdlp" {
		if ytdlp == "" || ids == nil {
			return "", fmt.Errorf("yt-dlp engine needs yt-dlp installed and rows found by yt-dlp")
		}
		return out, ViaYtDlp(ctx, ytdlp, ffmpeg, o.PageURL, ids, ext, out, PartCookies(r.Parts), o.Progress, o.Logf)
	}

	var err error
	out, err = native(ctx, o, r, out, ffmpeg)
	// A resumable download whose link expired or stalled goes back to the host, which
	// can fetch a fresh link and continue from the temp files (yt-dlp would start over).
	forHost := o.Resumable && (LinkExpired(err) || o.RefreshLinks && Stalled(err))
	if err != nil && !forHost && o.Engine != "native" && ytdlp != "" && ids != nil && r.Source == "yt-dlp" && ctx.Err() == nil {
		o.logf("native download failed (%v)\nretrying through yt-dlp...", err)
		os.Remove(out)
		if one != nil {
			one.reset() // yt-dlp starts from nothing
		}
		if yerr := ViaYtDlp(ctx, ytdlp, ffmpeg, o.PageURL, ids, ext, out, PartCookies(r.Parts), o.Progress, o.Logf); yerr != nil {
			// Both failed: say why the first try failed too, it is often the real cause.
			return out, fmt.Errorf("%w (the direct download had failed first: %v)", yerr, err)
		}
		RemoveTemps(out, r.Parts) // the native attempt's partial data is not needed any more
		return out, nil
	}
	return out, err
}

func native(ctx context.Context, o Options, r Request, out, ffmpeg string) (string, error) {
	tmps := TempPaths(out, r.Parts)
	success := false
	defer func() {
		// On failure a resumable download keeps its temps for the next attempt,
		// and Keep (or a failed merge) leaves them for the user.
		if success || !(o.Keep || o.Resumable) {
			for _, t := range tmps {
				os.Remove(t)
				removeState(t)
			}
		}
	}()

	roles := []string{string(r.Kind)}
	if len(r.Parts) == 2 {
		roles = []string{"video", "audio"}
	}
	if len(r.Parts) == 1 {
		if err := fetchPart(ctx, o, r.Parts[0], tmps[0], roles[0], o.Progress, o.Conns, ffmpeg); err != nil {
			return out, err
		}
	} else if err := fetchTogether(ctx, o, r.Parts, tmps, roles, ffmpeg); err != nil {
		return out, err
	}

	if len(tmps) == 1 {
		if p := r.Parts[0].Protocol; p == "hls" || p == "dash" {
			// An MPEG-TS stream becomes MP4 here (or keeps .ts without ffmpeg).
			var err error
			if out, err = finishStream(ctx, ffmpeg, tmps[0], out, o.logf); err != nil {
				return out, err
			}
		} else if err := os.Rename(tmps[0], out); err != nil {
			return out, err
		}
		success = true
		return out, nil
	}
	if ffmpeg == "" {
		return out, fmt.Errorf("merging video and audio needs ffmpeg (install it, or set FFMPEG_PATH); parts kept: %s, %s", tmps[0], tmps[1])
	}
	o.logf("merging...")
	if err := Merge(ctx, ffmpeg, tmps[0], tmps[1], out); err != nil {
		o.Keep = true // leave the parts so nothing is lost
		return out, fmt.Errorf("merge failed: %w (parts kept)", err)
	}
	success = !o.Keep
	return out, nil
}

// fetchTogether downloads a video and its audio at the same time, as download
// managers do: no pause between the two, and the line stays busy while the
// shorter one ends. Plain files share one set of connections (the connection
// setting is for the whole download, not each part), the audio first in line:
// it is the smaller part, and its connections pass to the video as it ends.
// Streams (HLS, DASH) share them the same way, segment by segment.
// When one part fails the other is stopped (a resumable download keeps what
// both got).
func fetchTogether(ctx context.Context, o Options, parts []detect.Variant, tmps, roles []string, ffmpeg string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := newSession(o.Conns)
	ctx = withSession(ctx, s)
	// Turns: a part's own requests (ranges, or segment idx at turn+idx+1)
	// stay below the next part's turn, so all the audio goes first.
	const audioTurn, videoTurn = 0, 1 << 30
	audio := len(parts) - 1 // parts are [video, audio]
	s.holdHead(audioTurn)   // until the audio's connections are in line
	c, _ := o.Progress.(*oneFile)
	errs := make([]error, len(parts))
	var wg sync.WaitGroup
	for i, p := range parts {
		var prog Progress
		if c != nil {
			prog = c.slot(i)
		} else if o.Progress != nil {
			prog = o.Progress // not combined (not expected from Run): reported as they come
		}
		turn, conns := videoTurn, o.Conns
		if i == audio {
			turn = audioTurn
		}
		pctx := withTurn(ctx, turn)
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Ended (or never needed connections: already on disk, no ranges): the video need not wait.
			defer s.releaseHead(turn)
			if err := fetchPart(pctx, o, p, tmps[i], roles[i], prog, conns, ffmpeg); err != nil {
				errs[i] = err
				cancel()
			}
		}()
	}
	wg.Wait()
	// The part that failed first says why; the other was only stopped because of it.
	for _, err := range errs {
		if err != nil && !errors.Is(err, context.Canceled) {
			return err
		}
	}
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// fetchPart downloads one part into tmp, reporting to prog (may be nil).
func fetchPart(ctx context.Context, o Options, p detect.Variant, tmp, role string, prog Progress, conns int, ffmpeg string) error {
	ctx = withEstimates(ctx, prog)
	if o.Resumable {
		if size, ok := partComplete(tmp); ok {
			o.logf("%s: already downloaded, reusing it", role)
			if prog != nil {
				prog.Start(role)
				prog.Update(size, size)
				prog.Finish()
			}
			return nil
		}
	}
	var update ProgressFunc
	if prog != nil {
		prog.Start(role)
		update = prog.Update
		defer prog.Finish()
	}
	switch p.Protocol {
	case "dash", "hls":
		fetch, name := FetchDASH, "DASH"
		if p.Protocol == "hls" {
			fetch, name = FetchHLS, "HLS"
		}
		o.logf("%s: downloading %s stream...", role, name)
		err := fetch(ctx, o.HTTP, p, tmp, conns, update, o.Resumable)
		if nativeUnsupported(err) {
			if ffmpeg == "" {
				err = fmt.Errorf("this stream needs ffmpeg (install it, or set FFMPEG_PATH): %w", err)
			} else {
				o.logf("%s: %v; downloading with ffmpeg instead...", role, err)
				leaveLine(ctx) // ffmpeg does not use the shared connections
				os.Remove(tmp)
				removeState(tmp)
				if err = FetchStream(ctx, o.HTTP, ffmpeg, p, tmp, update); err != nil {
					err = fmt.Errorf("ffmpeg: %w", err)
				}
			}
		}
		if err != nil {
			return err
		}
		if o.Resumable {
			markComplete(tmp)
		}
		return nil
	default:
		fetch := FetchHTTP
		if o.Resumable {
			fetch = FetchHTTPResumable
		}
		return fetch(ctx, o.HTTP, p, tmp, conns, update)
	}
}

func tempPath(out string, i int, p detect.Variant) string {
	return fmt.Sprintf("%s.part%d.%s", out, i, tmpExt(p))
}

func formatIDs(parts []detect.Variant) []string {
	var ids []string
	for _, p := range parts {
		if p.ID == "" {
			return nil
		}
		ids = append(ids, p.ID)
	}
	return ids
}

func tmpExt(v detect.Variant) string {
	if v.Protocol == "hls" || v.Protocol == "dash" {
		return streamExt(v)
	}
	if v.Format != "" {
		return v.Format
	}
	return "bin"
}

// streamExt is the container a stream is saved in: audio tracks are .m4a, DASH
// WebM segments join into a WebM file, the rest is MP4.
func streamExt(v detect.Variant) string {
	switch {
	case v.Format == "m4a":
		return "m4a"
	case v.Protocol == "dash" && v.Format == "webm":
		return "webm"
	}
	return "mp4"
}

// OutputExt picks a container that can hold the chosen streams without re-encoding.
func OutputExt(parts []detect.Variant) string {
	if len(parts) == 1 {
		p := parts[0]
		if p.Protocol == "hls" || p.Protocol == "dash" {
			return streamExt(p)
		}
		if p.Format != "" {
			return p.Format
		}
		return "bin"
	}
	v, a := parts[0].Codec, parts[1].Codec
	switch {
	case (v == "vp9" || v == "av1") && a == "opus":
		return "webm"
	case (v == "h264" || v == "h265" || v == "av1") && (a == "aac" || a == "mp3"):
		return "mp4"
	}
	return "mkv"
}

var badChars = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]`)

// SafeName makes a string usable as a file name on Windows, macOS and Linux.
func SafeName(s string) string {
	s = badChars.ReplaceAllString(s, "_")
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > 120 {
		s = string(r[:120])
	}
	return strings.Trim(s, " .")
}

func BuildName(r Request, ext string) string {
	title := SafeName(r.Title)
	if title == "" {
		if u, err := url.Parse(r.Parts[0].URL); err == nil {
			title = strings.TrimSuffix(path.Base(u.Path), path.Ext(u.Path))
		}
		title = SafeName(title)
	}
	if title == "" {
		title = "download"
	}
	if l := r.Parts[0].Label; r.Kind != detect.KindImage && l != "" && l != "original" {
		title += " [" + SafeName(l) + "]"
	}
	return title + "." + ext
}

func uniquePath(p string) string { return UniquePath(p, nil) }

// UniquePath returns p, or "name (1).ext", "name (2).ext"... : the first that
// does not exist on disk and that taken (may be nil) does not claim. A host
// running several downloads passes taken to skip paths it has already handed
// out but that are not on disk yet.
func UniquePath(p string, taken func(string) bool) string {
	free := func(q string) bool {
		if taken != nil && taken(q) {
			return false
		}
		_, err := os.Stat(q)
		return os.IsNotExist(err)
	}
	if free(p) {
		return p
	}
	ext := filepath.Ext(p)
	base := strings.TrimSuffix(p, ext)
	for i := 1; ; i++ {
		q := fmt.Sprintf("%s (%d)%s", base, i, ext)
		if free(q) {
			return q
		}
	}
}

// partCookies is the browser login the parts were found with (nil for none).
// PartCookies is the browser login the parts carry, if any.
func PartCookies(parts []detect.Variant) []detect.Cookie {
	for _, p := range parts {
		if len(p.Cookies) > 0 {
			return p.Cookies
		}
	}
	return nil
}
