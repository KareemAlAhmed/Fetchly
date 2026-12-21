// Package hls reads HLS playlists (.m3u8): the qualities a master playlist
// offers, and the segments of a media playlist, so a stream can be downloaded
// without ffmpeg.
//
// Supported: finished (VOD) media playlists of MPEG-TS or fragmented-MP4
// segments, byte-range segments, an EXT-X-MAP header segment, and AES-128
// encryption (the key is fetched like any segment). Live playlists, and
// fMP4 playlists that switch header segments part way, report
// ErrUnsupported, so the caller can hand the stream to ffmpeg. SAMPLE-AES and
// key systems with DRM report ErrProtected.
package hls

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrUnsupported: a valid playlist that this package does not download.
	ErrUnsupported = errors.New("unsupported HLS playlist")
	// ErrProtected: the stream is encrypted with DRM and can't be saved.
	ErrProtected = errors.New("this stream is DRM-protected and can't be saved")
)

func unsupported(why string) error { return fmt.Errorf("%w: %s", ErrUnsupported, why) }

// Variant is one quality listed by a master playlist.
type Variant struct {
	URL       string
	Bandwidth int
	Width     int
	Height    int
	Codecs    string
	FPS       float64
	Audio     string // the EXT-X-MEDIA audio GROUP-ID it plays with, if any
}

// Rendition is an alternative track (EXT-X-MEDIA), such as a separate audio language.
type Rendition struct {
	Type     string // AUDIO, SUBTITLES...
	Group    string
	Name     string
	Language string
	Default  bool
	URL      string // empty when the track is inside the variant's own segments
}

// Master is a parsed master playlist.
type Master struct {
	Variants   []Variant
	Renditions []Rendition
}

// Key says how a segment is encrypted. Only AES-128 (whole segment, CBC) is
// downloadable; a nil *Key means not encrypted.
type Key struct {
	URL string
	IV  [16]byte
}

// Segment is one piece of the stream. Range, when set, is "first-last" bytes
// of URL, as in an HTTP Range header.
type Segment struct {
	URL      string
	Range    string
	Duration time.Duration
	Key      *Key
}

// Media is a parsed media playlist.
type Media struct {
	Segments []Segment
	Map      *Segment // fMP4 header segment (EXT-X-MAP), if any
	Ended    bool     // EXT-X-ENDLIST or a VOD playlist: nothing more will be added
	length   time.Duration
}

// Length is the sum of the segment durations.
func (m *Media) Length() time.Duration { return m.length }

// IsMaster reports whether body is a master playlist (it lists qualities, not segments).
func IsMaster(body string) bool { return strings.Contains(body, "#EXT-X-STREAM-INF") }

// lines splits a playlist into trimmed non-empty lines; ok is false when it is not one.
func lines(body string) ([]string, bool) {
	body = strings.TrimPrefix(body, "\ufeff")
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(body, "\r", ""), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out, len(out) > 0 && strings.HasPrefix(out[0], "#EXTM3U")
}

// ParseMaster reads a master playlist; addresses are resolved against base.
func ParseMaster(body string, base *url.URL) (*Master, error) {
	ls, ok := lines(body)
	if !ok {
		return nil, errors.New("not an HLS playlist")
	}
	m := &Master{}
	for i, l := range ls {
		switch {
		case strings.HasPrefix(l, "#EXT-X-STREAM-INF:"):
			a := attrs(strings.TrimPrefix(l, "#EXT-X-STREAM-INF:"))
			var uri string
			for _, next := range ls[i+1:] {
				if !strings.HasPrefix(next, "#") {
					uri = next
					break
				}
			}
			u, err := base.Parse(uri)
			if uri == "" || err != nil {
				continue
			}
			v := Variant{URL: u.String(), Codecs: a["CODECS"], Audio: a["AUDIO"]}
			v.Bandwidth, _ = strconv.Atoi(a["BANDWIDTH"])
			if avg, err := strconv.Atoi(a["AVERAGE-BANDWIDTH"]); err == nil && avg > 0 && v.Bandwidth == 0 {
				v.Bandwidth = avg
			}
			if w, h, ok := strings.Cut(a["RESOLUTION"], "x"); ok {
				v.Width, _ = strconv.Atoi(w)
				v.Height, _ = strconv.Atoi(h)
			}
			v.FPS, _ = strconv.ParseFloat(a["FRAME-RATE"], 64)
			m.Variants = append(m.Variants, v)
		case strings.HasPrefix(l, "#EXT-X-MEDIA:"):
			a := attrs(strings.TrimPrefix(l, "#EXT-X-MEDIA:"))
			r := Rendition{Type: a["TYPE"], Group: a["GROUP-ID"], Name: a["NAME"], Language: a["LANGUAGE"], Default: a["DEFAULT"] == "YES"}
			if a["URI"] != "" {
				if u, err := base.Parse(a["URI"]); err == nil {
					r.URL = u.String()
				}
			}
			m.Renditions = append(m.Renditions, r)
		}
	}
	if len(m.Variants) == 0 {
		return nil, errors.New("master playlist without variants")
	}
	return m, nil
}

