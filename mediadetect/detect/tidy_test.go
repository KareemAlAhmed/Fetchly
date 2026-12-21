package detect

import "testing"

func TestTidyCollapsesDuplicatesAndPicksBest(t *testing.T) {
	items := []MediaItem{
		{Kind: KindVideo, Source: "yt-dlp", Variants: []Variant{
			{Label: "1080p", Height: 1080, Protocol: "http", Format: "webm", Codec: "vp9", VideoOnly: true, URL: "a"},
			{Label: "1080p", Height: 1080, Protocol: "hls", Format: "m3u8", VideoOnly: true, URL: "b"},
			{Label: "1080p", Height: 1080, Protocol: "http", Format: "mp4", Codec: "h264", VideoOnly: true, URL: "c"},
			{Label: "1080p", Height: 1080, Protocol: "http", Format: "mp4", Codec: "av1", VideoOnly: true, URL: "d"},
			{Label: "360p", Height: 360, Protocol: "http", Format: "mp4", Codec: "h264", URL: "e"},
		}},
		{Kind: KindAudio, Source: "yt-dlp", Variants: []Variant{
			{Label: "130kbps", Bitrate: 129500, Format: "m4a", Protocol: "http", ID: "140-drc", URL: "g"}, // DRC copy listed first
			{Label: "130kbps", Bitrate: 129500, Format: "m4a", Protocol: "http", ID: "140", URL: "f"},
			{Label: "106kbps", Bitrate: 106000, Format: "webm", Protocol: "http", URL: "h"},
			{Label: "107kbps", Bitrate: 107000, Format: "webm", Protocol: "http", URL: "i"}, // DRC duplicate
		}},
		{Kind: KindImage, Variants: []Variant{
			{URL: "https://x/a.jpg?sqp=1"}, {URL: "https://x/a.jpg?sqp=2"}, {URL: "https://x/b.jpg"},
		}},
	}

	r := Tidy(items, TidyOptions{})
	if len(r.Items) != 2 || r.HiddenImages != 2 {
		t.Fatalf("want 2 items + 2 hidden images, got %d items, %d hidden", len(r.Items), r.HiddenImages)
	}
	v := r.Items[0].Variants
	if len(v) != 2 || v[0].URL != "c" || v[1].Label != "360p" {
		t.Fatalf("video: want h264 mp4 first at 1080p then 360p, got %+v", v)
	}
	if len(v[0].Alts) != 3 { // vp9 webm, hls, av1 mp4
		t.Fatalf("want 3 alts, got %v", v[0].Alts)
	}
	if a := r.Items[1].Variants; len(a) != 2 || a[0].URL != "f" {
		t.Fatalf("audio: want 2 unique tracks best first, got %+v", a)
	}

	r = Tidy(items, TidyOptions{KeepImages: true})
	if last := r.Items[len(r.Items)-1]; last.Kind != KindImage || len(last.Variants) != 2 {
		t.Fatalf("images: want 2 deduped, got %+v", last)
	}
}
