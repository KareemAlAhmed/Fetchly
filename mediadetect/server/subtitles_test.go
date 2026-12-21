package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediadetect/detect"
)

// The test binary doubles as a fake yt-dlp for subtitles (FAKE_YTDLP_SUBS=1).
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_YTDLP_SUBS") == "1" {
		args := os.Args[1:]
		var dir, langs string
		for i, a := range args {
			if i+1 < len(args) && a == "-P" {
				dir = args[i+1]
			}
			if i+1 < len(args) && a == "--sub-langs" {
				langs = args[i+1]
			}
		}
		for _, l := range strings.Split(langs, ",") {
			os.WriteFile(filepath.Join(dir, "s."+l+".srt"), []byte("1\n00:00:00,000 --> 00:00:01,000\nhi\n"), 0o644)
		}
		return
	}
	os.Exit(m.Run())
}

func TestSubtitlesNextToTheFile(t *testing.T) {
	self, _ := os.Executable()
	t.Setenv("FAKE_YTDLP_SUBS", "1")
	e := newEnv(t, func(c *Config) { c.YtDlpPath = self })
	sid := e.scanPage(t)
	// The test page has no subtitles (only yt-dlp finds them): give it some.
	sc := e.srv.scans.get(sid)
	sc.res.Items[0].Subtitles = []detect.Subtitle{{Lang: "en-orig", Name: "English", Auto: true}, {Lang: "fr", Name: "French"}}

	_, m, _ := e.do("GET", "/v1/scans/"+sid, nil)
	if m != nil {
		items, _ := m["items"].([]any)
		if len(items) > 0 {
			if subs, _ := items[0].(map[string]any)["subtitles"].([]any); len(subs) != 2 {
				t.Errorf("scan view subtitles: %v", items[0])
			}
		}
	}

	if code, m, _ := e.do("POST", "/v1/downloads", map[string]any{"scan_id": sid, "select": "1", "name": "Clip", "subs": []string{"de"}}); code != http.StatusBadRequest || errCode(m) != "bad_subs" {
		t.Fatalf("unknown language: %d %v", code, m)
	}
	code, m, raw := e.do("POST", "/v1/downloads", map[string]any{"scan_id": sid, "select": "1", "name": "Clip", "subs": []string{"en-orig", "fr"}})
	if code != http.StatusAccepted {
		t.Fatalf("create: %d %s", code, raw)
	}
	j := e.waitState(m["id"].(string), "completed")
	for _, l := range []string{"en", "fr"} {
		if _, err := os.Stat(filepath.Join(e.outDir, "Clip."+l+".srt")); err != nil {
			t.Errorf("%s subtitle: %v (job %v)", l, err, j["notes"])
		}
	}
	ents, _ := os.ReadDir(e.outDir)
	for _, en := range ents {
		if strings.HasPrefix(en.Name(), ".fetchly-subs-") {
			t.Errorf("left behind: %s", en.Name())
		}
	}
}
