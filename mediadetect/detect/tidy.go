package detect

import (
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

type TidyOptions struct {
	KeepImages bool // show page images even when video/audio was found
}

type TidyResult struct {
	Items        []MediaItem
	HiddenImages int
}

// Tidy turns raw detector output into something a human (or UI) can choose from:
// one row per quality, duplicates folded into Variant.Alts, images deduped and
// collapsed into a single item, and ordered video -> audio -> images.
func Tidy(items []MediaItem, o TidyOptions) TidyResult {
	var out []MediaItem
	var images []Variant
	seenImg := map[string]bool{}
	hasAV := false

	for _, it := range mergeSameTitle(items) {
		if it.Kind == KindImage && !it.Picked {
			for _, v := range it.Variants {
				k := stripQuery(v.URL)
				if !seenImg[k] {
					seenImg[k] = true
					images = append(images, v)
				}
			}
			continue
		}
		hasAV = hasAV || it.Kind != KindImage
		out = append(out, tidyItem(it))
	}

	sort.SliceStable(out, func(i, j int) bool { return kindRank(out[i].Kind) < kindRank(out[j].Kind) })

	res := TidyResult{Items: out}
	if len(images) > 0 {
		if hasAV && !o.KeepImages {
			res.HiddenImages = len(images)
		} else {
			res.Items = append(res.Items, MediaItem{Kind: KindImage, Source: "page", Variants: images})
		}
	}
	return res
}

func tidyItem(it MediaItem) MediaItem {
	groups := map[string][]Variant{}
	var order []string
	for _, v := range it.Variants {
		k := groupKey(it.Kind, v)
		if _, ok := groups[k]; !ok {
			order = append(order, k)
		}
		groups[k] = append(groups[k], v)
	}

	var vs []Variant
	for _, k := range order {
		g := groups[k]
		sort.SliceStable(g, func(i, j int) bool { return rank(g[i]) < rank(g[j]) })
		best := g[0]
		best.Alts = altsOf(best, g[1:])
		vs = append(vs, best)
	}

	sort.SliceStable(vs, func(i, j int) bool {
		a, b := vs[i], vs[j]
		if it.Kind == KindAudio {
			return a.Bitrate > b.Bitrate
		}
		if a.Height != b.Height {
			return a.Height > b.Height
		}
		return a.FPS > b.FPS
	})
	it.Variants = vs
	return it
}

func groupKey(k Kind, v Variant) string {
	switch k {
	case KindVideo:
		if v.Label == "original" || v.Label == "" {
			return v.URL // quality unknown: distinct files are distinct rows
		}
		if v.VideoOnly {
			return v.Label + "|v"
		}
		return v.Label + "|av"
	case KindAudio:
		// same container + bitrate within ~5 kbps = same track (e.g. normal vs DRC copies)
		return v.Lang + "|" + v.Format + "|" + strconv.Itoa(int(math.Round(float64(v.Bitrate)/1000/5)))
	}
	return v.URL
}

var (
	protoRank = map[string]int{"http": 0, "hls": 1, "dash": 2}
	codecRank = map[string]int{"h264": 0, "aac": 0, "vp9": 1, "opus": 1, "av1": 2}
)

// rank: lower is better. Prefer direct HTTP, then widely-playable codecs, then mp4.
func rank(v Variant) int {
	p, ok := protoRank[v.Protocol]
	if !ok {
		p = 3
	}
	c, ok := codecRank[v.Codec]
	if !ok {
		c = 3
	}
	f := 1
	if v.Format == "mp4" || v.Format == "m4a" {
		f = 0
	}
	penalty := 0
	if strings.Contains(v.ID, "drc") || strings.Contains(v.URL, "drc%3D1") {
		penalty = 1000 // dynamic-range-compressed copy: prefer the untouched original
	}
	return penalty + p*100 + c*10 + f
}

// altName describes how a variant differs from its siblings: its protocol if
// it is not plain HTTP, otherwise "codec container".
func altName(v Variant) string {
	if v.Protocol != "http" && v.Protocol != "" {
		return v.Protocol
	}
	return strings.TrimSpace(v.Codec + " " + v.Format)
}

// altsOf lists distinct alternatives, leaving out anything identical to the chosen variant.
func altsOf(best Variant, rest []Variant) []string {
	var out []string
	seen := map[string]bool{altName(best): true}
	for _, v := range rest {
		if s := altName(v); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func kindRank(k Kind) int {
	switch k {
	case KindVideo:
		return 0
	case KindAudio:
		return 1
	}
	return 2
}

func stripQuery(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.RawQuery, u.Fragment = "", ""
	return u.String()
}

// mergeSameTitle folds video (or audio) items with the same title into one, so
// several plugins finding the same video's qualities produce one table, not many.
func mergeSameTitle(items []MediaItem) []MediaItem {
	var out []MediaItem
	idx := map[string]int{}
	for _, it := range items {
		if it.Kind == KindImage || it.Picked {
			out = append(out, it)
			continue
		}
		key := string(it.Kind) + "|" + it.Title
		if i, ok := idx[key]; ok {
			out[i].Variants = append(out[i].Variants, it.Variants...)
			if !hasSource(out[i].Source, it.Source) {
				out[i].Source += "+" + it.Source
			}
			continue
		}
		idx[key] = len(out)
		it.Variants = append([]Variant(nil), it.Variants...) // don't alias the caller's slice
		out = append(out, it)
	}
	return out
}

func hasSource(joined, name string) bool {
	for _, s := range strings.Split(joined, "+") {
		if s == name {
			return true
		}
	}
	return false
}
