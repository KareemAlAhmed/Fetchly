package download

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mediadetect/detect"
)

// Over HTTP/2 every range request would share one TCP connection, so "conns"
// parallel requests would not add bandwidth. Ranged downloads must use HTTP/1.1
// and really open several connections, even with a client the host built for HTTP/2.
func TestFetchHTTPOpensSeparateConnectionsOnHTTP2Server(t *testing.T) {
	data := testData(t, 8<<20)
	var (
		mu    sync.Mutex
		addrs = map[string]bool{}
		h2    int
	)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rng := r.Header.Get("Range"); rng != "bytes=0-0" { // skip the size probe
			mu.Lock()
			addrs[r.RemoteAddr] = true
			if r.ProtoMajor == 2 {
				h2++
			}
			mu.Unlock()
			time.Sleep(20 * time.Millisecond) // keep requests overlapping
		}
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	old := ChunkSize
	ChunkSize = 1 << 20
	defer func() { ChunkSize = old }()

	dst := filepath.Join(t.TempDir(), "out.bin")
	if err := FetchHTTP(context.Background(), srv.Client(), detect.Variant{URL: srv.URL}, dst, 4, nil); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(dst)
	if !bytes.Equal(got, data) {
		t.Fatal("downloaded bytes differ from source")
	}
	if h2 > 0 {
		t.Errorf("%d range requests went over HTTP/2; want HTTP/1.1", h2)
	}
	if len(addrs) < 2 {
		t.Errorf("range requests used %d connection(s); want several", len(addrs))
	}
}
