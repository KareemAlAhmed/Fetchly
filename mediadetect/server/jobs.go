package server

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mediadetect/detect"
	"mediadetect/download"
)

const (
	stateRunning   = "running"
	stateCompleted = "completed"
	stateFailed    = "failed"
	stateCancelled = "cancelled"
	statePaused    = "paused"
	stateQueued    = "queued" // waiting for a free slot (see Config.MaxActive)
)

// job is one download. All fields are guarded by mu.
type job struct {
	mu sync.Mutex

	id, name, kind, source, outDir string
	notes                          []string
	state                          string
	output                         string
	size                           int64
	err                            *apiError
	message                        string
	created, started, ended        time.Time

	// progress
	parts         []detect.Variant
	partIdx       int  // 0 = nothing started yet, then 1-based
	active        bool // a part is downloading right now
	estimated     bool // the current file's total is an estimate (download.TotalEstimator)
	role          string
	done, total   int64 // current part
	fDone, fTotal int64 // finished parts
	lastUnsized   bool  // the last part finished had no known size (its total is only what it got)
	dirty         bool
	lastT         time.Time
	lastBytes     int64
	speed         float64
	speedHist     []speedSample // recent byte counts, for the speed over the last speedWindow
	etaSpeed      float64       // slower average for the time left, so bursts do not make it jump
	etaT0         time.Time     // when the first bytes were seen (start of the time-left average)
	etaB0         int64
	notice        string // shown until noticeUntil (a retry pause)
	noticeUntil   time.Time
	dataAt        time.Time // when the bytes last moved (or the part started), for the stall notice
	shownNotice   string    // the notice in the last view sent

	// what to download, kept so a paused or failed job can run again
	req  download.Request
	opts download.Options // Conns, Engine, PageURL, OutDir
	out  string           // the file this job writes (reserved when created)

	cancel           context.CancelFunc
	cancelRequested  bool
	pauseRequested   bool
	queuedAt         time.Time // when it entered the queue; the oldest starts first
	later            bool      // waits for the scheduler: added with "Download later", or stopped by the schedule
	replace          string    // the existing file this download replaces once complete ("overwrite"); "" = none
	subs             []string  // subtitle languages to save next to the file
	queue            string    // the queue it waits in (queues.go); "" = the main queue
	requeueRequested bool      // stopped by its queue's Stop, or by joining a queue: back to the line at queuedAt
}

type jobView struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Source string `json:"source"`
	// Page is the address of the page the file came from, without its query or fragment
	// (tokens stay on the server): for the "downloaded from the internet" mark.
	Page          string    `json:"page,omitempty"`
	OutDir        string    `json:"out_dir"`
	Output        string    `json:"output,omitempty"`
	Size          int64     `json:"size,omitempty"`
	Role          string    `json:"role,omitempty"`
	Part          int       `json:"part"`
	Parts         int       `json:"parts"`
	Done          int64     `json:"done"`
	Total         int64     `json:"total"`
	OverallDone   int64     `json:"overall_done"`
	OverallTotal  int64     `json:"overall_total"`             // 0 when unknown
	Percent       float64   `json:"percent"`                   // 0-100, one decimal; 100 once completed
	Indeterminate bool      `json:"indeterminate"`             // true when the total size is unknown (show a busy bar)
	Estimated     bool      `json:"total_estimated,omitempty"` // overall_total is an estimate (an HLS/DASH stream being downloaded)
	Speed         float64   `json:"speed"`                     // bytes per second
	ETA           int       `json:"eta_seconds"`               // -1 when unknown
	FileName      string    `json:"file_name"`                 // planned name while running, real name once done
	LastTry       time.Time `json:"last_try"`                  // when the latest attempt started
	Message       string    `json:"message,omitempty"`
	Notice        string    `json:"notice,omitempty"` // why a running download is waiting, e.g. "The server is busy. Trying again in 30 s."
	Notes         []string  `json:"notes,omitempty"`
	Error         *apiError `json:"error,omitempty"`
	CanResume     bool      `json:"can_resume"`      // POST .../resume would continue it (paused or failed)
	Later         bool      `json:"later,omitempty"` // paused until the schedule starts the queue (POST /v1/queue/start)
	Queue         string    `json:"queue"`           // the queue it belongs to ("main" for the built-in one)
	// QueuedAt orders the downloads waiting to start (queued, or later): the earliest
	// starts first. Set only for those; POST .../move changes it.
	QueuedAt *time.Time `json:"queued_at,omitempty"`
	Created  time.Time  `json:"created"`
	Started  *time.Time `json:"started,omitempty"`
	Ended    *time.Time `json:"ended,omitempty"`
}

