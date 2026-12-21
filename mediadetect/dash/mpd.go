// Package dash reads MPEG-DASH manifests (.mpd): which qualities
// (Representations) a stream offers, and the list of segment URLs that make
// up one of them, so it can be downloaded without ffmpeg.
//
// Supported: static (on-demand) manifests with one Period, segments described
// by SegmentTemplate (with $Number$ or $Time$, with or without a
// SegmentTimeline), SegmentList, or a single file per Representation
// (SegmentBase or a bare BaseURL). Live manifests and several Periods
// (typically ad breaks) report ErrUnsupported, so the caller can hand the
// stream to ffmpeg instead. DRM-protected streams report ErrProtected.
package dash

import (
	"encoding/xml"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrUnsupported: the manifest is valid but uses something this package does not download.
	ErrUnsupported = errors.New("unsupported DASH manifest")
	// ErrProtected: the stream is encrypted with DRM and can't be saved.
	ErrProtected = errors.New("this stream is DRM-protected and can't be saved")
)

func unsupported(why string) error { return fmt.Errorf("%w: %s", ErrUnsupported, why) }

// ---------- the XML ----------

// MPD is a parsed manifest.
type MPD struct {
	XMLName  xml.Name `xml:"MPD"`
	Type     string   `xml:"type,attr"`
	Duration string   `xml:"mediaPresentationDuration,attr"`
	BaseURL  []string `xml:"BaseURL"`
	Periods  []period `xml:"Period"`
}

type period struct {
	ID       string     `xml:"id,attr"`
	Duration string     `xml:"duration,attr"`
	BaseURL  []string   `xml:"BaseURL"`
	Sets     []adaptSet `xml:"AdaptationSet"`
}

type adaptSet struct {
	ID          string       `xml:"id,attr"`
	MimeType    string       `xml:"mimeType,attr"`
	ContentType string       `xml:"contentType,attr"`
	Codecs      string       `xml:"codecs,attr"`
	Lang        string       `xml:"lang,attr"`
	Width       int          `xml:"width,attr"`
	Height      int          `xml:"height,attr"`
	FrameRate   string       `xml:"frameRate,attr"`
	BaseURL     []string     `xml:"BaseURL"`
	Protection  []struct{}   `xml:"ContentProtection"`
	Template    *segTemplate `xml:"SegmentTemplate"`
	List        *segList     `xml:"SegmentList"`
	Base        *segBase     `xml:"SegmentBase"`
	Reps        []rep        `xml:"Representation"`
}

type rep struct {
	ID         string       `xml:"id,attr"`
	Bandwidth  int          `xml:"bandwidth,attr"`
	Width      int          `xml:"width,attr"`
	Height     int          `xml:"height,attr"`
	FrameRate  string       `xml:"frameRate,attr"`
	Codecs     string       `xml:"codecs,attr"`
	MimeType   string       `xml:"mimeType,attr"`
	BaseURL    []string     `xml:"BaseURL"`
	Protection []struct{}   `xml:"ContentProtection"`
	Template   *segTemplate `xml:"SegmentTemplate"`
	List       *segList     `xml:"SegmentList"`
	Base       *segBase     `xml:"SegmentBase"`
}

type segTemplate struct {
	Media       string    `xml:"media,attr"`
	Init        string    `xml:"initialization,attr"`
	StartNumber *int64    `xml:"startNumber,attr"`
	Timescale   *int64    `xml:"timescale,attr"`
	Duration    *int64    `xml:"duration,attr"`
	PTO         *int64    `xml:"presentationTimeOffset,attr"`
	Timeline    *timeline `xml:"SegmentTimeline"`
}

type timeline struct {
	S []struct {
		T *int64 `xml:"t,attr"`
		D int64  `xml:"d,attr"`
		R int64  `xml:"r,attr"`
	} `xml:"S"`
}

type segList struct {
	Timescale *int64 `xml:"timescale,attr"`
	Duration  *int64 `xml:"duration,attr"`
	Init      *struct {
		SourceURL string `xml:"sourceURL,attr"`
		Range     string `xml:"range,attr"`
	} `xml:"Initialization"`
	URLs []struct {
		Media string `xml:"media,attr"`
		Range string `xml:"mediaRange,attr"`
	} `xml:"SegmentURL"`
}

