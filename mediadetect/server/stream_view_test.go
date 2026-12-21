package server

import (
	"math"
	"testing"
	"time"

	"mediadetect/detect"
)

func TestStreamProgressView(t *testing.T) {
	j := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "hls"}}}
	j.Start("video")
	j.TotalEstimated(true) // what the stream fetchers say

	j.Update(1000, 0) // ffmpeg running, no estimate yet
	if v := j.view(); !v.Indeterminate || v.Estimated || v.Percent != 0 {
		t.Fatalf("before an estimate: %+v", v)
	}
	j.Update(250, 1000)
	v := j.view()
	if v.Indeterminate || !v.Estimated || v.Percent != 25 || v.OverallTotal != 1000 {
		t.Fatalf("with an estimate: %+v", v)
	}

	// A plain file's size is known, not estimated; nor is a stream that turned
	// out to be one file (the fetcher says so).
	h := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "dash"}}}
	h.Start("video")
	h.TotalEstimated(false)
	h.Update(250, 1000)
	if v := h.view(); v.Estimated {
		t.Fatalf("single-file stream: %+v", v)
	}
	f := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "http"}}}
	f.Start("video")
	f.Update(250, 1000)
	if v := f.view(); v.Estimated || v.Percent != 25 {
		t.Fatalf("plain file: %+v", v)
	}
}

// A download that arrives in bursts (as HLS segments do) keeps a time left
// close to the true one, even though the shown speed jumps.
func TestTimeLeftIsSteadyWhenBursty(t *testing.T) {
	j := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "http"}}}
	j.Start("video")
	const total, pace = 10_000_000, 100_000 // bytes, bytes per second
	now := time.Unix(1000, 0)
	var done int64
	for i := 0; i < 240; i++ { // 60 s in 250 ms ticks: 400 KB every 4 s, nothing in between
		if i%16 == 0 {
			done += 4 * pace
		}
		j.Update(done, total)
		now = now.Add(250 * time.Millisecond)
		j.sample(now)
		if i < 40 {
			continue // let it see a few bursts first
		}
		eta := j.view().ETA
		want := float64(total-done) / pace
		if float64(eta) < want*0.6 || float64(eta) > want*1.5 {
			t.Fatalf("at %.1f s: time left %d s, true %.0f s", float64(i+1)/4, eta, want)
		}
	}
}

func TestRetryNoticeShowsWhileWaiting(t *testing.T) {
	j := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "http"}}}
	j.retryNotice(30*time.Second, "the server is busy")
	if n := j.view().Notice; n != "The server is busy. Trying again in 30 s." {
		t.Fatalf("notice %q", n)
	}
	j.retryNotice(time.Millisecond, "the connection dropped")
	time.Sleep(5 * time.Millisecond)
	if n := j.view().Notice; n != "" {
		t.Fatalf("notice %q after the wait", n)
	}
	for d, want := range map[time.Duration]string{500 * time.Millisecond: "a moment", 4 * time.Second: "4 s", 5 * time.Minute: "5 min"} {
		if got := humanWait(d); got != want {
			t.Errorf("humanWait(%v) = %q, want %q", d, got, want)
		}
	}
}

// A video with a separate audio track is one row step: the download reports
// the two together (download.Run), with an estimated total while the audio's
// size is not known, and a paused row keeps its percentage.
func TestViewShowsVideoAndAudioAsOneFile(t *testing.T) {
	j := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "hls"}, {Protocol: "hls"}}}
	v := j.view()
	if v.Parts != 1 || v.Part != 0 {
		t.Fatalf("queued: part %d of %d, want 0 of 1", v.Part, v.Parts)
	}
	j.Start("video")
	j.TotalEstimated(true)
	j.Update(250, 1000)
	v = j.view()
	if v.Parts != 1 || v.Part != 1 || v.Role != "video" {
		t.Fatalf("running: part %d of %d (%s), want 1 of 1 (video)", v.Part, v.Parts, v.Role)
	}
	if v.OverallTotal != 1000 || v.Percent != 25 || !v.Estimated || v.Indeterminate {
		t.Fatalf("running: total %d, percent %v, estimated %v, indeterminate %v", v.OverallTotal, v.Percent, v.Estimated, v.Indeterminate)
	}
	j.Finish() // what a pause does
	j.mu.Lock()
	j.state = statePaused
	j.mu.Unlock()
	v = j.view()
	if v.OverallTotal != 1000 || v.Percent != 25 {
		t.Fatalf("paused: total %d, percent %v", v.OverallTotal, v.Percent)
	}
}

// Paused in a part whose size was never known: no made-up percentage.
func TestViewPausedInUnsizedPart(t *testing.T) {
	j := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "http"}}}
	j.Start("video")
	j.Update(500, 0)
	j.Finish()
	j.mu.Lock()
	j.state = statePaused
	j.mu.Unlock()
	if v := j.view(); v.OverallTotal != 0 || v.Percent != 0 {
		t.Fatalf("total %d, percent %v", v.OverallTotal, v.Percent)
	}
}

// Data that arrives in bursts (2 MB once a second, nothing in between) shows a
// steady speed near 2 MB/s, not one that drops towards zero between bursts.
func TestSpeedIsSteadyForBurstyData(t *testing.T) {
	j := &job{state: stateRunning, parts: []detect.Variant{{Protocol: "http"}}}
	j.Start("video")
	t0 := time.Now()
	var done int64
	lo, hi := 1e18, 0.0
	for tick := 0; tick < 40; tick++ { // 10 s of 250 ms ticks
		if tick%4 == 0 {
			done += 2 << 20
			j.Update(done, 0)
		}
		j.sample(t0.Add(time.Duration(tick) * 250 * time.Millisecond))
		if tick >= 16 { // after the window filled
			lo, hi = math.Min(lo, j.speed), math.Max(hi, j.speed)
		}
	}
	const want = 2 << 20
	if lo < want*0.75 || hi > want*1.4 {
		t.Fatalf("speed swung between %.0f and %.0f, want about %d", lo, hi, want)
	}
}