func (j *job) view() jobView {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.viewLocked()
}

func (j *job) viewLocked() jobView {
	v := jobView{
		ID: j.id, State: j.state, Name: j.name, Kind: j.kind, Source: j.source, OutDir: j.outDir,
		Output: j.output, Size: j.size, Role: j.role, Part: j.partIdx, Parts: len(j.parts),
		Done: j.done, Total: j.total, Speed: j.speed, ETA: -1, Message: j.message,
		Notes: j.notes, Error: j.err, Created: j.created, CanResume: j.canResumeLocked(), Later: j.later && j.state == statePaused,
	}
	v.Page = pageOnly(j.opts.PageURL)
	v.Queue = j.queueLocked()
	if j.waitingLocked() {
		t := j.queuedAt
		v.QueuedAt = &t
	}
	v.Notice = j.noticeLocked(time.Now())
	// The download reports the file the user asked for as one: a video and its
	// separate audio are fetched together and counted together (download.Run),
	// so the row shows one step, not "part 1 of 2".
	if v.Parts > 1 {
		v.Parts, v.Part = 1, min(j.partIdx, 1)
		if v.Role == "" || v.Role == "audio" {
			v.Role = "video"
		}
	}
	v.OverallDone = j.fDone + j.done
	// The total is known once the download reported one; before that the sizes
	// from the scan stand in, as an estimate when some part had none.
	known, guessed, t := true, false, j.fTotal
	if j.lastUnsized && j.state != stateRunning && j.state != stateCompleted {
		known = false // stopped with no size known: what it got is not its size
	}
	if j.active {
		cur := j.total
		if cur <= 0 {
			cur, guessed = j.plannedSize()
		}
		if cur <= 0 {
			known = false
		}
		t += cur
	} else if j.partIdx == 0 && j.fTotal == 0 {
		t, guessed = j.plannedSize() // not started yet
	}
	if known && t > 0 {
		v.OverallTotal = t
	}
	// A stream's size is estimated (from its length or first segments) while it downloads.
	if (j.state == stateRunning || j.state == statePaused) && v.OverallTotal > 0 && (guessed || j.estimated) {
		v.Estimated = true
	}
	if j.state == stateCompleted && v.OverallTotal == 0 {
		v.OverallTotal = v.OverallDone // sizes were never known up front
	}
	v.FileName = j.name
	if j.output != "" {
		v.FileName = filepath.Base(j.output)
	}
	v.LastTry = j.created
	if !j.started.IsZero() {
		v.LastTry = j.started
	}
	switch {
	case j.state == stateCompleted:
		v.Percent = 100
	case v.OverallTotal > 0:
		v.Percent = math.Floor(math.Min(float64(v.OverallDone)/float64(v.OverallTotal), 1)*1000) / 10
	default:
		v.Indeterminate = j.state == stateRunning
	}
	if v.OverallTotal > 0 && j.etaSpeed > 1 && j.state == stateRunning {
		if rem := v.OverallTotal - v.OverallDone; rem >= 0 {
			v.ETA = int(float64(rem) / j.etaSpeed)
		}
	}
	if !j.started.IsZero() {
		t := j.started
		v.Started = &t
	}
	if !j.ended.IsZero() {
		t := j.ended
		v.Ended = &t
	}
	return v
}

