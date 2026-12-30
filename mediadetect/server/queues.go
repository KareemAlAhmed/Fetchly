package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// ---------- queues ----------
//
// Every download belongs to a queue. The built-in "main" queue always runs and
// starts as many downloads at once as the overall limit (settings max_active).
// The user's own queues each have their own limit and a Start/Stop switch:
// while one runs it keeps up to its limit downloading, the oldest added first,
// and starts the next when one ends. A stopped queue holds its downloads; any
// it was running go back to the front of its line. The limits are independent:
// a running queue does not take slots from the main one.
//
// A download put in a queue is the queue's to run: one that was downloading
// stops and waits in line there (unless the queue runs and has a slot free),
// and Start also takes up the queue's paused and failed downloads.
//
// The queue list is saved to <StateDir>/queues.json.

const (
	mainQueue     = "main"
	queuesFile    = "queues.json"
	maxQueueName  = 60
	maxQueueCount = 50
)

type queueInfo struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Max     int       `json:"max"`
	Running bool      `json:"running"`
	Created time.Time `json:"created"`
}

type queueView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Max     int    `json:"max"`
	Running bool   `json:"running"`
	BuiltIn bool   `json:"builtin,omitempty"`
	Active  int    `json:"active"`  // downloading now
	Waiting int    `json:"waiting"` // queued, waiting for a slot or for Start
}

// queueOf: the queue a job's id names, "main" for none. j.mu must be held.
func (j *job) queueLocked() string {
	if j.queue == "" {
		return mainQueue
	}
	return j.queue
}

// queueLimitLocked: how many of q's downloads may run now (0 = none: stopped or
// unknown). s.schedMu must be held.
func (s *Server) queueLimitLocked(q string) int {
	if q == mainQueue {
		return s.maxActive
	}
	for _, x := range s.queues {
		if x.ID == q {
			if x.Running {
				return x.Max
			}
			return 0
		}
	}
	return s.maxActive // a queue that is gone: its downloads run with the main ones
}

func (s *Server) queueViews() []queueView {
	s.schedMu.Lock()
	list := []queueView{{ID: mainQueue, Name: s.mainName, Max: s.maxActive, Running: true, BuiltIn: true}}
	for _, q := range s.queues {
		list = append(list, queueView{ID: q.ID, Name: q.Name, Max: q.Max, Running: q.Running})
	}
	s.schedMu.Unlock()
	at := map[string]int{}
	for i, v := range list {
		at[v.ID] = i
	}
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		i, ok := at[j.queueLocked()]
		if !ok {
			i = 0
		}
		switch j.state {
		case stateRunning:
			list[i].Active++
		case stateQueued:
			list[i].Waiting++
		}
		j.mu.Unlock()
	}
	return list
}

// queuesChanged tells clients about the queues and saves them.
func (s *Server) queuesChanged() {
	s.hub.publish("queues", map[string]any{"queues": s.queueViews()})
	s.saveQueues()
}

func (s *Server) saveQueues() {
	if s.cfg.StateDir == "" {
		return
	}
	s.schedMu.Lock()
	all := struct {
		Version  int         `json:"v"`
		MainName string      `json:"main_name"`
		Queues   []queueInfo `json:"queues"`
	}{1, s.mainName, append([]queueInfo{}, s.queues...)}
	s.schedMu.Unlock()
	b, err := json.MarshalIndent(all, "", " ")
	if err == nil {
		s.persistMu.Lock()
		err = writeFileAtomic(filepath.Join(s.cfg.StateDir, queuesFile), b)
		s.persistMu.Unlock()
	}
	if err != nil {
		s.logf("saving queues: %v", err)
	}
}

func (s *Server) loadQueues() error {
	s.mainName = "Main"
	if s.cfg.StateDir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.StateDir, queuesFile))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var all struct {
		MainName string      `json:"main_name"`
		Queues   []queueInfo `json:"queues"`
	}
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	if n, e := cleanQueueName(all.MainName); e == nil {
		s.mainName = n
	}
	for _, q := range all.Queues {
		if q.ID == "" || q.ID == mainQueue || len(s.queues) >= maxQueueCount {
			continue
		}
		if n, e := cleanQueueName(q.Name); e == nil {
			q.Name = n
		} else {
			q.Name = "Queue"
		}
		q.Max = min(max(q.Max, 1), maxActiveLimit)
		s.queues = append(s.queues, q)
	}
	return nil
}

func cleanQueueName(name string) (string, *apiError) {
	name = strings.Join(strings.Fields(name), " ")
	if name == "" {
		return "", newErr(http.StatusBadRequest, "bad_queue_name", "the queue needs a name")
	}
	if utf8.RuneCountInString(name) > maxQueueName {
		return "", newErr(http.StatusBadRequest, "bad_queue_name", fmt.Sprintf("a queue name can be at most %d characters", maxQueueName))
	}
	return name, nil
}

