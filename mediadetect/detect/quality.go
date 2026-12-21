package detect

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
)

var stdHeights = map[int]bool{144: true, 240: true, 360: true, 480: true, 540: true, 576: true, 720: true, 1080: true, 1440: true, 2160: true, 4320: true}

var (
	pRe   = regexp.MustCompile(`(?i)(?:^|[^0-9a-z])(\d{3,4})p(?:[^a-z0-9]|$)`) // "-720p.mp4", "_1080p_"
	segRe = regexp.MustCompile(`/(\d{3,4})/`)                                  // "/720/file.mp4"
)

// QualityFromURL guesses a video height from the URL path, or returns 0.
// Only standard heights count, so ids and years in a path are not mistaken for one.
func QualityFromURL(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	for _, re := range []*regexp.Regexp{pRe, segRe} {
		for _, m := range re.FindAllStringSubmatch(u.Path, -1) {
			if n, _ := strconv.Atoi(m[1]); stdHeights[n] {
				return n
			}
		}
	}
	return 0
}

// inferQualities labels plain "original" video links whose URL reveals the quality.
func inferQualities(items []MediaItem) {
	for i := range items {
		if items[i].Kind != KindVideo {
			continue
		}
		for j := range items[i].Variants {
			v := &items[i].Variants[j]
			if v.Height != 0 || (v.Label != "original" && v.Label != "") || (v.Protocol != "http" && v.Protocol != "") {
				continue
			}
			if h := QualityFromURL(v.URL); h > 0 {
				v.Height, v.Label = h, fmt.Sprintf("%dp", h)
			}
		}
	}
}