// plannedSize is the sizes the scan found for the parts, added up; partial
// reports that some part had none (the sum is then a lower bound), and 0
// means none had one.
func (j *job) plannedSize() (size int64, partial bool) {
	for _, p := range j.parts {
		if p.Size > 0 {
			size += p.Size
		} else {
			partial = true
		}
	}
	return size, partial && size > 0
}

// download.Progress, called from the download goroutine.
func (j *job) Start(role string) {
	j.mu.Lock()
	j.partIdx++
	j.active = true
	j.role, j.done, j.total, j.dirty = role, 0, 0, true
	j.dataAt = time.Now()
	j.estimated = false
	j.mu.Unlock()
}

func (j *job) Update(done, total int64) {
	j.mu.Lock()
	j.done, j.total, j.dirty = max(done, 0), total, true
	j.mu.Unlock()
}

func (j *job) TotalEstimated(b bool) {
	j.mu.Lock()
	j.estimated, j.dirty = b, true
	j.mu.Unlock()
}

func (j *job) Finish() {
	j.mu.Lock()
	j.fDone += j.done
	// A part with no known size counts what it got (all of it, once complete).
	// A stopped part is finished here too, so a paused row keeps its percentage.
	j.fTotal += max(j.total, j.done)
	j.lastUnsized = j.total <= 0
	j.active = false
	j.done, j.total, j.dirty = 0, 0, true
	j.mu.Unlock()
}

func (j *job) logf(format string, args ...any) {
	msg := redact(sprintf(format, args...))
	j.mu.Lock()
	j.message = msg
	j.mu.Unlock()
}

// etaWindow is about how many seconds of history the time-left speed averages.
const etaWindow = 15.0

// speedWindow is how far back the shown speed looks. Data arrives in bursts
// (a server sends a few hundred KB, pauses, sends more; yt-dlp reports about
// once a second), so the speed is the bytes over the last few seconds, not
// between two ticks: that would swing between zero and double the real rate.
const speedWindow = 3 * time.Second

type speedSample struct {
	t     time.Time
	bytes int64
}

// windowSpeed records cur and returns the average speed over the last speedWindow.
func (j *job) windowSpeed(now time.Time, cur int64) float64 {
	h := j.speedHist
	if n := len(h); n > 0 && cur < h[n-1].bytes {
		h = h[:0] // the count went back (a part restarted): start over
	}
	h = append(h, speedSample{now, cur})
	// Keep one sample at or before the window's start, so the window is full.
	drop := 0
	for drop+1 < len(h) && now.Sub(h[drop+1].t) >= speedWindow {
		drop++
	}
	h = append(h[:0], h[drop:]...)
	j.speedHist = h
	first := h[0]
	dt := now.Sub(first.t).Seconds()
	if dt < 0.5 {
		return j.speed // too little history yet: keep what was shown
	}
	return float64(cur-first.bytes) / dt
}

// sample updates the smoothed speed. It reports whether a progress event is worth sending.
func (j *job) sample(now time.Time) (v jobView, changed bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state != stateRunning {
		return jobView{}, false
	}
	cur := j.fDone + j.done
	old := j.speed
	if !j.lastT.IsZero() {
		if dt := now.Sub(j.lastT).Seconds(); dt > 0 {
			inst := float64(max(cur-j.lastBytes, 0)) / dt
			if el := now.Sub(j.etaT0).Seconds(); !j.etaT0.IsZero() && el < etaWindow {
				// Early on: the plain average since the first bytes, which has no start-up bias.
				if el > 0 {
					j.etaSpeed = float64(cur-j.etaB0) / el
				}
			} else if !j.etaT0.IsZero() {
				j.etaSpeed += (inst - j.etaSpeed) * math.Min(dt/etaWindow, 1)
			}
		}
	}
	j.speed = j.windowSpeed(now, cur)
	if j.etaT0.IsZero() && cur > 0 {
		// The first bytes seen (for a resumed download, what it already had) are
		// the starting point: they say nothing about the speed.
		j.etaT0, j.etaB0 = now, cur
	}
	if cur != j.lastBytes {
		j.dataAt = now
	}
	j.lastT, j.lastBytes = now, cur
	changed = j.dirty || j.speed != old
	if n := j.noticeLocked(now); n != j.shownNotice {
		j.shownNotice = n // a notice that appears, changes or ends is worth an event
		changed = true
	}
	j.dirty = false
	if !changed {
		return jobView{}, false
	}
	return j.viewLocked(), true
}