// maxSegments guards against a playlist that would expand to an absurd list.
const maxSegments = 200_000

// ParseMedia reads a media playlist; addresses are resolved against base.
func ParseMedia(body string, base *url.URL) (*Media, error) {
	ls, ok := lines(body)
	if !ok {
		return nil, errors.New("not an HLS playlist")
	}
	if IsMaster(body) {
		return nil, errors.New("a master playlist, not a media playlist")
	}
	m := &Media{}
	var (
		seq     int64 // media sequence number of the next segment
		dur     time.Duration
		rng     string
		key     *Key
		keyIV   bool // key has an explicit IV
		lastURL string
		lastEnd int64 = -1 // end of the last byte range of lastURL, for "n" without "@o"
		maps          = map[string]bool{}
		resolve       = func(s string) (string, error) {
			u, err := base.Parse(s)
			if err != nil {
				return "", fmt.Errorf("bad address %q: %w", s, err)
			}
			return u.String(), nil
		}
	)
	for _, l := range ls[1:] {
		tag, val, _ := strings.Cut(l, ":")
		switch tag {
		case "#EXT-X-MEDIA-SEQUENCE":
			seq, _ = strconv.ParseInt(val, 10, 64)
		case "#EXT-X-ENDLIST":
			m.Ended = true
		case "#EXT-X-PLAYLIST-TYPE":
			if strings.EqualFold(strings.TrimSpace(val), "VOD") {
				m.Ended = true
			}
		case "#EXTINF":
			d, _, _ := strings.Cut(val, ",")
			f, err := strconv.ParseFloat(strings.TrimSpace(d), 64)
			if err != nil || f < 0 {
				return nil, fmt.Errorf("bad #EXTINF %q", val)
			}
			dur = time.Duration(f * float64(time.Second))
		case "#EXT-X-BYTERANGE":
			rng = val
		case "#EXT-X-KEY":
			a := attrs(val)
			switch strings.ToUpper(a["METHOD"]) {
			case "NONE":
				key = nil
			case "AES-128":
				if kf := a["KEYFORMAT"]; kf != "" && kf != "identity" {
					return nil, ErrProtected
				}
				u, err := resolve(a["URI"])
				if err != nil || a["URI"] == "" {
					return nil, errors.New("AES-128 key without an address")
				}
				key, keyIV = &Key{URL: u}, false
				if iv := a["IV"]; iv != "" {
					b, err := hex.DecodeString(strings.TrimPrefix(strings.TrimPrefix(iv, "0x"), "0X"))
					if err != nil || len(b) != 16 {
						return nil, fmt.Errorf("bad key IV %q", iv)
					}
					copy(key.IV[:], b)
					keyIV = true
				}
			default: // SAMPLE-AES, SAMPLE-AES-CTR: DRM systems
				return nil, ErrProtected
			}
		case "#EXT-X-SESSION-KEY":
			if a := attrs(val); !strings.EqualFold(a["METHOD"], "NONE") && !strings.EqualFold(a["METHOD"], "AES-128") {
				return nil, ErrProtected
			}
		case "#EXT-X-MAP":
			a := attrs(val)
			u, err := resolve(a["URI"])
			if err != nil {
				return nil, err
			}
			s := Segment{URL: u}
			if br := a["BYTERANGE"]; br != "" {
				if s.Range, _, err = byteRange(br, "", -1); err != nil {
					return nil, err
				}
			}
			maps[s.URL+"|"+s.Range] = true
			if len(maps) > 1 {
				return nil, unsupported("the header segment changes part way")
			}
			if key != nil {
				return nil, unsupported("encrypted header segment")
			}
			m.Map = &s
		default:
			if strings.HasPrefix(l, "#") {
				continue // other tags and comments
			}
			u, err := resolve(l)
			if err != nil {
				return nil, err
			}
			s := Segment{URL: u, Duration: dur}
			if rng != "" {
				from := int64(-1)
				if u == lastURL {
					from = lastEnd + 1
				}
				var end int64
				if s.Range, end, err = byteRange(rng, u, from); err != nil {
					return nil, err
				}
				lastURL, lastEnd = u, end
			}
			if key != nil {
				k := *key
				if !keyIV {
					binary.BigEndian.PutUint64(k.IV[8:], uint64(seq)) // the IV is the sequence number
				}
				s.Key = &k
			}
			m.Segments = append(m.Segments, s)
			if len(m.Segments) > maxSegments {
				return nil, unsupported("too many segments")
			}
			m.length += dur
			seq++
			dur, rng = 0, ""
		}
	}
	if len(m.Segments) == 0 {
		return nil, errors.New("media playlist without segments")
	}
	return m, nil
}

