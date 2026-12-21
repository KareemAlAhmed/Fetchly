package download

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediadetect/detect"
)

// All connections of a download share the one limit: 512 KB at 256 KB/s takes
// about 2 s however many connections fetch it, and the bytes arrive intact.
func TestSpeedLimitCapsAllConnectionsTogether(t *testing.T) {
	data := testData(t, 512<<10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	old := ChunkSize
	ChunkSize = 64 << 10 // many requests, spread over the connections
	defer func() { ChunkSize = old }()

	fetch := func() time.Duration {
		dst := filepath.Join(t.TempDir(), "out.bin")
		start := time.Now()
		if err := FetchHTTP(context.Background(), DefaultHTTPClient(4), detect.Variant{URL: srv.URL}, dst, 4, nil); err != nil {
			t.Fatal(err)
		}
		took := time.Since(start)
		if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
			t.Fatal("downloaded bytes differ from source")
		}
		return took
	}

	if took := fetch(); took > time.Second {
		t.Fatalf("without a limit the download took %v", took)
	}
	SpeedLimit.Set(256 << 10)
	defer SpeedLimit.Set(0)
	if took := fetch(); took < 1600*time.Millisecond || took > 4*time.Second {
		t.Errorf("512 KB at 256 KB/s took %v; want about 2 s", took)
	}
}

// Lifting the limit frees a download that is waiting for its share at once.
func TestSpeedLimitLiftedMidDownload(t *testing.T) {
	data := testData(t, 1<<20)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f.bin", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()

	SpeedLimit.Set(MinSpeedLimit) // 1 MB would take over 2 minutes
	defer SpeedLimit.Set(0)
	time.AfterFunc(500*time.Millisecond, func() { SpeedLimit.Set(0) })
	dst := filepath.Join(t.TempDir(), "out.bin")
	start := time.Now()
	if err := FetchHTTP(context.Background(), DefaultHTTPClient(4), detect.Variant{URL: srv.URL}, dst, 4, nil); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 3*time.Second {
		t.Errorf("took %v after the limit was lifted at 0.5 s", took)
	}
}
