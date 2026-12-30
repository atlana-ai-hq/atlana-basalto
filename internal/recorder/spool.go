package recorder

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/store"
)

// ClaimExpiry is how long a claimed or half-written spool file is left to
// its owner (ADR 18). `basalto record` gives up after 2 s, so an older one
// belongs to a process that died.
const ClaimExpiry = time.Minute

// Spool file names, for a batch B = "<unix nanos>-<pid>-<n>.json":
//
//	.B.tmp                              being written
//	B                                   waiting
//	B.<claim unix nanos>-<pid>.draining claimed by a recorder
//	B.draining                          claimed by a version before ADR 18
//	B.bad                               unreadable, kept for doctor
const (
	batchSuffix = ".json"
	tmpSuffix   = ".tmp"
	claimSuffix = ".draining"
	badSuffix   = ".bad"
)

// SpoolState counts the files in a spool folder.
type SpoolState struct {
	Waiting     int // the next record drains them
	Busy        int // being written or drained right now
	Interrupted int // left by a process that died; the next record recovers them
	Bad         int // unreadable
}

// spoolFile is one parsed entry of the spool folder.
type spoolFile struct {
	name  string // current file name
	batch string // its name when waiting
	state fileState
}

type fileState int

const (
	waiting fileState = iota
	busy
	interrupted
	bad
)

// ReadSpool counts the files in dir. A missing folder is an empty spool.
func ReadSpool(dir string) (SpoolState, error) {
	files, err := listSpool(dir, time.Now())
	var st SpoolState
	for _, f := range files {
		switch f.state {
		case waiting:
			st.Waiting++
		case busy:
			st.Busy++
		case interrupted:
			st.Interrupted++
		case bad:
			st.Bad++
		}
	}
	return st, err
}

func listSpool(dir string, now time.Time) ([]spoolFile, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []spoolFile
	for _, e := range entries {
		if f, ok := parseSpoolFile(e, now); ok {
			out = append(out, f)
		}
	}
	return out, nil
}

func parseSpoolFile(e fs.DirEntry, now time.Time) (spoolFile, bool) {
	name := e.Name()
	stem, rest, ok := strings.Cut(strings.TrimPrefix(name, "."), batchSuffix)
	if !ok {
		return spoolFile{}, false
	}
	f := spoolFile{name: name, batch: stem + batchSuffix}
	hidden := strings.HasPrefix(name, ".")
	switch {
	case !hidden && rest == "":
		f.state = waiting
	case !hidden && rest == badSuffix:
		f.state = bad
	case hidden && rest == tmpSuffix, !hidden && strings.HasSuffix(rest, claimSuffix):
		since, ok := claimTime(rest)
		if !ok { // a temp file or an old claim: fall back to the file's time
			fi, err := e.Info()
			if err != nil {
				return spoolFile{}, false // its owner just finished
			}
			since = fi.ModTime()
		}
		f.state = busy
		// Abs: a clock set back must not leave a claim busy for good.
		if now.Sub(since).Abs() > ClaimExpiry {
			f.state = interrupted
		}
	default:
		return spoolFile{}, false
	}
	return f, true
}

func claimName(batch string, now time.Time) string {
	return fmt.Sprintf("%s.%d-%d%s", batch, now.UnixNano(), os.Getpid(), claimSuffix)
}

// claimTime reads the time out of ".<unix nanos>-<pid>.draining".
func claimTime(rest string) (time.Time, bool) {
	stamp, _, ok := strings.Cut(strings.TrimPrefix(rest, "."), "-")
	if !ok {
		return time.Time{}, false
	}
	n, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	return time.Unix(0, n), true
}

var batchSeq atomic.Int64

func (rc *Recorder) at(step string) {
	if rc.fault != nil {
		rc.fault(step)
	}
}

func (rc *Recorder) spool(recs []store.Record) error {
	if err := os.MkdirAll(rc.SpoolDir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(recs)
	if err != nil {
		return err
	}
	// The counter keeps two batches of one process apart on a coarse clock.
	name := fmt.Sprintf("%019d-%d-%d%s", time.Now().UnixNano(), os.Getpid(), batchSeq.Add(1), batchSuffix)
	tmp := filepath.Join(rc.SpoolDir, "."+name+tmpSuffix)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	rc.at("spool written")
	return os.Rename(tmp, filepath.Join(rc.SpoolDir, name))
}

// Drain moves waiting and interrupted batches into s, for commands that
// must see every record, such as purge.
func (rc *Recorder) Drain(ctx context.Context, s *store.Store) (int, error) { return rc.drain(ctx, s) }

// drain inserts spooled records oldest first, after taking back batches
// whose owner died. Each file is claimed by rename, so only one recorder
// gets it; on failure the file is put back and draining stops, keeping order.
//
// Losing a claim that was only slow is safe: Insert skips records that are
// already in the log, and the slow owner's own rename or remove finds
// nothing, because every claim has its own name.
func (rc *Recorder) drain(ctx context.Context, s *store.Store) (int, error) {
	files, err := listSpool(rc.SpoolDir, time.Now())
	if err != nil {
		return 0, err
	}
	var batches []string
	for _, f := range files {
		switch f.state {
		case waiting:
			batches = append(batches, f.batch)
		case interrupted:
			// Fails when another recorder took it back first.
			if os.Rename(rc.spoolPath(f.name), rc.spoolPath(f.batch)) == nil {
				batches = append(batches, f.batch)
			}
		}
	}
	sort.Strings(batches)
	n := 0
	for _, batch := range batches {
		claimed := rc.spoolPath(claimName(batch, time.Now()))
		if err := os.Rename(rc.spoolPath(batch), claimed); err != nil {
			continue // another recorder took it
		}
		rc.at("claimed")
		b, err := os.ReadFile(claimed)
		var recs []store.Record
		if err == nil {
			err = json.Unmarshal(b, &recs)
		}
		if err != nil {
			os.Rename(claimed, rc.spoolPath(batch+badSuffix)) // keep for doctor, don't block the queue
			continue
		}
		for _, r := range recs {
			if _, err := s.Insert(ctx, r); err != nil {
				// Duplicates are skipped by Insert, so a retry of the whole file is safe.
				os.Rename(claimed, rc.spoolPath(batch))
				return n, err
			}
			rc.at("inserted")
		}
		rc.at("drained")
		os.Remove(claimed)
		n += len(recs)
	}
	return n, nil
}

func (rc *Recorder) spoolPath(name string) string { return filepath.Join(rc.SpoolDir, name) }