type jobStore struct {
	mu    sync.Mutex
	m     map[string]*job
	order []string
}

func newJobStore() *jobStore { return &jobStore{m: map[string]*job{}} }

func (s *jobStore) add(j *job) {
	s.mu.Lock()
	s.m[j.id] = j
	s.order = append(s.order, j.id)
	s.mu.Unlock()
}

func (s *jobStore) get(id string) *job {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[id]
}

func (s *jobStore) remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, id)
	for i, o := range s.order {
		if o == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

func (s *jobStore) all() []*job {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*job, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.m[id])
	}
	return out
}

func (s *jobStore) views() []jobView {
	js := s.all()
	vs := make([]jobView, len(js))
	for i, j := range js {
		vs[i] = j.view()
	}
	sort.SliceStable(vs, func(a, b int) bool { return vs[a].Created.Before(vs[b].Created) })
	return vs
}

// claimed reports whether an unfinished download will write to path. A paused or
// failed one still owns its path: resuming finishes it there. A finished one does
// not: its file is on disk, which the callers check, and once it is deleted (or the
// user chose to overwrite it) the name is free again.
func (s *jobStore) claimed(path string) bool {
	for _, j := range s.all() {
		j.mu.Lock()
		done := j.state == stateCancelled || j.state == stateCompleted
		c := !done && (j.out == path || (j.replace == path && j.state != stateFailed))
		j.mu.Unlock()
		if c {
			return true
		}
	}
	return false
}

// publishJob tells clients about a state change and saves the job list.
func (s *Server) publishJob(j *job) {
	s.hub.publish("job", j.view())
	s.saveJobs()
}

// enqueue puts a new, paused or failed job in the queue and starts what the
// concurrency limit allows. It reports false, and does nothing, for a job in
// any other state.
func (s *Server) enqueue(j *job) bool {
	j.mu.Lock()
	if j.state != "" && !j.canResumeLocked() {
		j.mu.Unlock()
		return false
	}
	if !j.later || j.queuedAt.IsZero() {
		j.queuedAt = time.Now() // to the back of the queue; a "later" one the schedule starts keeps its place
	}
	j.state = stateQueued
	j.later = false
	j.err, j.message, j.speed = nil, "", 0
	j.mu.Unlock()
	s.publishJob(j)
	s.schedule()
	return true
}

// schedule starts queued jobs. Each queue starts its own, oldest in its line
// first, while fewer than its limit are running: the main queue up to MaxActive,
// a user's queue up to its own number while it runs (none while stopped). A
// lowered limit lets running jobs finish; it only holds back new starts.
func (s *Server) schedule() {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	if s.baseCtx.Err() != nil {
		return // shutting down: queued jobs stay queued for the next start
	}
	running := map[string]int{}
	queued := map[string][]*job{}
	at := map[string][]time.Time{}
	for _, j := range s.jobs.all() {
		j.mu.Lock()
		q := j.queueLocked()
		switch j.state {
		case stateRunning:
			running[q]++
		case stateQueued:
			queued[q] = append(queued[q], j)
			at[q] = append(at[q], j.queuedAt)
		}
		j.mu.Unlock()
	}
	for q, list := range queued {
		limit := s.queueLimitLocked(q)
		sortByQueuedAt(list, at[q])
		for _, j := range list {
			if running[q] >= limit {
				break
			}
			if s.startJob(j) {
				running[q]++
			}
		}
	}
}

// setMaxActive changes the limit and starts whatever it now allows.
func (s *Server) setMaxActive(n int) {
	s.schedMu.Lock()
	s.maxActive = n
	s.schedMu.Unlock()
	s.schedule()
}

