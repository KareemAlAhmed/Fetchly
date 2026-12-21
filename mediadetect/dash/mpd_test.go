package dash

import (
	"errors"
	"net/url"
	"reflect"
	"testing"
	"time"
)

var manifestURL, _ = url.Parse("https://cdn.example/v/123/manifest.mpd?sig=abc")

func mustParse(t *testing.T, s string) *MPD {
	t.Helper()
	m, err := Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func urls(p Plan) []string {
	var out []string
	if p.Init != nil {
		out = append(out, "init:"+p.Init.URL+" "+p.Init.Range)
	}
	for _, s := range p.Media {
		out = append(out, s.URL+" "+s.Range)
	}
	return out
}

const templateMPD = `<?xml version="1.0"?>
<MPD xmlns="urn:mpeg:dash:schema:mpd:2011" type="static" mediaPresentationDuration="PT10S">
  <BaseURL>media/</BaseURL>
  <Period>
    <AdaptationSet mimeType="video/mp4" codecs="avc1.640028" frameRate="30000/1001">
      <SegmentTemplate initialization="$RepresentationID$/init.mp4" media="$RepresentationID$/seg-$Number%05d$.m4s" duration="4000" timescale="1000" startNumber="0"/>
      <Representation id="v720" bandwidth="2500000" width="1280" height="720"/>
      <Representation id="v1080" bandwidth="5000000" width="1920" height="1080">
        <SegmentTemplate startNumber="7"/>
      </Representation>
    </AdaptationSet>
    <AdaptationSet mimeType="audio/mp4" lang="en">
      <Representation id="a128" bandwidth="128000" codecs="mp4a.40.2">
        <BaseURL>audio/en/</BaseURL>
        <SegmentTemplate initialization="init.mp4" media="$Bandwidth$-$Number$.m4s" duration="2" startNumber="1"/>
      </Representation>
    </AdaptationSet>
  </Period>
</MPD>`

func TestTemplateWithDuration(t *testing.T) {
	m := mustParse(t, templateMPD)
	p, err := m.Segments(manifestURL, "v720")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"init:https://cdn.example/v/123/media/v720/init.mp4 ",
		"https://cdn.example/v/123/media/v720/seg-00000.m4s ",
		"https://cdn.example/v/123/media/v720/seg-00001.m4s ",
		"https://cdn.example/v/123/media/v720/seg-00002.m4s ", // 10 s in 4 s pieces: 3
	}
	if got := urls(p); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	// The Representation's own startNumber wins over the AdaptationSet's.
	p, _ = m.Segments(manifestURL, "v1080")
	if p.Media[0].URL != "https://cdn.example/v/123/media/v1080/seg-00007.m4s" {
		t.Errorf("v1080 first segment %s", p.Media[0].URL)
	}
	// BaseURL of the Representation, $Bandwidth$, no timescale (seconds).
	p, _ = m.Segments(manifestURL, "a128")
	if len(p.Media) != 5 || p.Media[4].URL != "https://cdn.example/v/123/media/audio/en/128000-5.m4s" || p.Init.URL != "https://cdn.example/v/123/media/audio/en/init.mp4" {
		t.Errorf("audio: %q", urls(p))
	}
}

func TestReps(t *testing.T) {
	reps := mustParse(t, templateMPD).Reps()
	if len(reps) != 3 {
		t.Fatalf("%d reps", len(reps))
	}
	v := reps[1]
	if v.ID != "v1080" || v.Kind != "video" || v.Height != 1080 || v.Codecs != "avc1.640028" || v.FPS < 29.9 || v.FPS > 30 {
		t.Errorf("video rep %+v", v)
	}
	a := reps[2]
	if a.Kind != "audio" || a.Lang != "en" || a.Bandwidth != 128000 || ShortCodec(a.Codecs) != "aac" {
		t.Errorf("audio rep %+v", a)
	}
}

