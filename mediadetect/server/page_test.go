package server

import "testing"

// The page a download came from reaches the window without its query or fragment.
func TestPageOnly(t *testing.T) {
	for in, want := range map[string]string{
		"https://site.example/watch/1?token=secret&x=1#t=5": "https://site.example/watch/1",
		"http://127.0.0.1:47200/page":                       "http://127.0.0.1:47200/page",
		"https://cdn.example/v.mp4?Signature=abc":           "https://cdn.example/v.mp4",
		"":                 "",
		"file:///C:/x.mp4": "",
		"not a url":        "",
	} {
		if got := pageOnly(in); got != want {
			t.Errorf("pageOnly(%q) = %q, want %q", in, got, want)
		}
	}
}