func (s *Server) getMaxActive() int {
	s.schedMu.Lock()
	defer s.schedMu.Unlock()
	return s.maxActive
}

// startJob runs a queued job in the background under the server's own
// context, so it outlives the HTTP request that queued it. Only schedule
// calls it. It reports false, and does nothing, unless j is queued.
func (s *Server) startJob(j *job) bool {
	j.mu.Lock()
	if j.state != stateQueued {
		j.mu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancel(s.baseCtx)
	j.cancel = cancel
	j.state = stateRunning
	j.started = time.Now()
	s.note("started download %s %q", j.id, j.name)
	j.ended = time.Time{}
	j.err, j.message, j.output, j.size = nil, "", "", 0
	j.partIdx, j.active, j.role = 0, false, ""
	j.done, j.total, j.fDone, j.fTotal = 0, 0, 0, 0
	j.lastUnsized = false
	j.speed, j.etaSpeed, j.lastT, j.lastBytes, j.dirty = 0, 0, time.Time{}, 0, true
	j.speedHist = nil
	j.etaT0, j.etaB0 = time.Time{}, 0
	j.notice, j.noticeUntil = "", time.Time{}
	j.cancelRequested, j.pauseRequested, j.requeueRequested = false, false, false
	req, opts := j.req, j.opts
	j.mu.Unlock()
	opts.OutPath, opts.Resumable = j.out, true
	opts.FFmpegPath, opts.YtDlpPath = s.cfg.FFmpegPath, s.cfg.YtDlpPath
	opts.Progress = j
	opts.Logf = j.logf
	s.publishJob(j)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		// Subtitles come alongside the file, from yt-dlp, into a folder of their own.
		type subsResult struct {
			files []string
			err   error
		}
		var subs chan subsResult
		subsCtx, subsStop := context.WithCancel(ctx)
		defer subsStop()
		subsDir := filepath.Join(j.outDir, ".fetchly-subs-"+j.id)
		if len(j.subs) > 0 && opts.PageURL != "" {
			subs = make(chan subsResult, 1)
			go func() {
				files, err := download.FetchSubtitles(subsCtx, opts.YtDlpPath, opts.FFmpegPath, opts.PageURL, j.subs, download.PartCookies(req.Parts), subsDir, j.logf)
				subs <- subsResult{files, err}
			}()
		}
		path, expired, err := s.runWithRefresh(download.WithRetryNotice(ctx, j.retryNotice), j, opts, &req)
		var notes []string
		if err == nil && j.replace != "" && path != j.replace && strings.EqualFold(filepath.Ext(path), filepath.Ext(j.replace)) {
			if rerr := os.Rename(path, j.replace); rerr == nil {
				path = j.replace
			} else {
				notes = append(notes, fmt.Sprintf("could not replace %s (it may be open in another program), so it was saved as %s", filepath.Base(j.replace), filepath.Base(path)))
			}
		}
		if subs != nil {
			if err != nil {
				subsStop() // the file failed or stopped: its subtitles stop too
			}
			r := <-subs
			if err == nil {
				placed := download.PlaceSubtitles(r.files, path)
				switch {
				case r.err != nil:
					notes = append(notes, "no subtitles: "+r.err.Error())
				case len(placed) == 0:
					notes = append(notes, "no subtitles: the site gave none in the languages chosen")
				case len(placed) < len(j.subs):
					notes = append(notes, fmt.Sprintf("subtitles saved in %d of the %d languages chosen", len(placed), len(j.subs)))
				}
			}
			os.RemoveAll(subsDir)
		}

		discard := false
		j.mu.Lock()
		j.ended = time.Now()
		j.speed = 0
		j.active = false
		switch {
		case err == nil:
			j.state, j.output = stateCompleted, path
			j.name = filepath.Base(path)
			j.notes = append(j.notes, notes...)
			if st, e := statSize(path); e == nil {
				j.size = st
			}
		case j.cancelRequested:
			j.state, discard = stateCancelled, true
		case j.pauseRequested:
			j.state, j.message = statePaused, ""
		case j.requeueRequested:
			j.state, j.message = stateQueued, "" // its queue stopped: it keeps its place in the line
		case s.baseCtx.Err() != nil:
			// The engine is stopping. The download goes back to the queue (keeping
			// its place) and continues when the engine starts again.
			j.state, j.message = stateQueued, ""
		case ctx.Err() != nil:
			j.state, discard = stateCancelled, true
		default:
			j.state = stateFailed
			code := "download_failed"
			if expired {
				code = "link_expired"
			}
			msg := redact(err.Error())
			if m, ok := proxyProblem(msg); ok {
				code, msg = "proxy_failed", m
			}
			j.err = newErr(0, code, msg)
		}
		endNote := fmt.Sprintf("download %s %q: %s", j.id, j.name, j.state)
		if j.err != nil {
			endNote += " (" + j.err.Message + ")"
		}
		j.mu.Unlock()
		if discard {
			download.RemoveTemps(j.out, req.Parts)
		}
		s.note("%s", endNote)
		s.publishJob(j)
		s.schedule() // a slot is free
	}()
	return true
}

