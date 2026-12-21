// Example: embedding mediadetect in a host application such as a browser.
// The host already has the loaded page and its network log, so nothing is
// re-fetched; the host also keeps control of cookies, progress UI and tool paths.
package main

import (
	"context"
	"fmt"
	"net/url"

	"mediadetect/detect"
	"mediadetect/download"
	"mediadetect/plugins"
)

// ui is whatever progress display the host has.
type ui struct{}

func (ui) Start(role string)        { fmt.Println("downloading", role) }
func (ui) Update(done, total int64) {}
func (ui) Finish()                  {}

func main() {
	ctx := context.Background()

	// 1. Build a scanner once. Pick plugins explicitly (add your own detectors here).
	scanner := detect.NewScanner(nil, plugins.Defaults()...)

	// 2. Describe the page the user is on.
	u, _ := url.Parse("https://site.example/watch?v=1")
	page := &detect.Page{
		URL:         u,
		ContentType: "text/html",
		Body:        []byte("<title>Some video</title>"), // the DOM/HTML the browser already has
		Observed: []detect.Request{ // from webRequest / CDP Network events
			{URL: "https://cdn.example/clip.mp4", MIME: "video/mp4", Size: 5_000_000,
				Headers: map[string]string{"Cookie": "sid=abc", "User-Agent": "MyBrowser/1.0"}},
		},
	}
	items, err := scanner.ScanPage(ctx, page)
	if err != nil {
		panic(err)
	}

	// 3. Clean it up for a download dialog. Rows are numbered by detect.Flatten.
	rows := detect.Flatten(detect.Tidy(items, detect.TidyOptions{}))

	// 4. The user picks rows ("best", "3", "1+8"); Plan turns that into a Request.
	req, notes, err := download.Plan(rows, "best")
	if err != nil {
		panic(err)
	}
	fmt.Println(notes)

	// 5. Download. Cookies and headers recorded on each variant are replayed.
	out, err := download.Run(ctx, download.Options{
		OutDir: "downloads", Conns: 4, Progress: ui{},
		// FFmpegPath / YtDlpPath: point at binaries you ship; empty = search PATH.
	}, req)
	fmt.Println(out, err)
}
