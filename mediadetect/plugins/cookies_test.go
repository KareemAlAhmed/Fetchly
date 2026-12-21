package plugins

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediadetect/detect"
)

// The test binary doubles as a fake yt-dlp (FAKE_YTDLP=1). It notes each run's
// arguments and the cookies file it got in FAKE_YTDLP_LOG, then acts like a site
// that wants a login: an error without --cookies, one format with them.
func TestMain(m *testing.M) {
	if os.Getenv("FAKE_YTDLP") == "1" {
		fakeYtDlp()
		return
	}
	os.Exit(m.Run())
}

func fakeYtDlp() {
	args := os.Args[1:]
	var cookies string
	for i, a := range args {
		if a == "--cookies" && i+1 < len(args) {
			b, _ := os.ReadFile(args[i+1])
			cookies = string(b)
		}
	}
	f, _ := os.OpenFile(os.Getenv("FAKE_YTDLP_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintf(f, "RUN %s\n%s\n", strings.Join(args, " "), cookies)
	f.Close()
	if cookies == "" {
		fmt.Fprintln(os.Stderr, "ERROR: [site] abc: Sign in to confirm your age. Use --cookies-from-browser or --cookies for the authentication.")
		os.Exit(1)
	}
	page := args[len(args)-1]
	u, _ := url.Parse(page)
	fmt.Printf(`{"title":"Members video","formats":[{"format_id":"22","url":"https://%s/media/v.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a","height":720,"protocol":"https"}]}`, u.Host)
}

func fakeYtDlpEnv(t *testing.T) (YtDlp, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(t.TempDir(), "runs.txt")
	t.Setenv("FAKE_YTDLP", "1")
	t.Setenv("FAKE_YTDLP_LOG", log)
	return YtDlp{Path: exe}, log
}

func scanWith(t *testing.T, y YtDlp, page string, cookies []detect.Cookie) ([]detect.MediaItem, []string) {
	t.Helper()
	u, _ := url.Parse(page)
	var logs []string
	c := &detect.Client{Cookies: cookies, Logf: func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }}
	items, err := y.Detect(context.Background(), &detect.Page{URL: u, ContentType: "text/html"}, c)
	if err != nil {
		t.Fatal(err)
	}
	return items, logs
}

var login = []detect.Cookie{
	{Domain: ".site.example", Path: "/", Secure: true, HTTPOnly: true, Expires: 2000000000, Name: "SID", Value: "secret1"},
	{Domain: "www.site.example", HostOnly: true, Path: "/", Name: "pref", Value: "x"},
	{Domain: ".other.example", Path: "/", Name: "nope", Value: "y"},
}

// Without a login, a site that wants one says what to do.
func TestYtDlpSaysWhenALoginIsNeeded(t *testing.T) {
	y, _ := fakeYtDlpEnv(t)
	items, logs := scanWith(t, y, "https://www.site.example/watch/1", nil)
	if len(items) != 0 {
		t.Fatalf("items without a login: %v", items)
	}
	if !strings.Contains(strings.Join(logs, "\n"), detect.LoginNeeded) {
		t.Errorf("no login hint in:\n%s", strings.Join(logs, "\n"))
	}
}

// The browser's cookies reach yt-dlp as a cookies file, and stay on the formats
// (for the download) and in the headers of links on the same site.
func TestYtDlpUsesTheBrowserLogin(t *testing.T) {
	y, log := fakeYtDlpEnv(t)
	items, _ := scanWith(t, y, "https://www.site.example/watch/1", login)
	if len(items) != 1 || len(items[0].Variants) != 1 {
		t.Fatalf("items: %+v", items)
	}
	v := items[0].Variants[0]
	if len(v.Cookies) != len(login) {
		t.Errorf("variant keeps %d cookies", len(v.Cookies))
	}
	if h := v.Headers["Cookie"]; h != "SID=secret1; pref=x" {
		t.Errorf("Cookie header %q", h)
	}
	b, _ := os.ReadFile(log)
	got := string(b)
	for _, want := range []string{
		"#HttpOnly_.site.example\tTRUE\t/\tTRUE\t2000000000\tSID\tsecret1",
		"www.site.example\tFALSE\t/\tFALSE\t0\tpref\tx",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("cookies file lacks %q:\n%s", want, got)
		}
	}
	// The file is gone once yt-dlp is done.
	for _, line := range strings.Split(got, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == "RUN" {
			for i, a := range f {
				if a == "--cookies" {
					if _, err := os.Stat(f[i+1]); err == nil {
						t.Errorf("cookies file %s left behind", f[i+1])
					}
				}
			}
		}
	}
}

// On YouTube the quick look goes without the login (that client cannot use one);
// only the usual look gets it.
func TestYouTubeQuickLookGoesWithoutTheLogin(t *testing.T) {
	y, log := fakeYtDlpEnv(t)
	yt := []detect.Cookie{{Domain: ".youtube.com", Path: "/", Secure: true, Name: "SID", Value: "s"}}
	items, _ := scanWith(t, y, "https://www.youtube.com/watch?v=abc", yt)
	if len(items) != 1 {
		t.Fatalf("items: %+v", items)
	}
	b, _ := os.ReadFile(log)
	var runs []string
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "RUN ") {
			runs = append(runs, line)
		}
	}
	if len(runs) != 2 {
		t.Fatalf("%d runs:\n%s", len(runs), b)
	}
	if !strings.Contains(runs[0], "player_client="+detect.YouTubeQuickClient) || strings.Contains(runs[0], "--cookies") {
		t.Errorf("quick look: %s", runs[0])
	}
	if !strings.Contains(runs[1], "--cookies") || strings.Contains(runs[1], "player_client") {
		t.Errorf("usual look: %s", runs[1])
	}
}

// Files the user picked in the browser are not looked up again with yt-dlp: it
// would only make the dialog wait. A whole page from the browser still is.
func TestYtDlpSkipsFilesPickedInTheBrowser(t *testing.T) {
	y, log := fakeYtDlpEnv(t)
	u, _ := url.Parse("https://www.site.example/watch/1")
	c := &detect.Client{Cookies: login}
	picked := &detect.Page{URL: u, ContentType: "text/html",
		Observed: []detect.Request{{URL: "https://cdn.site.example/v.mp4", MIME: "video/mp4", Wanted: true}}}
	if items, err := y.Detect(context.Background(), picked, c); err != nil || len(items) != 0 {
		t.Fatalf("picked files: items %v, err %v", items, err)
	}
	if _, err := os.Stat(log); err == nil {
		t.Fatal("yt-dlp ran for files picked in the browser")
	}
	whole := &detect.Page{URL: u, ContentType: "text/html",
		Observed: []detect.Request{{URL: "https://cdn.site.example/v.mp4", MIME: "video/mp4"}}}
	if items, _ := y.Detect(context.Background(), whole, c); len(items) != 1 {
		t.Fatalf("whole page: items %v", items)
	}
}