type segBase struct {
	IndexRange string `xml:"indexRange,attr"`
}

// Parse reads a manifest.
func Parse(body []byte) (*MPD, error) {
	var m MPD
	if err := xml.Unmarshal(body, &m); err != nil {
		return nil, fmt.Errorf("not a DASH manifest: %w", err)
	}
	if len(m.Periods) == 0 {
		return nil, errors.New("not a DASH manifest: no Period")
	}
	return &m, nil
}

// Live reports a live (dynamic) manifest, which keeps changing.
func (m *MPD) Live() bool { return strings.EqualFold(m.Type, "dynamic") }

// Length is the presentation's duration, when the manifest gives it.
func (m *MPD) Length() (time.Duration, bool) {
	if d, ok := ParseDuration(m.Duration); ok {
		return d, true
	}
	var total time.Duration
	for _, p := range m.Periods {
		d, ok := ParseDuration(p.Duration)
		if !ok {
			return 0, false
		}
		total += d
	}
	return total, total > 0
}

// ---------- representations ----------

// Rep describes one quality of the stream.
type Rep struct {
	ID        string
	Kind      string // "video", "audio" or "text"
	MimeType  string // "video/mp4"
	Codecs    string // "avc1.640028"
	Bandwidth int    // bits per second
	Width     int
	Height    int
	FPS       float64
	Lang      string
	Protected bool // DRM
}

// Reps lists the Representations of the first Period.
func (m *MPD) Reps() []Rep {
	var out []Rep
	for _, s := range m.Periods[0].Sets {
		for _, r := range s.Reps {
			out = append(out, describe(s, r))
		}
	}
	return out
}

