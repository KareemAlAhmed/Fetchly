package download

import (
	"encoding/json"
	"os"

	"mediadetect/detect"
)

// A resumable part keeps a small JSON sidecar next to its temp file
// ("<tmp>.resume") listing the byte ranges on disk. It is only saved after the
// file was synced, so a range it lists really is stored, even after a crash or
// power loss. Bytes written after the last save are simply downloaded again.

const resumeVersion = 1

type partState struct {
	Version  int  `json:"v"`
	Complete bool `json:"complete,omitempty"` // the whole part is on disk

	Total int64 `json:"total,omitempty"` // part size in bytes
	// The byte ranges on disk, [from, to) with to exclusive, sorted and merged.
	Have [][2]int64 `json:"have,omitempty"`
	// The older record (before 1.0.3): Chunk-sized chunks in a bitmap. Still
	// read, so a download paused by an older version continues.
	Chunk int64 `json:"chunk,omitempty"` // chunk size the bitmap counts in
	// The server's validators when the part was started. If either changes,
	// the file on the server changed and the partial data must not be reused.
	ETag         string `json:"etag,omitempty"`
	LastModified string `json:"last_modified,omitempty"`
	Done         []byte `json:"done,omitempty"` // bit i set = chunk i is on disk
	// Chunks in progress: chunk index -> bytes on disk from the chunk's start.
	// Workers write a chunk front to back, so that prefix is complete.
	Partial map[int64]int64 `json:"partial,omitempty"`

	// A segmented stream (DASH) is written front to back: SegDone segments of
	// Segments are on disk, Written bytes in all. Rep says which quality.
	Rep      string `json:"rep,omitempty"`
	Segments int    `json:"segments,omitempty"`
	SegDone  int    `json:"seg_done,omitempty"`
	Written  int64  `json:"written,omitempty"`
	// Segments after SegDone that were being fetched when the download stopped,
	// kept in "<tmp>.held" one after another, so a pause loses no download.
	Held []heldSeg `json:"held,omitempty"`
}

// heldSeg is one segment kept in the .held file: N bytes, either the whole
// segment ready to write or the raw start of one to continue.
type heldSeg struct {
	Idx   int   `json:"i"`
	N     int64 `json:"n"`
	Whole bool  `json:"w,omitempty"`
}

func heldPath(tmp string) string { return tmp + ".held" }

// validator identifies one version of a file on the server.
type validator struct {
	ETag, LastModified string
}

func statePath(tmp string) string { return tmp + ".resume" }

func loadState(tmp string) *partState {
	b, err := os.ReadFile(statePath(tmp))
	if err != nil {
		return nil
	}
	var st partState
	if json.Unmarshal(b, &st) != nil || st.Version != resumeVersion {
		return nil
	}
	return &st
}

// saveState writes the sidecar atomically: a crash leaves the old one or the new one, never half of one.
func saveState(tmp string, st *partState) error {
	st.Version = resumeVersion
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	p := statePath(tmp)
	if err := os.WriteFile(p+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

func removeState(tmp string) {
	os.Remove(statePath(tmp))
	os.Remove(statePath(tmp) + ".tmp")
	os.Remove(heldPath(tmp))
	os.Remove(heldPath(tmp) + ".tmp")
}

// fits reports whether a saved state can continue the same download.
func (st *partState) fits(total int64, v validator) bool {
	if st.Complete || st.Total != total || total <= 0 {
		return false
	}
	if st.Chunk > 0 && len(st.Done) != bitmapLen(total, st.Chunk) {
		return false // a damaged old-style record
	}
	// A validator the server sent before must still be the same. When the server
	// sends none, size alone is all there is to go on.
	if st.ETag != "" && st.ETag != v.ETag {
		return false
	}
	if st.LastModified != "" && st.LastModified != v.LastModified {
		return false
	}
	return true
}

func bitmapLen(total, chunk int64) int {
	n := (total + chunk - 1) / chunk
	return int((n + 7) / 8)
}

func (st *partState) chunkSize(i int64) int64 { return min(st.Chunk, st.Total-i*st.Chunk) }

// dropBadPartials forgets partial entries that cannot be right (outside the
// file, for a finished chunk, or not shorter than their chunk), so a damaged
// record costs a re-download of those chunks, never a corrupt file.
func (st *partState) dropBadPartials() {
	n := (st.Total + st.Chunk - 1) / st.Chunk
	for i, p := range st.Partial {
		if i < 0 || i >= n || st.has(i) || p <= 0 || p >= st.chunkSize(i) {
			delete(st.Partial, i)
		}
	}
}

// savedBytes is how much of the part the record says is on disk.
func (st *partState) savedBytes() int64 { return sumRanges(st.haveRanges()) }

// haveRanges is the record's ranges on disk, sorted, merged and inside the
// part (a damaged record costs a re-download of some bytes, never a corrupt
// file). An old chunk bitmap is turned into ranges.
func (st *partState) haveRanges() [][2]int64 {
	var rs [][2]int64
	if st.Chunk > 0 {
		if len(st.Done) != bitmapLen(st.Total, st.Chunk) {
			return nil
		}
		st.dropBadPartials()
		n := (st.Total + st.Chunk - 1) / st.Chunk
		for i := int64(0); i < n; i++ {
			a := i * st.Chunk
			if st.has(i) {
				rs = append(rs, [2]int64{a, a + st.chunkSize(i)})
			} else if p := st.Partial[i]; p > 0 {
				rs = append(rs, [2]int64{a, a + p})
			}
		}
	}
	for _, h := range st.Have {
		a, b := max(h[0], 0), min(h[1], st.Total)
		if b > a {
			rs = append(rs, [2]int64{a, b})
		}
	}
	return mergeRanges(rs)
}

func (st *partState) has(i int64) bool { return st.Done[i/8]&(1<<(i%8)) != 0 }
func (st *partState) set(i int64)      { st.Done[i/8] |= 1 << (i % 8) }

// markComplete records that tmp holds a whole part (used for parts that are
// not chunked, such as ffmpeg streams).
func markComplete(tmp string) error {
	return saveState(tmp, &partState{Complete: true})
}

// partComplete reports whether tmp holds a whole part from an earlier attempt, and its size.
func partComplete(tmp string) (int64, bool) {
	st := loadState(tmp)
	if st == nil || !st.Complete {
		return 0, false
	}
	fi, err := os.Stat(tmp)
	if err != nil {
		return 0, false
	}
	return fi.Size(), true
}

// TempPaths lists the temp files a download of parts into out uses, one per part.
func TempPaths(out string, parts []detect.Variant) []string {
	ps := make([]string, len(parts))
	for i, p := range parts {
		ps[i] = tempPath(out, i, p)
	}
	return ps
}

// RemoveTemps deletes a download's temp files and their resume state: what a
// cancelled or discarded download leaves behind.
func RemoveTemps(out string, parts []detect.Variant) {
	for _, t := range TempPaths(out, parts) {
		os.Remove(t)
		removeState(t)
	}
}

// segSaved is what a stopped stream download kept: the segments written plus
// the ones held back.
func (st *partState) segSaved() int64 {
	n := st.Written
	for _, h := range st.Held {
		n += h.N
	}
	return n
}
