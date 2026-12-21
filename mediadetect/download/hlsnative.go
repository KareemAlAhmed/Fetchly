package download

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"

	"mediadetect/dash"
	"mediadetect/detect"
	"mediadetect/hls"
)

// Native HLS download.
//
// v.URL is a media playlist, or a master playlist from which the quality
// closest to v's height and bitrate is taken. Its segments (MPEG-TS or
// fragmented MP4, AES-128 encrypted or clear) are fetched like DASH segments
// and joined in order, and the download resumes after the last segment saved.
// MPEG-TS output is turned into MP4 afterwards when ffmpeg is there (see
// finishStream); without it the file is kept as .ts. Live playlists report
// hls.ErrUnsupported, and the caller hands them to ffmpeg.

// FetchHLS downloads the stream v names into dst.
func FetchHLS(ctx context.Context, hc *http.Client, v detect.Variant, dst string, conns int, prog ProgressFunc, resumable bool) error {
	if prog != nil {
		var saved int64
		if resumable {
			if st := loadState(dst); st != nil && !st.Complete {
				saved = st.segSaved()
			}
		}
		prog(saved, 0)
	}
	body, base, err := fetchTextRetrying(ctx, hc, v)
	if err != nil {
		return err
	}
	if looksLikeHTML(body) {
		return ErrWebPage
	}
	bandwidth := v.Bitrate
	if hls.IsMaster(body) {
		m, err := hls.ParseMaster(body, base)
		if err != nil {
			return fmt.Errorf("%w: %v", hls.ErrUnsupported, err)
		}
		pick := m.Pick(v.Height, v.Bitrate)
		for _, r := range m.Renditions {
			if r.Type == "AUDIO" && r.Group == pick.Audio && pick.Audio != "" && r.URL != "" {
				// The audio is a separate playlist: ffmpeg fetches both and joins them.
				return fmt.Errorf("%w: separate audio track", hls.ErrUnsupported)
			}
		}
		sv := at(v, pick.URL)
		if body, base, err = fetchTextRetrying(ctx, hc, sv); err != nil {
			return err
		}
		bandwidth = pick.Bandwidth
	}
	media, err := hls.ParseMedia(body, base)
	if err != nil {
		if errors.Is(err, hls.ErrProtected) || errors.Is(err, hls.ErrUnsupported) {
			return err
		}
		return fmt.Errorf("%w: %v", hls.ErrUnsupported, err)
	}
	if err := media.Check(); err != nil {
		return err
	}

	var segs []segment
	if media.Map != nil {
		segs = append(segs, segment{URL: media.Map.URL, Range: media.Map.Range})
	}
	for _, s := range media.Segments {
		seg := segment{URL: s.URL, Range: s.Range}
		if s.Key != nil {
			seg.Key = &segKey{URL: s.Key.URL, IV: s.Key.IV}
		}
		segs = append(segs, seg)
	}
	var guess int64
	if bandwidth > 0 {
		guess = int64(float64(bandwidth) / 8 * media.Length().Seconds())
	}
	// The record of saved segments belongs to this playlist (its address
	// without the query, where signatures that change on refresh live).
	rep := "hls:" + stripQuery(base.String())
	return fetchSegments(ctx, hc, v, segs, rep, dst, conns, guess, prog, resumable)
}

func stripQuery(u string) string {
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		return u[:i]
	}
	return u
}

// nativeUnsupported reports an error that means "ffmpeg may manage this one".
func nativeUnsupported(err error) bool {
	return errors.Is(err, hls.ErrUnsupported) || errors.Is(err, dash.ErrUnsupported) || errors.Is(err, errSegUnsupported)
}

// sniffContainer names what a joined stream holds: "mp4", "webm", "ts",
// "aac" (packed audio, ADTS with an ID3 tag), or "" when it can't tell.
func sniffContainer(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	b := make([]byte, 2*188+1)
	n, _ := f.Read(b)
	b = b[:n]
	switch {
	case n >= 8 && (bytes.Equal(b[4:8], []byte("ftyp")) || bytes.Equal(b[4:8], []byte("styp")) || bytes.Equal(b[4:8], []byte("moof"))):
		return "mp4"
	case n >= 4 && bytes.Equal(b[:4], []byte{0x1a, 0x45, 0xdf, 0xa3}):
		return "webm"
	case n > 188 && b[0] == 0x47 && b[188] == 0x47:
		return "ts"
	case n >= 3 && string(b[:3]) == "ID3", n >= 2 && b[0] == 0xff && b[1]&0xf0 == 0xf0:
		return "aac"
	}
	return ""
}

// finishStream puts a joined single-part stream at out. MPEG-TS and packed
// audio are rewrapped as MP4 by ffmpeg (no re-encoding); without ffmpeg they
// keep their own extension, so the file is never misnamed. It returns the
// path written.
func finishStream(ctx context.Context, ffmpeg, tmp, out string, logf func(string, ...any)) (string, error) {
	kind := sniffContainer(tmp)
	if kind != "ts" && kind != "aac" || (ext(out) != ".mp4" && ext(out) != ".m4a") {
		return out, os.Rename(tmp, out)
	}
	if ffmpeg == "" {
		real := strings.TrimSuffix(out, ext(out)) + "." + kind
		if real != out {
			real = uniquePath(real)
			logf("ffmpeg not found: saving the stream as .%s (install ffmpeg to get .mp4)", kind)
		}
		return real, os.Rename(tmp, real)
	}
	args := []string{"-y", "-hide_banner", "-loglevel", "error", "-i", tmp, "-map", "0:v?", "-map", "0:a?", "-c", "copy"} // not timed metadata, which MP4 can't hold
	if e := ext(out); e == ".mp4" || e == ".m4a" {
		args = append(args, "-movflags", "+faststart")
	}
	cmd := exec.CommandContext(ctx, ffmpeg, append(args, out)...)
	tail := &tailBuffer{max: 4 << 10}
	cmd.Stderr = tail
	if err := cmd.Run(); err != nil {
		os.Remove(out)
		return out, fmt.Errorf("converting the stream to %s: %v %s", ext(out), err, tail.lastLine())
	}
	return out, os.Remove(tmp)
}

func ext(p string) string {
	i := strings.LastIndexByte(p, '.')
	if i < 0 || strings.ContainsAny(p[i:], `/\`) {
		return ""
	}
	return strings.ToLower(p[i:])
}
