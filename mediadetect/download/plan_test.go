package download

import (
	"strings"
	"testing"

	"mediadetect/detect"
)

func fixture() []detect.Choice {
	v := &detect.MediaItem{Kind: detect.KindVideo, Title: "T", Source: "yt-dlp"}
	a := &detect.MediaItem{Kind: detect.KindAudio, Title: "T", Source: "yt-dlp"}
	i := &detect.MediaItem{Kind: detect.KindImage}
	return []detect.Choice{
		{N: 1, Item: v, Variant: detect.Variant{Label: "1080p", Codec: "h264", VideoOnly: true}},
		{N: 2, Item: v, Variant: detect.Variant{Label: "720p", Codec: "vp9", VideoOnly: true}},
		{N: 3, Item: v, Variant: detect.Variant{Label: "360p", Codec: "h264"}}, // has audio
		{N: 4, Item: a, Variant: detect.Variant{Label: "130kbps", Codec: "aac", Bitrate: 130000}},
		{N: 5, Item: a, Variant: detect.Variant{Label: "106kbps", Codec: "opus", Bitrate: 106000}},
		{N: 6, Item: i, Variant: detect.Variant{URL: "http://x/a.jpg"}},
	}
}

func TestPlan(t *testing.T) {
	cs := fixture()

	r, notes, err := Plan(cs, "1") // video-only alone: auto-add AAC
	if err != nil || len(r.Parts) != 2 || r.Parts[1].Codec != "aac" || len(notes) != 1 {
		t.Fatalf("auto audio for h264: %+v %v %v", r, notes, err)
	}
	r, _, _ = Plan(cs, "2") // vp9: prefer opus
	if len(r.Parts) != 2 || r.Parts[1].Codec != "opus" {
		t.Fatalf("auto audio for vp9: %+v", r)
	}
	r, notes, _ = Plan(cs, "3") // muxed: nothing to add
	if len(r.Parts) != 1 || len(notes) != 0 {
		t.Fatalf("muxed: %+v %v", r, notes)
	}
	r, _, _ = Plan(cs, "5+1") // order does not matter
	if len(r.Parts) != 2 || r.Parts[0].Label != "1080p" || r.Parts[1].Label != "106kbps" {
		t.Fatalf("explicit pair: %+v", r)
	}
	r, _, _ = Plan(cs, "best")
	if r.Parts[0].Label != "1080p" || len(r.Parts) != 2 {
		t.Fatalf("best: %+v", r)
	}
	if r, _, _ = Plan(cs, "6"); len(r.Parts) != 1 || r.Kind != detect.KindImage {
		t.Fatalf("image: %+v", r)
	}
	for spec, want := range map[string]string{"9": "no row 9", "x": "not a row number", "1+2": "at most one video", "4+5": "at most one audio", "1+6": "can't be combined"} {
		if _, _, err := Plan(cs, spec); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Plan(%q): got %v, want error containing %q", spec, err, want)
		}
	}
}
