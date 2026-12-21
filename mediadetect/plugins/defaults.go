// Package plugins holds the built-in detectors. Nothing registers itself:
// the host chooses what to run.
package plugins

import "mediadetect/detect"

// Defaults returns the built-in detectors, ready for detect.NewScanner(client, plugins.Defaults()...).
func Defaults() []detect.Detector {
	return []detect.Detector{HLS{}, DASH{}, Sniffed{}, HTMLTags{}, Direct{}, YtDlp{}}
}
