package eval

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/atlana-ai-hq/atlana-basalto/internal/recorder"
)

// BuildCorpus records every transcript (*.jsonl under the given files or
// folders) into the DB at dbPath through the normal recorder, so the corpus
// is redacted, capped and deduplicated exactly like live hooks.
func BuildCorpus(ctx context.Context, dbPath string, paths []string) (recorder.Result, error) {
	var total recorder.Result
	files, err := transcriptFiles(paths)
	if err != nil {
		return total, err
	}
	for _, f := range files {
		fh, err := os.Open(f)
		if err != nil {
			return total, err
		}
		evs, err := Transcript(fh)
		fh.Close()
		if err != nil {
			return total, err
		}
		for _, ev := range evs {
			rc := recorder.New(dbPath, "")
			ts := ev.TS
			rc.Now = func() time.Time { return ts }
			res, err := rc.RecordHook(ctx, ev.Payload)
			if err != nil {
				continue // malformed or empty: hooks would have dropped it too
			}
			total.Inserted += res.Inserted
			total.Duplicates += res.Duplicates
		}
	}
	return total, nil
}

func transcriptFiles(paths []string) ([]string, error) {
	var out []string
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			out = append(out, p)
			continue
		}
		m, _ := filepath.Glob(filepath.Join(p, "*.jsonl"))
		out = append(out, m...)
	}
	sort.Strings(out)
	return out, nil
}
