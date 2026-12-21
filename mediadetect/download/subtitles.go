package download

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mediadetect/detect"
)

// FetchSubtitles asks yt-dlp for the subtitles of pageURL in langs (yt-dlp's keys, as the
// scan listed them) and saves them in dir as SRT files ("s.en.srt"). yt-dlp, not a link
// from the scan: it knows each site's ways, and the scan's links expire. It returns the
// files made; a language the site does not have is skipped without an error.
func FetchSubtitles(ctx context.Context, ytdlp, ffmpeg, pageURL string, langs []string, cookies []detect.Cookie, dir string, logf func(string, ...any)) ([]string, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if ytdlp == "" {
		var err error
		if ytdlp, err = detect.FindTool("yt-dlp", "YTDLP_PATH"); err != nil {
			return nil, fmt.Errorf("yt-dlp is missing")
		}
	}
	if ffmpeg == "" {
		ffmpeg, _ = detect.FindTool("ffmpeg", "FFMPEG_PATH")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	args := append(detect.YtDlpArgs(ffmpeg), "--no-playlist", "--no-colors", "--skip-download",
		"--write-subs", "--write-auto-subs", "--sub-langs", strings.Join(langs, ","), "--sub-format", "srt/vtt/best",
		"-P", dir, "-o", "s.%(ext)s")
	if ffmpeg != "" {
		args = append(args, "--convert-subs", "srt")
	}
	if len(cookies) > 0 {
		path, remove, err := detect.WriteCookieFile(cookies)
		if err != nil {
			return nil, fmt.Errorf("could not pass the browser's login to yt-dlp: %w", err)
		}
		defer remove()
		args = append(args, "--cookies", path)
	}
	args = append(args, pageURL)
	cmd := exec.CommandContext(ctx, ytdlp, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	files := subtitleFiles(dir)
	if err != nil && len(files) == 0 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if i := strings.LastIndex(msg, "ERROR: "); i >= 0 {
			msg = msg[i+len("ERROR: "):]
		}
		logf("subtitles: yt-dlp failed: %v %s", err, msg)
		return nil, fmt.Errorf("yt-dlp could not get them")
	}
	return files, nil
}

// subtitleFiles lists the subtitle files yt-dlp left in dir.
func subtitleFiles(dir string) []string {
	ents, _ := os.ReadDir(dir)
	var files []string
	for _, e := range ents {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".srt", ".vtt", ".ass", ".ttml", ".json3", ".srv3":
			if !e.IsDir() && strings.HasPrefix(e.Name(), "s.") {
				files = append(files, filepath.Join(dir, e.Name()))
			}
		}
	}
	return files
}

// PlaceSubtitles moves the files FetchSubtitles made next to media, named after it the
// way players look for them: "Video.mp4" gets "Video.en.srt". An older subtitle of the
// same name is replaced. It returns the files placed.
func PlaceSubtitles(files []string, media string) []string {
	base := strings.TrimSuffix(media, filepath.Ext(media))
	var placed []string
	for _, f := range files {
		// "s.en-orig.srt": the language between the first dot and the extension.
		name := filepath.Base(f)
		ext := filepath.Ext(name)
		lang := strings.TrimSuffix(strings.TrimPrefix(name, "s."), ext)
		lang = strings.TrimSuffix(lang, "-orig")
		if lang == "" || strings.ContainsAny(lang, `/\:`) {
			continue
		}
		dst := base + "." + lang + ext
		os.Remove(dst)
		if err := os.Rename(f, dst); err == nil {
			placed = append(placed, dst)
		}
	}
	return placed
}