// Check reports what keeps a media playlist from being downloaded natively.
func (m *Media) Check() error {
	if !m.Ended {
		return unsupported("live stream")
	}
	return nil
}

// FMP4 reports whether the segments are fragmented MP4 (they join into an
// MP4 file) rather than MPEG-TS.
func (m *Media) FMP4() bool {
	if m.Map != nil {
		return true
	}
	p := strings.ToLower(m.Segments[0].URL)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	for _, ext := range []string{".m4s", ".mp4", ".m4a", ".m4v", ".cmfv", ".cmfa"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

// byteRange turns "length[@offset]" into "first-last". Without an offset the
// range starts at from (the byte after the previous range of the same file).
func byteRange(s, uri string, from int64) (string, int64, error) {
	n, o, hasO := strings.Cut(strings.Trim(strings.TrimSpace(s), `"`), "@")
	length, err := strconv.ParseInt(n, 10, 64)
	if err != nil || length <= 0 {
		return "", 0, fmt.Errorf("bad byte range %q", s)
	}
	start := from
	if hasO {
		if start, err = strconv.ParseInt(o, 10, 64); err != nil || start < 0 {
			return "", 0, fmt.Errorf("bad byte range %q", s)
		}
	} else if start < 0 {
		return "", 0, fmt.Errorf("byte range %q without an offset", s)
	}
	end := start + length - 1
	return fmt.Sprintf("%d-%d", start, end), end, nil
}

// attrs reads an attribute list: KEY=value,KEY="quoted, value",...
func attrs(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		k = strings.ToUpper(strings.TrimSpace(k))
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				v, rest = rest[1:], ""
			} else {
				v, rest = rest[1:1+end], rest[2+end:]
			}
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			v, rest, _ = strings.Cut(rest, ",")
		}
		out[k] = strings.TrimSpace(v)
		s = rest
	}
	return out
}

// Pick chooses the variant of a master playlist closest to the wanted height
// and bandwidth (0 = don't care); with neither, the best one.
func (m *Master) Pick(height, bandwidth int) Variant {
	best, score := m.Variants[0], -1.0
	for _, v := range m.Variants {
		var s float64
		switch {
		case height == 0 && bandwidth == 0:
			s = float64(v.Bandwidth) + float64(v.Height)*1e9
		default:
			s = 1e12
			if height > 0 {
				s -= float64(abs(v.Height-height)) * 1e9
			}
			if bandwidth > 0 {
				s -= float64(abs(v.Bandwidth - bandwidth))
			}
		}
		if s > score {
			best, score = v, s
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
