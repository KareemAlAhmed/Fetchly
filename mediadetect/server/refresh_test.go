package server

import (
	"testing"
)

func (e *env) setSig(s string) {
	e.mu.Lock()
	e.sig = s
	e.mu.Unlock()
}

func (e *env) servedBytes() int64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.served
}

func hasNoteIn(j map[string]any, note string) bool {
	ns, _ := j["notes"].([]any)
	for _, n := range ns {
		if n == note {
			return true
		}
	}
	return false
}

func TestExpiredLinkIsRefreshedMidDownload(t *testing.T) {
	e := newEnv(t)
	e.setSig("first")
	id := e.slowDownload()

	e.setSig("second") // every link handed out so far now answers 403
	e.fast()
	j := e.waitState(id, "completed", "failed")
	if j["state"] != "completed" {
		t.Fatalf("state %v: %v", j["state"], j["error"])
	}
	e.checkOutput(j)
	if !hasNoteIn(j, refreshNote) {
		t.Errorf("notes %v do not mention the fresh link", j["notes"])
	}
	// It continued; it did not start over. (The chunk in flight when the link
	// died may finish, nothing more is fetched twice.)
	if n, max := e.servedBytes(), int64(len(e.data))+32<<10; n > max {
		t.Fatalf("server sent %d bytes for a %d byte file", n, len(e.data))
	}
}

func TestPausedDownloadResumesWithAFreshLink(t *testing.T) {
	e := newEnv(t)
	e.setSig("first")
	id := e.slowDownload()
	e.do("POST", "/v1/downloads/"+id+"/pause", nil)
	e.waitState(id, "paused")

	e.setSig("second") // the link expired while the download was paused
	e.fast()
	if code, _, raw := e.do("POST", "/v1/downloads/"+id+"/resume", nil); code != 202 {
		t.Fatalf("resume: %d %s", code, raw)
	}
	j := e.waitState(id, "completed", "failed")
	if j["state"] != "completed" {
		t.Fatalf("state %v: %v", j["state"], j["error"])
	}
	e.checkOutput(j)
}

func TestExpiredLinkWithTheFileGoneFromThePage(t *testing.T) {
	e := newEnv(t)
	e.setSig("first")
	id := e.slowDownload()

	e.mu.Lock()
	e.sig, e.gone = "second", true
	e.mu.Unlock()
	j := e.waitState(id, "completed", "failed")
	if j["state"] != "failed" || errCode(j) != "link_expired" || j["can_resume"] != true {
		t.Fatalf("state %v, error %v, can_resume %v", j["state"], j["error"], j["can_resume"])
	}
	if len(e.files()) == 0 {
		t.Fatal("the partial file was thrown away")
	}

	// The page offers it again: resuming finishes it.
	e.mu.Lock()
	e.gone = false
	e.mu.Unlock()
	e.fast()
	e.do("POST", "/v1/downloads/"+id+"/resume", nil)
	j = e.waitState(id, "completed", "failed")
	if j["state"] != "completed" {
		t.Fatalf("after the page came back: %v", j["error"])
	}
	e.checkOutput(j)
}

// The server behind a link stops answering mid-download (YouTube does this): the
// download gets a fresh link from the page and carries on, it does not start over.
func TestStalledLinkIsRefreshedMidDownload(t *testing.T) {
	e := newEnv(t)
	e.setSig("first")
	id := e.slowDownload()

	e.mu.Lock()
	e.dead, e.sig = "first", "second" // the old link gets 503s; the page now has a new one
	e.mu.Unlock()
	e.fast()
	j := e.waitState(id, "completed", "failed")
	if j["state"] != "completed" {
		t.Fatalf("state %v: %v", j["state"], j["error"])
	}
	e.checkOutput(j)
	if !hasNoteIn(j, refreshNote) {
		t.Errorf("notes %v do not mention the fresh link", j["notes"])
	}
	if n, max := e.servedBytes(), int64(len(e.data))+32<<10; n > max {
		t.Fatalf("server sent %d bytes for a %d byte file: it started over", n, len(e.data))
	}
}