func badMax(n int) *apiError {
	return newErr(http.StatusBadRequest, "bad_max", fmt.Sprintf("max must be between 1 and %d", maxActiveLimit))
}

// queueExists reports whether id names a queue ("" and "main" are the main one).
func (s *Server) queueExists(id string) bool {
	if id == "" || id == mainQueue {
		return true
	}
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	for _, q := range s.queues {
		if q.ID == id {
			return true
		}
	}
	return false
}

// ---------- handlers ----------

func (s *Server) handleQueueList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"queues": s.queueViews()})
}

type queueBody struct {
	Name *string `json:"name"`
	Max  *int    `json:"max"`
}

func (s *Server) handleQueueCreate(w http.ResponseWriter, r *http.Request) {
	var b queueBody
	if e := decode(w, r, &b); e != nil {
		writeErr(w, e)
		return
	}
	q := queueInfo{ID: "q" + randID(6), Max: 1, Created: time.Now()}
	name := ""
	if b.Name != nil {
		name = *b.Name
	}
	n, e := cleanQueueName(name)
	if e != nil {
		writeErr(w, e)
		return
	}
	q.Name = n
	if b.Max != nil {
		if *b.Max < 1 || *b.Max > maxActiveLimit {
			writeErr(w, badMax(*b.Max))
			return
		}
		q.Max = *b.Max
	}
	s.schedMu.Lock()
	if len(s.queues) >= maxQueueCount {
		s.schedMu.Unlock()
		writeErr(w, newErr(http.StatusConflict, "too_many_queues", fmt.Sprintf("there can be at most %d queues", maxQueueCount)))
		return
	}
	s.queues = append(s.queues, q)
	s.schedMu.Unlock()
	s.note("created queue %s %q (%d at once)", q.ID, q.Name, q.Max)
	s.queuesChanged()
	writeJSON(w, http.StatusCreated, s.queueView(q.ID))
}

func (s *Server) queueView(id string) queueView {
	for _, v := range s.queueViews() {
		if v.ID == id {
			return v
		}
	}
	return queueView{}
}

// withQueue runs f on the queue the path names, under schedMu. f gets nil for
// the main queue. It writes 404 and reports false for an unknown queue.
func (s *Server) withQueue(w http.ResponseWriter, r *http.Request, f func(q *queueInfo) *apiError) bool {
	id := r.PathValue("qid")
	s.schedMu.Lock()
	var q *queueInfo
	if id != mainQueue {
		for i := range s.queues {
			if s.queues[i].ID == id {
				q = &s.queues[i]
			}
		}
		if q == nil {
			s.schedMu.Unlock()
			writeErr(w, newErr(http.StatusNotFound, "queue_not_found", "no such queue"))
			return false
		}
	}
	e := f(q)
	s.schedMu.Unlock()
	if e != nil {
		writeErr(w, e)
		return false
	}
	return true
}

var errBuiltIn = func(what string) *apiError {
	return newErr(http.StatusConflict, "builtin_queue", "the main queue cannot be "+what)
}

func (s *Server) handleQueueUpdate(w http.ResponseWriter, r *http.Request) {
	var b queueBody
	if e := decode(w, r, &b); e != nil {
		writeErr(w, e)
		return
	}
	var name string
	if b.Name != nil {
		n, e := cleanQueueName(*b.Name)
		if e != nil {
			writeErr(w, e)
			return
		}
		name = n
	}
	if b.Max != nil && (*b.Max < 1 || *b.Max > maxActiveLimit) {
		writeErr(w, badMax(*b.Max))
		return
	}
	ok := s.withQueue(w, r, func(q *queueInfo) *apiError {
		if q == nil {
			if b.Max != nil {
				// The overall setting is the main queue's limit: changed in settings.
				return newErr(http.StatusConflict, "builtin_queue", "the main queue's limit is the overall max_active setting")
			}
			if b.Name != nil {
				s.mainName = name
			}
			return nil
		}
		if b.Name != nil {
			q.Name = name
		}
		if b.Max != nil {
			q.Max = *b.Max
		}
		return nil
	})
	if !ok {
		return
	}
	s.queuesChanged()
	s.schedule() // a raised limit starts more
	writeJSON(w, http.StatusOK, s.queueView(r.PathValue("qid")))
}

func (s *Server) handleQueueRun(w http.ResponseWriter, r *http.Request) {
	run := strings.HasSuffix(r.URL.Path, "/start")
	var name string
	ok := s.withQueue(w, r, func(q *queueInfo) *apiError {
		if q == nil {
			return errBuiltIn("started or stopped: it always runs")
		}
		q.Running, name = run, q.Name
		return nil
	})
	if !ok {
		return
	}
	id := r.PathValue("qid")
	if run {
		s.note("started queue %s %q", id, name)
		s.lineUpQueue(id)
	} else {
		s.note("stopped queue %s %q", id, name)
		s.holdQueue(id)
	}
	s.queuesChanged()
	s.schedule()
	writeJSON(w, http.StatusOK, s.queueView(id))
}

