package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"mediadetect/download"
)

// The job list is saved to <StateDir>/jobs.json after every state change, so
// downloads survive an engine restart. Downloads that were running or queued
// come back queued, in their old order, and continue from their temp files.
//
// The file holds the media URLs and any request headers (cookies included)
// needed to resume, so it is written owner-only (0600, folder 0700).

const jobsFile = "jobs.json"

type savedJob struct {
	ID       string           `json:"id"`
	Name     string           `json:"name"`
	Kind     string           `json:"kind"`
	Source   string           `json:"source"`
	OutDir   string           `json:"out_dir"`
	Out      string           `json:"out"`
	Notes    []string         `json:"notes,omitempty"`
	State    string           `json:"state"`
	Output   string           `json:"output,omitempty"`
	Size     int64            `json:"size,omitempty"`
	Error    *apiError        `json:"error,omitempty"`
	Message  string           `json:"message,omitempty"`
	Created  time.Time        `json:"created"`
	Started  time.Time        `json:"started"`
	Ended    time.Time        `json:"ended"`
	QueuedAt time.Time        `json:"queued_at"`
	Later    bool             `json:"later,omitempty"`
	Replace  string           `json:"replace,omitempty"`
	Subs     []string         `json:"subs,omitempty"`
	Queue    string           `json:"queue,omitempty"`
	Request  download.Request `json:"request"`
	Conns    int              `json:"conns"`
	Engine   string           `json:"engine"`
	PageURL  string           `json:"page_url,omitempty"`

	// progress when last saved, so a restored job shows how far it got
	PartIdx int   `json:"part_idx"`
	Done    int64 `json:"done"`
	Total   int64 `json:"total"`
}

type savedJobs struct {
	Version int        `json:"v"`
	Jobs    []savedJob `json:"jobs"`
}

func (j *job) saved() (savedJob, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.state == "" {
		return savedJob{}, false // not started yet
	}
	return savedJob{
		ID: j.id, Name: j.name, Kind: j.kind, Source: j.source, OutDir: j.outDir, Out: j.out,
		Notes: j.notes, State: j.state, Output: j.output, Size: j.size, Error: j.err, Message: j.message,
		Created: j.created, Started: j.started, Ended: j.ended,
		QueuedAt: j.queuedAt,
		Later:    j.later,
		Replace:  j.replace,
		Subs:     j.subs,
		Queue:    j.queue,
		Request:  j.req, Conns: j.opts.Conns, Engine: j.opts.Engine, PageURL: j.opts.PageURL,
		PartIdx: j.partIdx, Done: j.fDone + j.done, Total: j.fTotal + j.total,
	}, true
}

// saveJobs writes the job list. It is a no-op without a StateDir. A failure is
// logged and otherwise ignored: downloads keep working, only history is at risk.
func (s *Server) saveJobs() {
	if s.cfg.StateDir == "" {
		return
	}
	s.persistMu.Lock()
	defer s.persistMu.Unlock()
	var all savedJobs
	all.Version = 1
	all.Jobs = []savedJob{}
	for _, j := range s.jobs.all() {
		if sj, ok := j.saved(); ok {
			all.Jobs = append(all.Jobs, sj)
		}
	}
	b, err := json.MarshalIndent(all, "", " ")
	if err == nil {
		err = writeFileAtomic(filepath.Join(s.cfg.StateDir, jobsFile), b)
	}
	if err != nil {
		s.logf("saving jobs: %v", err)
	}
}

// loadJobs restores the saved job list into the store.
func (s *Server) loadJobs() error {
	if s.cfg.StateDir == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(s.cfg.StateDir, jobsFile))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var all savedJobs
	if err := json.Unmarshal(b, &all); err != nil {
		return err
	}
	for _, sj := range all.Jobs {
		j := &job{
			id: sj.ID, name: sj.Name, kind: sj.Kind, source: sj.Source, outDir: sj.OutDir, out: sj.Out,
			notes: sj.Notes, state: sj.State, output: sj.Output, size: sj.Size, err: sj.Error, message: sj.Message,
			created: sj.Created, started: sj.Started, ended: sj.Ended,
			queuedAt: sj.QueuedAt,
			later:    sj.Later,
			replace:  sj.Replace,
			subs:     sj.Subs,
			queue:    sj.Queue,
			req:      sj.Request, parts: sj.Request.Parts,
			opts:    download.Options{OutDir: sj.OutDir, Conns: sj.Conns, Engine: sj.Engine, PageURL: sj.PageURL},
			partIdx: sj.PartIdx, fDone: sj.Done, fTotal: sj.Total,
		}
		switch j.state {
		case stateRunning, "", stateQueued:
			// Queued, or running when the engine stopped (even without a chance to
			// stop cleanly: crash, killed): back in the queue, keeping its place.
			j.state, j.message = stateQueued, ""
			if j.queuedAt.IsZero() {
				j.queuedAt = j.created
			}
		case statePaused, stateFailed, stateCompleted, stateCancelled:
		default:
			continue
		}
		if j.queue == mainQueue || (j.queue != "" && !s.queueExists(j.queue)) {
			j.queue = "" // its queue is gone: the main one
		}
		if j.id == "" || j.out == "" {
			continue
		}
		s.jobs.add(j)
	}
	return nil
}

func writeFileAtomic(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
