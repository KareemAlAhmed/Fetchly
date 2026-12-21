# mediadetect

Find downloadable media (video, audio, images) on a page, list every quality
option, and download the one you pick. Use it as a **command-line tool** or
**import it as a Go library** from another project (a browser, a download
manager, a bot...).

```
detect  ->  tidy  ->  plan  ->  download
 find       one row    "1+8" /     parallel ranged HTTP,
 media      per        "best"      HLS/DASH segments, ffmpeg
            quality                to merge, yt-dlp as fallback
```

## Command line

```bash
go run ./cmd/mediadetect <url>                 # list options
go run ./cmd/mediadetect -get best <url>       # best video + audio, merged
go run ./cmd/mediadetect -get 1+8 -o out <url> # pick rows yourself
```

Flags: `-get`, `-o` (folder), `-conns`, `-engine auto|native|ytdlp`, `-urls`,
`-all` (show page images too), `-raw`, `-json`, `-keep`, `-v`, `-probe=false` (skip the size lookup).
Flags	  Default	              Meaning
-get	  none	                Row numbers to download, e.g. 3, 2+7 (video + audio, merged) or 1,3,5+9 (several files)
-o	    downloads	            Output folder
-conns	4	                    Parallel connections per file
-engine	auto|native|ytdlp	    auto, native or ytdlp
-keep	  off	                  Keep the temporary part files
-urls
-all                          show page images too
-raw
-json
-keep
-v   
-probe=false

Optional programs (found on PATH, in the current folder, or via `YTDLP_PATH` /
`FFMPEG_PATH`):

| Tool    | Needed for                                              |
|---------|---------------------------------------------------------|
| yt-dlp  | YouTube and ~1000 other sites; also the download fallback |
| ffmpeg  | merging video+audio, MPEG-TS to MP4, live streams          |

## Library

```go
scanner := detect.NewScanner(nil, plugins.Defaults()...)

// Either let it fetch the URL...
items, _ := scanner.Scan(ctx, "https://example.com/page")
// ...or pass a page you already loaded, with the network requests you saw:
items, _ = scanner.ScanPage(ctx, &detect.Page{URL: u, Body: html, Observed: reqs})

rows := detect.Flatten(detect.Tidy(items, detect.TidyOptions{}))   // numbered rows
req, notes, _ := download.Plan(rows, "best")                        // or "3", "1+8"
path, err := download.Run(ctx, download.Options{OutDir: "dl", Progress: myUI}, req)
```

See `examples/browser_host` for a complete embedding example.

Design rules that make it safe to embed:

- **No global state.** Nothing registers itself; the host builds a `Scanner`
  and chooses the detectors.
- **The library never prints and never reads flags.** Progress goes through the
  `download.Progress` interface, diagnostics through `Client.Logf`.
- **The host keeps control**: its own `http.Client` (cookies, proxy) via
  `detect.Client{HTTP: ...}`, explicit tool paths (`Options.FFmpegPath`,
  `plugins.YtDlp{Path: ...}`), and request headers captured by the host are
  replayed on download (`Variant.Headers`).
- **Everything honours `context.Context`** (cancel = prompt stop).

## Writing a plugin

```go
type Detector interface {
    Name() string
    Priority() int // lower wins when two plugins find the same URL
    Detect(ctx context.Context, p *detect.Page, c *detect.Client) ([]detect.MediaItem, error)
}
```

Return `MediaItem`s with one `Variant` per quality. Then
`scanner.Register(MyDetector{})`.

## Layout

| Package     | Role                                                        |
|-------------|-------------------------------------------------------------|
| `detect`    | types, `Scanner`, `Tidy`, `Flatten`, HTTP client            |
| `plugins`   | built-in detectors: html, direct, hls, dash, sniffed, yt-dlp |
| `dash`      | MPEG-DASH manifest parser: qualities and segment lists      |
| `hls`       | HLS playlist parser: qualities, segments, AES-128 keys      |
| `download`  | `Plan`, `Run`, ranged HTTP, ffmpeg, yt-dlp fallback         |
| `cmd/mediadetect` | the CLI (the only place that prints)                  |

## Before publishing

The module is currently named `mediadetect`. Rename it to its real path and
update the imports, e.g. `go mod edit -module github.com/you/mediadetect`, then
replace `"mediadetect/` with `"github.com/you/mediadetect/` in the `.go` files.

## Not done yet

A headless-browser sniffer for hosts that can't supply `Observed` requests.