func describe(s adaptSet, r rep) Rep {
	x := Rep{
		ID: r.ID, MimeType: or(r.MimeType, s.MimeType), Codecs: or(r.Codecs, s.Codecs),
		Bandwidth: r.Bandwidth, Width: orInt(r.Width, s.Width), Height: orInt(r.Height, s.Height),
		FPS: frameRate(or(r.FrameRate, s.FrameRate)), Lang: s.Lang,
		Protected: len(s.Protection) > 0 || len(r.Protection) > 0,
	}
	switch {
	case strings.HasPrefix(x.MimeType, "video/") || s.ContentType == "video" || x.Height > 0:
		x.Kind = "video"
	case strings.HasPrefix(x.MimeType, "audio/") || s.ContentType == "audio":
		x.Kind = "audio"
	default:
		x.Kind = "text"
	}
	return x
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func orInt(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

func frameRate(s string) float64 {
	if a, b, ok := strings.Cut(s, "/"); ok {
		n, _ := strconv.ParseFloat(a, 64)
		d, _ := strconv.ParseFloat(b, 64)
		if d > 0 {
			return n / d
		}
		return 0
	}
	f, _ := strconv.ParseFloat(s, 64)
	return f
}

// ---------- segments ----------

// Segment is one piece to download: a URL, and a byte range of it when set
// ("0-1023", as in an HTTP Range header).
type Segment struct {
	URL   string
	Range string
}

// Plan is how to download one Representation. Either Single is set (the
// whole Representation is one file, to be fetched like any other), or Init
// (may be empty) and Media list the segments, to be joined in order.
type Plan struct {
	Single *Segment
	Init   *Segment
	Media  []Segment
}

// Segments returns the download plan for Representation repID. manifestURL
// is the address the manifest was read from (after redirects); relative
// addresses in it are resolved against it.
func (m *MPD) Segments(manifestURL *url.URL, repID string) (Plan, error) {
	if m.Live() {
		return Plan{}, unsupported("live stream")
	}
	if len(m.Periods) != 1 {
		return Plan{}, unsupported(fmt.Sprintf("%d periods", len(m.Periods)))
	}
	p := m.Periods[0]
	for _, s := range p.Sets {
		for _, r := range s.Reps {
			if r.ID != repID {
				continue
			}
			if len(s.Protection) > 0 || len(r.Protection) > 0 {
				return Plan{}, ErrProtected
			}
			base, err := resolveBase(manifestURL, m.BaseURL, p.BaseURL, s.BaseURL, r.BaseURL)
			if err != nil {
				return Plan{}, err
			}
			length, _ := m.periodLength(p)
			switch {
			case r.Template != nil || s.Template != nil:
				return templatePlan(base, mergeTemplate(s.Template, r.Template), r, length)
			case r.List != nil || s.List != nil:
				l := r.List
				if l == nil {
					l = s.List
				}
				return listPlan(base, l)
			default: // SegmentBase, or just a BaseURL: one file
				return Plan{Single: &Segment{URL: base.String()}}, nil
			}
		}
	}
	return Plan{}, fmt.Errorf("the manifest has no representation %q", repID)
}

func (m *MPD) periodLength(p period) (time.Duration, bool) {
	if d, ok := ParseDuration(p.Duration); ok {
		return d, true
	}
	return ParseDuration(m.Duration)
}

func resolveBase(u *url.URL, levels ...[]string) (*url.URL, error) {
	base := u
	for _, l := range levels {
		if len(l) == 0 || strings.TrimSpace(l[0]) == "" {
			continue
		}
		next, err := base.Parse(strings.TrimSpace(l[0]))
		if err != nil {
			return nil, fmt.Errorf("bad BaseURL %q: %w", l[0], err)
		}
		base = next
	}
	return base, nil
}

// mergeTemplate applies a Representation's SegmentTemplate over its
// AdaptationSet's: attributes it sets win, the rest are inherited.
func mergeTemplate(parent, child *segTemplate) *segTemplate {
	if parent == nil {
		return child
	}
	if child == nil {
		return parent
	}
	t := *parent
	if child.Media != "" {
		t.Media = child.Media
	}
	if child.Init != "" {
		t.Init = child.Init
	}
	if child.StartNumber != nil {
		t.StartNumber = child.StartNumber
	}
	if child.Timescale != nil {
		t.Timescale = child.Timescale
	}
	if child.Duration != nil {
		t.Duration = child.Duration
	}
	if child.PTO != nil {
		t.PTO = child.PTO
	}
	if child.Timeline != nil {
		t.Timeline = child.Timeline
	}
	return &t
}

var tmplVar = regexp.MustCompile(`\$(RepresentationID|Number|Time|Bandwidth)(?:%0(\d+)d)?\$`)

// expand fills in a SegmentTemplate address.
func expand(tmpl string, r rep, number, t int64) string {
	out := tmplVar.ReplaceAllStringFunc(tmpl, func(m string) string {
		sub := tmplVar.FindStringSubmatch(m)
		var v string
		switch sub[1] {
		case "RepresentationID":
			return r.ID
		case "Number":
			v = strconv.FormatInt(number, 10)
		case "Time":
			v = strconv.FormatInt(t, 10)
		case "Bandwidth":
			v = strconv.Itoa(r.Bandwidth)
		}
		if w, _ := strconv.Atoi(sub[2]); w > len(v) {
			v = strings.Repeat("0", w-len(v)) + v
		}
		return v
	})
	return strings.ReplaceAll(out, "$$", "$")
}

// maxSegments guards against a manifest that would expand to an absurd list.
const maxSegments = 200_000

func templatePlan(base *url.URL, t *segTemplate, r rep, length time.Duration) (Plan, error) {
	if t.Media == "" {
		return Plan{}, unsupported("SegmentTemplate without media")
	}
	ref := func(s string) (Segment, error) {
		u, err := base.Parse(s)
		if err != nil {
			return Segment{}, err
		}
		return Segment{URL: u.String()}, nil
	}
	var plan Plan
	if t.Init != "" {
		s, err := ref(expand(t.Init, r, 0, 0))
		if err != nil {
			return Plan{}, err
		}
		plan.Init = &s
	}
	timescale := int64(1)
	if t.Timescale != nil && *t.Timescale > 0 {
		timescale = *t.Timescale
	}
	number := int64(1)
	if t.StartNumber != nil {
		number = *t.StartNumber
	}
	add := func(n, tm int64) error {
		if len(plan.Media) >= maxSegments {
			return unsupported("too many segments")
		}
		s, err := ref(expand(t.Media, r, n, tm))
		if err != nil {
			return err
		}
		plan.Media = append(plan.Media, s)
		return nil
	}

	switch {
	case t.Timeline != nil && len(t.Timeline.S) > 0:
		var tm int64
		if t.PTO != nil {
			tm = *t.PTO
		}
		end := int64(-1) // the period's end, in timescale units, for r="-1"
		if length > 0 {
			end = tm + int64(math.Round(length.Seconds()*float64(timescale)))
		}
		for i, s := range t.Timeline.S {
			if s.T != nil {
				tm = *s.T
			}
			if s.D <= 0 {
				return Plan{}, unsupported("timeline entry without a duration")
			}
			repeat := s.R
			if repeat < 0 {
				// Repeat until the next entry's start, or the end of the period.
				stop := end
				if i+1 < len(t.Timeline.S) && t.Timeline.S[i+1].T != nil {
					stop = *t.Timeline.S[i+1].T
				}
				if stop < 0 {
					return Plan{}, unsupported("open-ended timeline")
				}
				repeat = (stop-tm+s.D-1)/s.D - 1
			}
			for k := int64(0); k <= repeat; k++ {
				if err := add(number, tm); err != nil {
					return Plan{}, err
				}
				tm += s.D
				number++
			}
		}
	case t.Duration != nil && *t.Duration > 0:
		if length <= 0 {
			return Plan{}, unsupported("no duration to count segments with")
		}
		count := int64(math.Ceil(length.Seconds() * float64(timescale) / float64(*t.Duration)))
		var tm int64
		for k := int64(0); k < count; k++ {
			if err := add(number+k, tm); err != nil {
				return Plan{}, err
			}
			tm += *t.Duration
		}
	default:
		return Plan{}, unsupported("SegmentTemplate without duration or timeline")
	}
	return plan, nil
}

func listPlan(base *url.URL, l *segList) (Plan, error) {
	ref := func(s, rng string) (Segment, error) {
		u := base
		if s != "" {
			var err error
			if u, err = base.Parse(s); err != nil {
				return Segment{}, err
			}
		}
		return Segment{URL: u.String(), Range: rng}, nil
	}
	var plan Plan
	if l.Init != nil {
		s, err := ref(l.Init.SourceURL, l.Init.Range)
		if err != nil {
			return Plan{}, err
		}
		plan.Init = &s
	}
	for _, su := range l.URLs {
		s, err := ref(su.Media, su.Range)
		if err != nil {
			return Plan{}, err
		}
		plan.Media = append(plan.Media, s)
	}
	if len(plan.Media) == 0 {
		return Plan{}, unsupported("empty SegmentList")
	}
	return plan, nil
}

// ---------- durations ----------

var isoDur = regexp.MustCompile(`^P(?:(\d+(?:\.\d+)?)D)?(?:T(?:(\d+(?:\.\d+)?)H)?(?:(\d+(?:\.\d+)?)M)?(?:(\d+(?:\.\d+)?)S)?)?$`)

// ParseDuration reads an ISO 8601 duration as DASH uses it ("PT1H2M3.5S").
func ParseDuration(s string) (time.Duration, bool) {
	m := isoDur.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return 0, false
	}
	var secs float64
	for i, mult := range []float64{86400, 3600, 60, 1} {
		if m[i+1] != "" {
			f, _ := strconv.ParseFloat(m[i+1], 64)
			secs += f * mult
		}
	}
	return time.Duration(secs * float64(time.Second)), secs > 0
}

// ShortCodec names a codec string the way the rest of the app does:
// "avc1.640028" is "h264", "mp4a.40.2" is "aac".
func ShortCodec(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	if i := strings.IndexByte(c, ','); i >= 0 {
		c = c[:i] // "avc1.4d401f,mp4a.40.2": the first is the video
	}
	switch {
	case strings.HasPrefix(c, "avc1"), strings.HasPrefix(c, "avc3"):
		return "h264"
	case strings.HasPrefix(c, "vp09"), strings.HasPrefix(c, "vp9"):
		return "vp9"
	case strings.HasPrefix(c, "av01"):
		return "av1"
	case strings.HasPrefix(c, "hev1"), strings.HasPrefix(c, "hvc1"):
		return "h265"
	case strings.HasPrefix(c, "mp4a"):
		return "aac"
	case c == "ec-3":
		return "eac3"
	case c == "ac-3":
		return "ac3"
	}
	if i := strings.IndexByte(c, '.'); i > 0 {
		c = c[:i]
	}
	return c
}
