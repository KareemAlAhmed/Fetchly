package server

import (
	"strings"
	"testing"
	"time"
)

func TestRowSaysWhenNoDataArrives(t *testing.T) {
	j := &job{state: stateRunning}
	j.Start("video")
	j.Update(100, 1000)
	now := time.Now()
	j.sample(now) // bytes moved

	if n := j.noticeLocked(now.Add(10 * time.Second)); n != "" {
		t.Errorf("after 10 s quiet: notice %q, want none yet", n)
	}
	n := j.noticeLocked(now.Add(22 * time.Second))
	if !strings.HasPrefix(n, "No data for 20 s.") {
		t.Errorf("after 22 s quiet: notice %q, want No data for 20 s", n)
	}
	// The notice appearing is worth a progress event even with nothing else new.
	if _, changed := j.sample(now.Add(22 * time.Second)); !changed {
		t.Error("the stall notice appearing sent no event")
	}
	// Bytes move again: the notice goes.
	j.Update(200, 1000)
	if v, _ := j.sample(now.Add(23 * time.Second)); v.Notice != "" {
		t.Errorf("data again: notice %q, want none", v.Notice)
	}
	// A retry pause says why instead.
	j.retryNotice(30*time.Second, "the server is busy")
	if n := j.noticeLocked(time.Now().Add(20 * time.Second)); !strings.HasPrefix(n, "The server is busy.") {
		t.Errorf("during a retry pause: notice %q", n)
	}
	// Between parts or merging: nothing is expected to arrive.
	j.Finish()
	if n := j.noticeLocked(time.Now().Add(time.Hour)); n != "" {
		t.Errorf("no part running: notice %q, want none", n)
	}
}
