package server

import "net/http"

// ---------- the schedule ----------
//
// The app's scheduler starts and stops the queue at the times the user set.
// "Start" resumes the downloads waiting for it: those added with "Download
// later" and those an earlier "stop" paused. Downloads the user paused by hand
// are left alone. "Stop" pauses everything running or queued and marks it, so
// the next start picks it up again.

func (s *Server) handleQueueStart(w http.ResponseWriter, r *http.Request) {
	n := 0
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		waiting := j.later && j.state == statePaused
		j.mu.Unlock()
		if waiting && s.enqueue(j) {
			n++
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"started": n})
}

func (s *Server) handleQueueStop(w http.ResponseWriter, r *http.Request) {
	n := 0
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		active := j.state == stateRunning || j.state == stateQueued
		if active {
			j.later = true
		}
		j.mu.Unlock()
		if active && s.pauseJob(j) {
			n++
		}
	}
	writeJSON(w, http.StatusOK, map[string]int{"stopped": n})
}
