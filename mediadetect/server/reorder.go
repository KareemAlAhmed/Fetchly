package server

import (
	"net/http"
	"sort"
	"time"
)

// ---------- queue order ----------
//
// The downloads waiting to start (queued for a free slot, or added for later and
// waiting for the schedule) start in queuedAt order. Moving one swaps the places:
// the set of times stays, only who has which changes.

// waitingLocked: queued, or paused for the schedule. j.mu must be held.
func (j *job) waitingLocked() bool {
	return j.state == stateQueued || (j.state == statePaused && j.later)
}

type moveRequest struct {
	To string `json:"to"` // top | up | down | bottom
}

func (s *Server) handleDownloadMove(w http.ResponseWriter, r *http.Request) {
	j := s.jobOr404(w, r)
	if j == nil {
		return
	}
	var req moveRequest
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	switch req.To {
	case "top", "up", "down", "bottom":
	default:
		writeErr(w, newErr(http.StatusBadRequest, "bad_move", "to must be top, up, down or bottom"))
		return
	}
	changed, ok := s.moveInQueue(j, req.To)
	if !ok {
		writeErr(w, newErr(http.StatusConflict, "job_not_waiting", "only a download waiting to start can be moved"))
		return
	}
	for _, c := range changed {
		s.hub.publish("job", c.view())
	}
	if len(changed) > 0 {
		s.saveJobs()
		s.schedule() // a slot may be free (a moved job is now first)
	}
	writeJSON(w, http.StatusOK, j.view())
}

// moveInQueue moves j among the waiting downloads and returns those whose place
// changed. ok is false when j is not waiting.
func (s *Server) moveInQueue(j *job, to string) (changed []*job, ok bool) {
	s.schedMu.Lock() // no job starts while the places change
	defer s.schedMu.Unlock()

	type entry struct {
		j  *job
		at time.Time
	}
	j.mu.Lock()
	q := j.queueLocked()
	j.mu.Unlock()
	var list []entry
	for _, x := range s.jobs.all() {
		x.mu.Lock()
		if x.waitingLocked() && x.queueLocked() == q { // each queue has its own line
			list = append(list, entry{x, x.queuedAt})
		}
		x.mu.Unlock()
	}
	sort.SliceStable(list, func(a, b int) bool { return list[a].at.Before(list[b].at) })
	from := -1
	for i, e := range list {
		if e.j == j {
			from = i
		}
	}
	if from < 0 {
		return nil, false
	}
	dest := from
	switch to {
	case "top":
		dest = 0
	case "up":
		dest = max(from-1, 0)
	case "down":
		dest = min(from+1, len(list)-1)
	case "bottom":
		dest = len(list) - 1
	}
	if dest == from {
		return nil, true
	}
	times := make([]time.Time, len(list))
	for i, e := range list {
		times[i] = e.at
		if i > 0 && !times[i].After(times[i-1]) {
			times[i] = times[i-1].Add(time.Nanosecond) // equal times have no order to swap
		}
	}
	moved := list[from]
	list = append(list[:from], list[from+1:]...)
	list = append(list[:dest], append([]entry{moved}, list[dest:]...)...)
	for i, e := range list {
		e.j.mu.Lock()
		if !e.j.queuedAt.Equal(times[i]) && e.j.waitingLocked() {
			e.j.queuedAt = times[i]
			changed = append(changed, e.j)
		}
		e.j.mu.Unlock()
	}
	return changed, true
}
