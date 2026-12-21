package plugins

import (
	"testing"

	"mediadetect/detect"
)

func TestSubtitlesFromYtDlp(t *testing.T) {
	raw := []byte(`{"title":"T","language":"en","formats":[{"format_id":"22","url":"https://x/v.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a","height":720}],
	 "subtitles":{"fr":[{"ext":"vtt","name":"French"}],"live_chat":[{"ext":"json"}],"de":[{"ext":"vtt","name":"German"}]},
	 "automatic_captions":{"en-orig":[{"ext":"vtt","name":"English (Original)"}],"en":[{"ext":"vtt","name":"English"}],"ja":[{"ext":"vtt","name":"Japanese"}]}}`)
	items, err := parseYtDlp(raw, "https://x/page")
	if err != nil || len(items) == 0 {
		t.Fatal(items, err)
	}
	got := items[0].Subtitles
	want := []detect.Subtitle{{Lang: "de", Name: "German"}, {Lang: "fr", Name: "French"}, {Lang: "en-orig", Name: "English", Auto: true}}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%d: got %+v, want %+v", i, got[i], want[i])
		}
	}

	// Written English subtitles: the automatic ones are not offered as well.
	raw = []byte(`{"title":"T","formats":[{"format_id":"22","url":"https://x/v.mp4","ext":"mp4","vcodec":"avc1","acodec":"mp4a"}],
	 "subtitles":{"en":[{"ext":"vtt","name":"English"}]},"automatic_captions":{"en-orig":[{"ext":"vtt"}]}}`)
	items, _ = parseYtDlp(raw, "https://x/page")
	if s := items[0].Subtitles; len(s) != 1 || s[0].Lang != "en" || s[0].Auto {
		t.Errorf("got %+v", s)
	}
}