func TestTimeline(t *testing.T) {
	m := mustParse(t, `<MPD type="static" mediaPresentationDuration="PT20S"><Period>
	  <AdaptationSet mimeType="video/mp4">
	    <SegmentTemplate timescale="90000" media="v/$Time$.m4s" initialization="v/init.mp4">
	      <SegmentTimeline>
	        <S t="0" d="360000" r="2"/>
	        <S d="180000"/>
	        <S t="1440000" d="90000" r="-1"/>
	      </SegmentTimeline>
	    </SegmentTemplate>
	    <Representation id="1" bandwidth="1"/>
	  </AdaptationSet></Period></MPD>`)
	p, err := m.Segments(manifestURL, "1")
	if err != nil {
		t.Fatal(err)
	}
	// 3 x 4 s, one 2 s, then 1 s pieces from 16 s to the end at 20 s.
	var got []string
	for _, s := range p.Media {
		got = append(got, s.URL[len("https://cdn.example/v/123/v/"):])
	}
	want := []string{"0.m4s", "360000.m4s", "720000.m4s", "1080000.m4s", "1440000.m4s", "1530000.m4s", "1620000.m4s", "1710000.m4s"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestSegmentListAndSingleFile(t *testing.T) {
	m := mustParse(t, `<MPD type="static" mediaPresentationDuration="PT8S"><Period>
	  <AdaptationSet mimeType="video/mp4">
	    <Representation id="list" bandwidth="1">
	      <BaseURL>https://other.example/file.mp4</BaseURL>
	      <SegmentList><Initialization range="0-799"/>
	        <SegmentURL mediaRange="800-1999"/><SegmentURL mediaRange="2000-2999"/>
	      </SegmentList>
	    </Representation>
	    <Representation id="one" bandwidth="1"><BaseURL>one.mp4</BaseURL><SegmentBase indexRange="700-999"/></Representation>
	    <Representation id="bare" bandwidth="1"><BaseURL>bare.webm</BaseURL></Representation>
	  </AdaptationSet></Period></MPD>`)
	p, err := m.Segments(manifestURL, "list")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"init:https://other.example/file.mp4 0-799", "https://other.example/file.mp4 800-1999", "https://other.example/file.mp4 2000-2999"}
	if got := urls(p); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	for id, u := range map[string]string{"one": "https://cdn.example/v/123/one.mp4", "bare": "https://cdn.example/v/123/bare.webm"} {
		p, err := m.Segments(manifestURL, id)
		if err != nil || p.Single == nil || p.Single.URL != u {
			t.Errorf("%s: %+v %v", id, p, err)
		}
	}
}

func TestWhatIsNotDownloaded(t *testing.T) {
	cases := map[string]error{
		`<MPD type="dynamic"><Period><AdaptationSet><Representation id="1"/></AdaptationSet></Period></MPD>`:                                                          ErrUnsupported,
		`<MPD><Period><AdaptationSet><Representation id="1"/></AdaptationSet></Period><Period><AdaptationSet><Representation id="1"/></AdaptationSet></Period></MPD>`: ErrUnsupported,
		`<MPD><Period><AdaptationSet><ContentProtection schemeIdUri="urn:uuid:x"/><Representation id="1"/></AdaptationSet></Period></MPD>`:                            ErrProtected,
		`<MPD><Period><AdaptationSet><SegmentTemplate media="$Number$.m4s" duration="2"/><Representation id="1"/></AdaptationSet></Period></MPD>`:                     ErrUnsupported, // no length to count with
	}
	for doc, want := range cases {
		m := mustParse(t, doc)
		if _, err := m.Segments(manifestURL, "1"); !errors.Is(err, want) {
			t.Errorf("%s\n-> %v, want %v", doc, err, want)
		}
	}
	if _, err := Parse([]byte("<html><body>Sign in</body></html>")); err == nil {
		t.Error("a web page parsed as a manifest")
	}
	if _, err := mustParse(t, templateMPD).Segments(manifestURL, "nope"); err == nil {
		t.Error("unknown representation accepted")
	}
}

func TestExpand(t *testing.T) {
	r := rep{ID: "v1", Bandwidth: 800}
	for tmpl, want := range map[string]string{
		"$RepresentationID$/$Number$.m4s": "v1/42.m4s",
		"$Number%06d$-$Time$-$Bandwidth$": "000042-9000-800",
		"cost$$.m4s":                      "cost$.m4s",
		"$Time%03d$":                      "9000",
	} {
		if got := expand(tmpl, r, 42, 9000); got != want {
			t.Errorf("%s: %s, want %s", tmpl, got, want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"PT1H2M3.5S": time.Hour + 2*time.Minute + 3500*time.Millisecond,
		"PT634.566S": 634566 * time.Millisecond,
		"P1DT1S":     24*time.Hour + time.Second,
	}
	for in, want := range cases {
		if got, ok := ParseDuration(in); !ok || got != want {
			t.Errorf("%s: %v %v", in, got, ok)
		}
	}
	m := mustParse(t, `<MPD><Period duration="PT5S"><AdaptationSet/></Period></MPD>`)
	if d, ok := m.Length(); !ok || d != 5*time.Second {
		t.Errorf("length from the period: %v %v", d, ok)
	}
}
