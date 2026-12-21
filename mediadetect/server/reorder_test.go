package server

import (
	"net/http"
	"testing"
	"time"
)

// The order of the downloads waiting to start can be changed, and they start in it.
func TestMoveInQueue(t *testing.T) {
	e := slowEnv(t, 1)
	a, b, c, d := e.add(), e.add(), e.add(), e.add()
	e.waitState(a, "running")

	order := func() []string {
		_, m, _ := e.do("GET", "/v1/downloads", nil)
		type w struct{ id, at string }
		var ws []w
		for _, x := range m["downloads"].([]any) {
			j := x.(map[string]any)
			if at, ok := j["queued_at"].(string); ok {
				ws = append(ws, w{j["id"].(string), at})
			}
		}
		// RFC 3339 times with the same zone sort as strings only roughly: sort by parsing.
		for i := 1; i < len(ws); i++ {
			for k := i; k > 0 && later(ws[k-1].at, ws[k].at); k-- {
				ws[k-1], ws[k] = ws[k], ws[k-1]
			}
		}
		ids := make([]string, len(ws))
		for i, x := range ws {
			ids[i] = x.id
		}
		return ids
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}
	if o := order(); !same(o, b, c, d) {
		t.Fatalf("queue before: %v, want %v", o, []string{b, c, d})
	}
	move := func(id, to string) int {
		code, _, _ := e.do("POST", "/v1/downloads/"+id+"/move", map[string]any{"to": to})
		return code
	}
	if move(d, "top") != 200 {
		t.Fatal("move to top refused")
	}
	if o := order(); !same(o, d, b, c) {
		t.Fatalf("after top: %v", o)
	}
	move(d, "down")
	if o := order(); !same(o, b, d, c) {
		t.Fatalf("after down: %v", o)
	}
	move(b, "bottom")
	move(c, "up")
	if o := order(); !same(o, c, d, b) {
		t.Fatalf("after bottom+up: %v", o)
	}
	if move(a, "up") != http.StatusConflict {
		t.Error("a running download was moved")
	}
	if move(c, "sideways") != http.StatusBadRequest {
		t.Error("bad direction accepted")
	}

	// They start in the new order: c next.
	e.do("POST", "/v1/downloads/"+a+"/cancel", nil)
	e.waitState(c, "running")
	if s := e.state(d); s != "queued" {
		t.Errorf("d: %s, want queued", s)
	}
}

func later(a, b string) bool {
	ta, _ := time.Parse(time.RFC3339Nano, a)
	tb, _ := time.Parse(time.RFC3339Nano, b)
	return ta.After(tb)
}
