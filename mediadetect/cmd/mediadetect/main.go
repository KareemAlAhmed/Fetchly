package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"

	"mediadetect/detect"
	"mediadetect/download"
	"mediadetect/plugins"
)

func main() {
	asJSON := flag.Bool("json", false, "output JSON")
	verbose := flag.Bool("v", false, "verbose: show what each plugin is doing")
	raw := flag.Bool("raw", false, "skip cleanup, show every variant every plugin found")
	all := flag.Bool("all", false, "also show page images when video/audio was found")
	urls := flag.Bool("urls", false, "print the full URL under each row")
	get := flag.String("get", "", `download rows: "best", "3", or "1+8" (video+audio)`)
	outDir := flag.String("o", ".", "folder to save downloads in")
	engine := flag.String("engine", "auto", "download engine: auto | native | ytdlp")
	conns := flag.Int("conns", 8, "parallel connections per download")
	keep := flag.Bool("keep", false, "keep temporary part files")
	probe := flag.Bool("probe", true, "ask servers for file sizes (and drop dead links) before listing")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: mediadetect [flags] <url>\n\nflags:")
		flag.PrintDefaults()
		os.Exit(2)
	}
	pageURL := flag.Arg(0)

	sig, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	client := detect.NewClient()
	logf := func(f string, a ...any) { fmt.Fprintf(os.Stderr, f+"\n", a...) }
	if *verbose {
		client.Logf = logf
	}
	scanner := detect.NewScanner(client, plugins.Defaults()...)

	scanCtx, cancel := context.WithTimeout(sig, 90*time.Second)
	items, err := scanner.Scan(scanCtx, pageURL)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}

	res := detect.TidyResult{Items: items}
	if !*raw {
		res = detect.Tidy(items, detect.TidyOptions{KeepImages: *all})
	}

	if *get != "" {
		opts := download.Options{
			OutDir: *outDir, Conns: *conns, Keep: *keep, Engine: *engine, PageURL: pageURL,
			Progress: download.NewBar(os.Stderr), Logf: logf,
		}
		if err := runGet(sig, *get, res, opts); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		return
	}

	if *probe {
		pctx, pcancel := context.WithTimeout(sig, 30*time.Second)
		res.Items = detect.ProbeSizes(pctx, client, res.Items, detect.ProbeOptions{})
		pcancel()
	}

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		enc.Encode(res.Items)
		return
	}
	printTable(res, *urls)
}

func runGet(ctx context.Context, spec string, res detect.TidyResult, opts download.Options) error {
	req, notes, err := download.Plan(detect.Flatten(res), spec)
	if err != nil {
		return err
	}
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, n)
	}
	for _, p := range req.Parts {
		fmt.Fprintf(os.Stderr, "  %s %s %s  %s\n", p.Label, p.Codec, p.Format, download.Human(p.Size))
	}
	out, err := download.Run(ctx, opts, req)
	if err != nil {
		return err
	}
	if st, e := os.Stat(out); e == nil {
		fmt.Fprintf(os.Stderr, "saved: %s (%s)\n", out, download.Human(st.Size()))
	}
	return nil
}

func printTable(res detect.TidyResult, showURLs bool) {
	if len(res.Items) == 0 {
		fmt.Println("nothing found.\nRun with -v to see what each plugin did. If link checking removed everything, try -probe=false.")
		return
	}
	n := 0
	for _, it := range res.Items {
		fmt.Printf("\n%s", strings.ToUpper(string(it.Kind)))
		if it.Title != "" {
			fmt.Printf("  %s", it.Title)
		}
		fmt.Printf("  (via %s)\n", it.Source)

		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		switch it.Kind {
		case detect.KindVideo:
			fmt.Fprintln(tw, "  #\tQUALITY\tAUDIO\tCODEC\tFORMAT\tSIZE\tALSO AVAILABLE")
		case detect.KindAudio:
			fmt.Fprintln(tw, "  #\tBITRATE\tCODEC\tFORMAT\tSIZE\tALSO AVAILABLE")
		default:
			fmt.Fprintln(tw, "  #\tFORMAT\tSIZE\tURL")
		}
		first := n + 1
		for _, v := range it.Variants {
			n++
			format := v.Format
			if v.Protocol != "http" && v.Protocol != "" {
				format = v.Protocol
			}
			also := strings.Join(v.Alts, ", ")
			switch it.Kind {
			case detect.KindVideo:
				audio := "yes"
				if v.VideoOnly {
					audio = "no"
				}
				fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\t%s\t%s\t%s\n", n, v.Label, audio, dash(v.Codec), dash(format), download.Human(v.Size), also)
			case detect.KindAudio:
				fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\t%s\t%s\n", n, v.Label, dash(v.Codec), dash(format), download.Human(v.Size), also)
			default:
				fmt.Fprintf(tw, "  %d\t%s\t%s\t%s\n", n, dash(format), download.Human(v.Size), truncate(v.URL, 90))
			}
		}
		tw.Flush()

		if showURLs && it.Kind != detect.KindImage {
			fmt.Println()
			for i, v := range it.Variants {
				fmt.Printf("  #%d  %s\n", first+i, v.URL)
			}
		}
	}
	if res.HiddenImages > 0 {
		fmt.Printf("\n(%d page image(s) hidden - use -all to show them)\n", res.HiddenImages)
	}
	fmt.Printf("\n%d option(s). Use -get <rows> to download, -urls for full links, -raw for unfiltered output.\n", n)
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}
