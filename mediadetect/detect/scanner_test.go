package detect

import (
	"context"
	"net/url"
	"testing"
)

type stub struct{ items []MediaItem }

func (stub) Name() string  { return "stub" }
func (stub) Priority() int { return 1 }
func (s stub) Detect(ctx context.Context, p *Page, c *Client) ([]MediaItem, error) {
	return s.items, nil
}

func TestScanPageTitlesAndDedupe(t *testing.T) {
	u, _ := url.Parse("https://x.example/")
	page := &Page{URL: u, Body: []byte("<html><title> My &amp;\n Video </title>")}
	s := NewScanner(nil,
		stub{[]MediaItem{{Kind: KindVideo, Variants: []Variant{{URL: "a"}, {URL: "b"}}}, {Kind: KindImage, Variants: []Variant{{URL: "i"}}}}},
		stub{[]MediaItem{{Kind: KindVideo, Variants: []Variant{{URL: "a"}}}}}, // duplicate of "a": dropped
	)
	items, err := s.ScanPage(context.Background(), page)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || len(items[0].Variants) != 2 {
		t.Fatalf("dedupe failed: %+v", items)
	}
	if items[0].Title != "My & Video" || items[1].Title != "" {
		t.Fatalf("titles: video=%q image=%q", items[0].Title, items[1].Title)
	}
}