// lineUpQueue puts q's paused and failed downloads in its line, for Start: the
// user starts a queue to get all of it. Those with a place keep it; the others
// follow in the order they were made.
func (s *Server) lineUpQueue(q string) {
	var moved []*job
	s.schedMu.Lock()
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		if j.queueLocked() == q && j.canResumeLocked() {
			at := j.queuedAt
			if at.IsZero() {
				at = j.created
			}
			j.waitLocked(at)
			moved = append(moved, j)
		}
		j.mu.Unlock()
	}
	s.schedMu.Unlock()
	for _, j := range moved {
		s.hub.publish("job", j.view())
	}
	if len(moved) > 0 {
		s.saveJobs()
	}
}

// waitLocked makes a paused or failed job wait in its queue's line, at at.
// j.mu must be held.
func (j *job) waitLocked(at time.Time) {
	j.state, j.queuedAt, j.later = stateQueued, at, false
	j.err, j.message, j.speed = nil, "", 0
}

// holdQueue sends the downloads q is running back to its line, keeping their
// places (they were added before the ones still waiting), to continue from
// their temp files at the next Start.
func (s *Server) holdQueue(q string) {
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		if j.state == stateRunning && j.queueLocked() == q && !j.cancelRequested && !j.pauseRequested {
			j.requeueRequested = true
			j.cancel()
		}
		j.mu.Unlock()
	}
}

func (s *Server) handleQueueDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("qid")
	var name string
	ok := s.withQueue(w, r, func(q *queueInfo) *apiError {
		if q == nil {
			return errBuiltIn("deleted")
		}
		name = q.Name
		for i := range s.queues {
			if s.queues[i].ID == id {
				s.queues = append(s.queues[:i], s.queues[i+1:]...)
				break
			}
		}
		return nil
	})
	if !ok {
		return
	}
	// Its downloads join the main queue, in the order they were added.
	n := 0
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		moved := j.queue == id
		if moved {
			j.queue = ""
			n++
		}
		j.mu.Unlock()
		if moved {
			s.hub.publish("job", j.view())
		}
	}
	s.note("deleted queue %s %q (%d downloads moved to the main queue)", id, name, n)
	if n > 0 {
		s.saveJobs()
	}
	s.queuesChanged()
	s.schedule()
	writeJSON(w, http.StatusOK, map[string]int{"moved": n})
}

type toQueueRequest struct {
	Queue string `json:"queue"`
}

// roomInLocked: q would start one more download now. s.schedMu must be held,
// and no job's lock.
func (s *Server) roomInLocked(q string) bool {
	running := 0
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		if j.state == stateRunning && j.queueLocked() == q {
			running++
		}
		j.mu.Unlock()
	}
	return running < s.queueLimitLocked(q)
}

// handleDownloadToQueue moves a download to another queue, to the back of its
// line. One that is downloading stops and waits there, except when the queue
// runs and has a slot free (it would be started again at once). A paused or
// failed one waits in line too, but in the main queue, which always runs, it
// stays as it is: moving it there is not a request to start it.
func (s *Server) handleDownloadToQueue(w http.ResponseWriter, r *http.Request) {
	j := s.jobOr404(w, r)
	if j == nil {
		return
	}
	var req toQueueRequest
	if e := decode(w, r, &req); e != nil {
		writeErr(w, e)
		return
	}
	if !s.queueExists(req.Queue) {
		writeErr(w, newErr(http.StatusBadRequest, "queue_not_found", "no such queue"))
		return
	}
	q := req.Queue
	if q == mainQueue {
		q = ""
	}
	name := req.Queue
	if name == "" {
		name = mainQueue
	}
	s.schedMu.Lock() // not while a pass is starting jobs
	room := s.roomInLocked(name)
	j.mu.Lock()
	changed := j.queue != q
	if changed {
		j.queue = q
		switch now := time.Now(); {
		case j.state == stateRunning:
			if j.requeueRequested || !room {
				j.queuedAt = now
				if !j.cancelRequested && !j.pauseRequested && !j.requeueRequested {
					j.requeueRequested = true
					j.cancel()
				}
			}
		case q != "" && j.canResumeLocked():
			j.waitLocked(now)
		case j.waitingLocked():
			j.queuedAt = now
		}
	}
	j.mu.Unlock()
	s.schedMu.Unlock()
	if changed {
		s.publishJob(j)
		s.queuesChanged()
		s.schedule()
	}
	writeJSON(w, http.StatusOK, j.view())
}

// sortByQueuedAt orders jobs oldest in the line first.
func sortByQueuedAt(js []*job, at []time.Time) {
	idx := make([]int, len(js))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return at[idx[a]].Before(at[idx[b]]) })
	cp := append([]*job{}, js...)
	for i, k := range idx {
		js[i] = cp[k]
	}
}