// cancelJob stops a running download, or discards a queued, paused or failed
// one. Either way its temp files are deleted.
func (s *Server) cancelJob(j *job) bool {
	j.mu.Lock()
	switch j.state {
	case stateRunning:
		j.cancelRequested = true
		j.cancel()
		j.mu.Unlock()
		return true
	case stateQueued, statePaused, stateFailed:
		j.state, j.ended, j.message, j.speed = stateCancelled, time.Now(), "", 0
		j.mu.Unlock()
		download.RemoveTemps(j.out, j.req.Parts)
		s.publishJob(j)
		return true
	}
	j.mu.Unlock()
	return false
}

// pauseJob stops a running download and keeps what it has so far, or takes a
// queued one out of the queue.
func (s *Server) pauseJob(j *job) bool {
	j.mu.Lock()
	switch j.state {
	case stateRunning:
		j.pauseRequested = true
		j.cancel()
		j.mu.Unlock()
		return true
	case stateQueued:
		j.state = statePaused
		j.mu.Unlock()
		s.publishJob(j)
		return true
	}
	j.mu.Unlock()
	return false
}

func (j *job) canResumeLocked() bool {
	return (j.state == statePaused || j.state == stateFailed) && len(j.req.Parts) > 0
}

// stallNotice: a running part that received nothing for this long says so on
// its row (the download keeps trying; see download.StallAfter). Tests may shorten it.
var stallNotice = 15 * time.Second

// noticeLocked is the row's notice now: a retry pause while it lasts, else
// "No data for 20 s. Still trying…" for a part that has received nothing
// for stallNotice, else none.
func (j *job) noticeLocked(now time.Time) string {
	if j.state != stateRunning {
		return ""
	}
	if now.Before(j.noticeUntil) {
		return j.notice
	}
	if !j.active || j.dataAt.IsZero() || (j.total > 0 && j.done >= j.total) {
		return "" // not downloading (merging, between parts) or all in
	}
	if quiet := now.Sub(j.dataAt); quiet >= stallNotice {
		return fmt.Sprintf("No data for %s. Still trying…", humanWait(quiet.Truncate(5*time.Second)))
	}
	return ""
}

// retryNotice is the download's download.RetryNotice: it shows why the
// download is waiting, until the wait is over.
func (j *job) retryNotice(wait time.Duration, reason string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.notice = fmt.Sprintf("%s%s. Trying again in %s.", strings.ToUpper(reason[:1]), reason[1:], humanWait(wait))
	j.noticeUntil = time.Now().Add(wait)
	j.dirty = true
}

func humanWait(d time.Duration) string {
	switch {
	case d < 1500*time.Millisecond:
		return "a moment"
	case d < 90*time.Second:
		return fmt.Sprintf("%d s", int(d.Round(time.Second)/time.Second))
	default:
		return fmt.Sprintf("%d min", int(d.Round(time.Minute)/time.Minute))
	}
}

// pageOnly is a page address without its query and fragment, "" if it is not http(s).
func pageOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}
