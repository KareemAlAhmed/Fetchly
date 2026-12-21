package download

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The test binary doubles as a fake yt-dlp (FAKE_YTDLP_SUBS=1): it writes a subtitle
// file for each language asked, as yt-dlp does with -P dir -o s.%(ext)s.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_YTDLP_SUBS") == "1" {
		args := os.Args[1:]
		var dir, langs string
		for i, a := range args {
			if i+1 < len(args) {
				switch a {
				case "-P":
					dir = args[i+1]
				case "--sub-langs":
					langs = args[i+1]
				}
			}
		}
		for _, l := range strings.Split(langs, ",") {
			if l == "xx" {
				continue // the site has no such language
			}
			os.WriteFile(filepath.Join(dir, "s."+l+".srt"), []byte("1\n00:00:00,000 --> 00:00:01,000\n"+l+"\n"), 0o644)
		}
		fmt.Println("[info] Writing video subtitles")
		return
	}
	os.Exit(m.Run())
}

func TestFetchAndPlaceSubtitles(t *testing.T) {
	self, _ := os.Executable()
	t.Setenv("FAKE_YTDLP_SUBS", "1")
	out := t.TempDir()
	dir := filepath.Join(out, ".subs")
	files, err := FetchSubtitles(context.Background(), self, "", "https://x/page", []string{"en-orig", "fr", "xx"}, nil, dir, t.Logf)
	if err != nil || len(files) != 2 {
		t.Fatalf("files %v, err %v", files, err)
	}
	media := filepath.Join(out, "My Video [720p].mp4")
	os.WriteFile(filepath.Join(out, "My Video [720p].fr.srt"), []byte("old"), 0o644)
	placed := PlaceSubtitles(files, media)
	if len(placed) != 2 {
		t.Fatalf("placed %v", placed)
	}
	for _, l := range []string{"en", "fr"} {
		b, err := os.ReadFile(filepath.Join(out, "My Video [720p]."+l+".srt"))
		if err != nil || !strings.Contains(string(b), "\n"+strings.Replace(l, "en", "en-orig", 1)+"\n") {
			t.Errorf("%s: %q %v", l, b, err)
		}
	}
}
