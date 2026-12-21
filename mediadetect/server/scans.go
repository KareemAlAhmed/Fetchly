package server

import (
	"crypto/rand"
	"encoding/hex"
	"sort"
	"sync"
	"time"

	"mediadetect/detect"
)

// A scan keeps the real URLs, headers and cookies on the server. The UI only
// ever sees row numbers and display fields, and refers to a scan by its id.
type scan struct {
	id       string
	pageURL  string
	res      detect.TidyResult
	rows     []detect.Choice
	warnings []string
	created  time.Time
}

type scanStore struct {
	mu    sync.Mutex
	m     map[string]*scan
	max   int
	ttl   time.Duration
	nowFn func() time.Time
}

func newScanStore(ttl time.Duration, max int) *scanStore {
	if ttl == 0 {
		ttl = time.Hour
	}
	if max == 0 {
		max = 64
	}
	return &scanStore{m: map[string]*scan{}, max: max, ttl: ttl, nowFn: time.Now}
}

func randID(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the system RNG failing is not recoverable
	}
	return hex.EncodeToString(b)
}

func (s *scanStore) add(sc *scan) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.nowFn()
	for id, o := range s.m {
		if now.Sub(o.created) > s.ttl {
			delete(s.m, id)
		}
	}
	for len(s.m) >= s.max { // evict the oldest
		var olds []*scan
		for _, o := range s.m {
			olds = append(olds, o)
		}
		sort.Slice(olds, func(i, j int) bool { return olds[i].created.Before(olds[j].created) })
		delete(s.m, olds[0].id)
	}
	sc.id, sc.created = randID(8), now
	s.m[sc.id] = sc
}

func (s *scanStore) get(id string) *scan {
	s.mu.Lock()
	defer s.mu.Unlock()
	sc := s.m[id]
	if sc != nil && s.nowFn().Sub(sc.created) > s.ttl {
		delete(s.m, id)
		return nil
	}
	return sc
}
