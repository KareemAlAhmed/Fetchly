package download

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"mediadetect/detect"
)

// RequestFrom builds a Request from one row, or from a video row plus an audio row.
func RequestFrom(sel ...detect.Choice) (Request, error) {
	switch len(sel) {
	case 1:
		c := sel[0]
		return Request{Title: c.Item.Title, Kind: c.Item.Kind, Parts: []detect.Variant{c.Variant}, Source: c.Item.Source}, nil
	case 2:
		v, a := sel[0], sel[1]
		if v.Item.Kind == detect.KindAudio {
			v, a = a, v
		}
		if v.Item.Kind != detect.KindVideo || a.Item.Kind != detect.KindAudio {
			return Request{}, errors.New("a pair must be one video row and one audio row")
		}
		return Request{Title: v.Item.Title, Kind: detect.KindVideo, Parts: []detect.Variant{v.Variant, a.Variant}, Source: v.Item.Source}, nil
	}
	return Request{}, errors.New("choose one row, or one video row plus one audio row")
}

// Plan resolves a user's selection against the numbered listing (detect.Flatten):
// "best", "3", or "1+8". If a video-only row is chosen alone, a compatible audio
// row is added automatically. notes explains anything Plan decided on its own.
func Plan(choices []detect.Choice, spec string) (req Request, notes []string, err error) {
	spec = strings.ToLower(strings.TrimSpace(spec))
	var sel []detect.Choice

	if spec == "best" {
		c := firstOf(choices, detect.KindVideo)
		if c == nil {
			c = firstOf(choices, detect.KindAudio)
		}
		if c == nil && len(choices) > 0 {
			c = &choices[0]
		}
		if c == nil {
			return Request{}, nil, errors.New("nothing to download")
		}
		sel = []detect.Choice{*c}
	} else {
		for _, f := range strings.FieldsFunc(spec, func(r rune) bool { return r == '+' || r == ',' || r == ' ' }) {
			n, err := strconv.Atoi(f)
			if err != nil {
				return Request{}, nil, fmt.Errorf("%q is not a row number", f)
			}
			if n < 1 || n > len(choices) {
				return Request{}, nil, fmt.Errorf("there is no row %d (rows are 1-%d)", n, len(choices))
			}
			sel = append(sel, choices[n-1])
		}
	}
	if len(sel) == 0 {
		return Request{}, nil, errors.New("empty selection")
	}

	var vid, aud *detect.Choice
	for i := range sel {
		switch sel[i].Item.Kind {
		case detect.KindVideo:
			if vid != nil {
				return Request{}, nil, errors.New("pick at most one video row")
			}
			vid = &sel[i]
		case detect.KindAudio:
			if aud != nil {
				return Request{}, nil, errors.New("pick at most one audio row")
			}
			aud = &sel[i]
		default:
			if len(sel) != 1 {
				return Request{}, nil, errors.New("images and files can't be combined with other rows")
			}
			r, err := RequestFrom(sel[0])
			return r, nil, err
		}
	}

	if vid != nil && aud == nil && vid.Variant.VideoOnly {
		if a := pickAudio(choices, vid.Variant.Codec); a != nil {
			aud = a
			notes = append(notes, fmt.Sprintf("row %d has no audio; adding row %d (%s %s %s)", vid.N, a.N, a.Variant.Label, a.Variant.Codec, a.Variant.Format))
		} else {
			notes = append(notes, "warning: this row has no audio and no audio row was found")
		}
	}
	switch {
	case vid != nil && aud != nil:
		req, err = RequestFrom(*vid, *aud)
	case vid != nil:
		req, err = RequestFrom(*vid)
	default:
		req, err = RequestFrom(*aud)
	}
	return req, notes, err
}

func firstOf(cs []detect.Choice, k detect.Kind) *detect.Choice {
	for i := range cs {
		if cs[i].Item.Kind == k {
			c := cs[i]
			return &c
		}
	}
	return nil
}

// pickAudio prefers AAC for H.264-style video (so the result is a plain MP4) and
// Opus for VP9, then the highest bitrate among those.
func pickAudio(cs []detect.Choice, vcodec string) *detect.Choice {
	want := "aac"
	if vcodec == "vp9" {
		want = "opus"
	}
	var best, bestAny *detect.Choice
	for i := range cs {
		c := &cs[i]
		if c.Item.Kind != detect.KindAudio {
			continue
		}
		if bestAny == nil || c.Variant.Bitrate > bestAny.Variant.Bitrate {
			bestAny = c
		}
		if c.Variant.Codec == want && (best == nil || c.Variant.Bitrate > best.Variant.Bitrate) {
			best = c
		}
	}
	if best == nil {
		best = bestAny
	}
	if best == nil {
		return nil
	}
	cp := *best
	return &cp
}
