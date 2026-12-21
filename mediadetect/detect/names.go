package detect

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// ---------- names: a video's name, or the page's when it has none worth keeping ----------

var (
	ogTitleRe  = regexp.MustCompile(`(?is)<meta\s[^>]*(?:property|name)\s*=\s*["'](?:og:title|twitter:title)["'][^>]*>`)
	contentRe  = regexp.MustCompile(`(?is)\scontent\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	nameSepsRe = regexp.MustCompile(`\s+(?:\||-|–|—|::|·)\s+`)
)

// bestPageTitle is the page's title, for naming what was found on it: the browser
// tab's (current even on pages that change without reloading), else og:title (the
// video's own, without the site's name), else <title>. The site's name at the end
// ("My clip - Vimeo") is dropped.
func bestPageTitle(p *Page) string {
	t := clean(p.Title)
	if t == "" {
		t = metaTitle(p.Body)
	}
	if t == "" {
		t = pageTitle(p.Body)
	}
	if p.URL != nil {
		t = dropSiteName(t, p.URL)
	}
	return t
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func metaTitle(body []byte) string {
	tag := ogTitleRe.Find(body)
	if tag == nil {
		return ""
	}
	m := contentRe.FindSubmatch(tag)
	if m == nil {
		return ""
	}
	v := string(m[1])
	if v == "" {
		v = string(m[2])
	}
	return clean(html.UnescapeString(v))
}

// dropSiteName removes a last " - Site" / " | Site" part that names the site the page is on.
func dropSiteName(t string, u *url.URL) string {
	site := siteLabel(u.Hostname())
	if site == "" {
		return t
	}
	for {
		locs := nameSepsRe.FindAllStringIndex(t, -1)
		if len(locs) == 0 {
			return t
		}
		last := locs[len(locs)-1]
		tail := t[last[1]:]
		if last[0] == 0 || len(tail) > 40 || !strings.Contains(squash(tail), site) {
			return t
		}
		t = strings.TrimSpace(t[:last[0]])
	}
}

// siteLabel is the name in a host: "player.vimeo.com" -> "vimeo", "www.bbc.co.uk" -> "bbc".
func siteLabel(host string) string {
	parts := strings.Split(strings.ToLower(host), ".")
	if len(parts) < 2 {
		return ""
	}
	i := len(parts) - 2
	if i > 0 && len(parts[i]) <= 3 && len(parts[len(parts)-1]) == 2 {
		switch parts[i] {
		case "co", "com", "org", "net", "gov", "ac", "edu", "ne", "or":
			i-- // a country's second level: co.uk, com.eg
		}
	}
	if len(parts[i]) < 3 {
		return ""
	}
	return parts[i]
}

// squash lowercases s and keeps only its letters and digits ("Daily Motion" -> "dailymotion").
func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

var genericNames = map[string]bool{
	"videoplayback": true, "index": true, "master": true, "playlist": true, "manifest": true, "video": true,
	"audio": true, "media": true, "chunklist": true, "stream": true, "file": true, "download": true, "play": true,
	"embed": true, "source": true, "output": true, "default": true, "hls": true, "dash": true, "init": true,
	"main": true, "original": true, "untitled": true, "mp4": true, "m3u8": true, "mpd": true, "webm": true,
	"segment": true, "seg": true, "frag": true, "fragment": true, "track": true, "clip": true, "movie": true,
	"high": true, "low": true, "medium": true, "hd": true, "sd": true, "uhd": true, "auto": true, "get": true,
	"watch": true, "player": true, "content": true, "data": true, "blob": true, "temp": true, "tmp": true,
}

// MeaninglessName says whether a name tells a person nothing: empty, a generic word
// ("videoplayback", "master", "index_720"), a number, or an id ("dQw4w9WgXcQ",
// "a8f7d9e2b1", "f3a9c1d2-77b0-4e1a"). Such files are better named after their page.
func MeaninglessName(name string) bool {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexByte(name, '.'); i > 0 && len(name)-i <= 5 && !strings.ContainsRune(name[i:], ' ') {
		name = name[:i] // "master.m3u8" -> "master"
	}
	tokens := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, tok := range tokens {
		if meaningfulToken(tok) {
			return false
		}
	}
	return true
}

// meaningfulToken: a word a person would write. An id mixes letters and digits, or
// changes case at random; a generic word or a number is not a name.
func meaningfulToken(tok string) bool {
	letters, digits := 0, 0
	for _, r := range tok {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		}
	}
	if letters == 0 || genericNames[strings.ToLower(tok)] {
		return false
	}
	if digits > 0 && len([]rune(tok)) >= 8 {
		return false // "a8f7d9e2b1", "aqbzkd12"
	}
	// Some run of 3+ letters written as a word: "clip", "CLIP", "Clip", or a script
	// without case (Arabic). Not "fLmQ", "dQw".
	for _, run := range strings.FieldsFunc(tok, func(r rune) bool { return !unicode.IsLetter(r) }) {
		rs := []rune(run)
		if len(rs) < 3 || genericNames[strings.ToLower(run)] {
			continue
		}
		upperAfterFirst, lower := false, false
		for i, r := range rs {
			if unicode.IsLower(r) {
				lower = true
			}
			if i > 0 && unicode.IsUpper(r) {
				upperAfterFirst = true
			}
		}
		if !(upperAfterFirst && lower) && !isHexish(run) {
			return true
		}
	}
	return false
}

// isHexish: letters a-f only ("cafe" is a word, but "fbeadc" in an id is not): runs of
// 5+ hex letters with no vowel other than a/e are treated as part of an id.
func isHexish(run string) bool {
	if len(run) < 5 {
		return false
	}
	for _, r := range strings.ToLower(run) {
		if r < 'a' || r > 'f' {
			return false
		}
	}
	return true
}
