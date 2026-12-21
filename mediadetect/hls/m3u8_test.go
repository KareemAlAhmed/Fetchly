package hls

import (
	"errors"
	"net/url"
	"testing"
	"time"
)

var base, _ = url.Parse("https://cdn.example/show/ep1/index.m3u8?token=t")

func TestParseMaster(t *testing.T) {
	m, err := ParseMaster(`#EXTM3U
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="English, main",LANGUAGE="en",DEFAULT=YES,URI="audio/en.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=800000,RESOLUTION=640x360,CODECS="avc1.4d401e,mp4a.40.2",AUDIO="aud"
360/index.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=5000000,AVERAGE-BANDWIDTH=4200000,RESOLUTION=1920x1080,FRAME-RATE=59.940
https://other.example/1080.m3u8
`, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Variants) != 2 || len(m.Renditions) != 1 {
		t.Fatalf("%+v", m)
	}
	v := m.Variants[0]
	if v.URL != "https://cdn.example/show/ep1/360/index.m3u8" || v.Height != 360 || v.Codecs != "avc1.4d401e,mp4a.40.2" || v.Audio != "aud" {
		t.Errorf("variant %+v", v)
	}
	if hd := m.Variants[1]; hd.FPS < 59.9 || hd.Bandwidth != 5000000 || hd.URL != "https://other.example/1080.m3u8" {
		t.Errorf("hd %+v", hd)
	}
	if r := m.Renditions[0]; r.Name != "English, main" || r.URL != "https://cdn.example/show/ep1/audio/en.m3u8" || !r.Default {
		t.Errorf("rendition %+v", r)
	}
	if p := m.Pick(0, 0); p.Height != 1080 {
		t.Errorf("best: %+v", p)
	}
	if p := m.Pick(360, 0); p.Height != 360 {
		t.Errorf("360: %+v", p)
	}
	if p := m.Pick(0, 900000); p.Height != 360 {
		t.Errorf("by bandwidth: %+v", p)
	}
}

func TestParseMediaWithKeysAndRanges(t *testing.T) {
	m, err := ParseMedia(`#EXTM3U
#EXT-X-VERSION:4
#EXT-X-TARGETDURATION:6
#EXT-X-MEDIA-SEQUENCE:7
#EXT-X-KEY:METHOD=AES-128,URI="../keys/k1.bin"
#EXTINF:6.0,
seg7.ts
#EXT-X-KEY:METHOD=AES-128,URI="https://keys.example/k2",IV=0x000102030405060708090a0b0c0d0e0f
#EXTINF:6.0,
seg8.ts
#EXT-X-KEY:METHOD=NONE
#EXT-X-BYTERANGE:1000@0
#EXTINF:4.5,
all.ts
#EXT-X-BYTERANGE:500
#EXTINF:2,
all.ts
#EXT-X-ENDLIST
`, base)
	if err != nil {
		t.Fatal(err)
	}
	if !m.Ended || m.Check() != nil || m.FMP4() || len(m.Segments) != 4 || m.Length() != 18500*time.Millisecond {
		t.Fatalf("%+v", m)
	}
	s := m.Segments
	if s[0].Key == nil || s[0].Key.URL != "https://cdn.example/show/keys/k1.bin" || s[0].Key.IV != [16]byte{15: 7} {
		t.Errorf("seg 7 key %+v (IV must be the sequence number)", s[0].Key)
	}
	if s[1].Key == nil || s[1].Key.IV[1] != 1 || s[1].Key.IV[15] != 15 {
		t.Errorf("explicit IV %+v", s[1].Key)
	}
	if s[2].Key != nil || s[2].Range != "0-999" || s[3].Range != "1000-1499" {
		t.Errorf("ranges %+v %+v", s[2], s[3])
	}
}

func TestParseMediaFMP4(t *testing.T) {
	m, err := ParseMedia(`#EXTM3U
#EXT-X-PLAYLIST-TYPE:VOD
#EXT-X-MAP:URI="init.mp4",BYTERANGE="720@0"
#EXTINF:4,
main.mp4
`, base)
	if err != nil {
		t.Fatal(err)
	}
	if !m.FMP4() || m.Map == nil || m.Map.Range != "0-719" || !m.Ended {
		t.Errorf("%+v %+v", m, m.Map)
	}
}

func TestWhatIsNotDownloaded(t *testing.T) {
	live, err := ParseMedia("#EXTM3U\n#EXTINF:6,\na.ts\n#EXTINF:6,\nb.ts\n", base)
	if err != nil || !errors.Is(live.Check(), ErrUnsupported) {
		t.Errorf("live: %v %v", err, live.Check())
	}
	for name, doc := range map[string]string{
		"sample-aes": "#EXTM3U\n#EXT-X-KEY:METHOD=SAMPLE-AES,URI=\"skd://x\"\n#EXTINF:6,\na.ts\n#EXT-X-ENDLIST\n",
		"key system": "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\",KEYFORMAT=\"com.apple.streamingkeydelivery\"\n#EXTINF:6,\na.ts\n",
	} {
		if _, err := ParseMedia(doc, base); !errors.Is(err, ErrProtected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	twoMaps := "#EXTM3U\n#EXT-X-MAP:URI=\"a.mp4\"\n#EXTINF:4,\n1.m4s\n#EXT-X-MAP:URI=\"b.mp4\"\n#EXTINF:4,\n2.m4s\n#EXT-X-ENDLIST\n"
	if _, err := ParseMedia(twoMaps, base); !errors.Is(err, ErrUnsupported) {
		t.Errorf("two maps: %v", err)
	}
	if _, err := ParseMedia("<html>sign in</html>", base); err == nil {
		t.Error("a web page parsed as a playlist")
	}
	if _, err := ParseMedia("#EXTM3U\n#EXT-X-BYTERANGE:100\n#EXTINF:1,\na.ts\n", base); err == nil {
		t.Error("a byte range without an offset, first for its file, accepted")
	}
}

func TestAttrs(t *testing.T) {
	a := attrs(`BANDWIDTH=1,CODECS="a, b",NAME="x=y",LAST=z`)
	if a["BANDWIDTH"] != "1" || a["CODECS"] != "a, b" || a["NAME"] != "x=y" || a["LAST"] != "z" {
		t.Errorf("%v", a)
	}
}
