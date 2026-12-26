package dock

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GCOptions configures native Dock state garbage collection.
type GCOptions struct {
	MaxAgeHours int  `json:"maxAgeHours"`
	Keep        int  `json:"keep"`
	DryRun      bool `json:"dryRun"`
}

// GCResult summarizes removed/kept state files.
type GCResult struct {
	DryRun         bool     `json:"dryRun"`
	StateDir       string   `json:"stateDir"`
	RemovedTasks   int      `json:"removedTasks"`
	RemovedBatches int      `json:"removedBatches"`
	RemovedLogs    int      `json:"removedLogs"`
	KeptTasks      int      `json:"keptTasks"`
	KeptBatches    int      `json:"keptBatches"`
	RemovedFiles   []string `json:"removedFiles,omitempty"`
}

// GC removes terminal task/batch JSON and old logs from the native Dock state
// directory while preserving active tasks and the newest Keep records.
func (e *Engine) GC(opts GCOptions) (GCResult, error) {
	maxAge := opts.MaxAgeHours
	if maxAge <= 0 {
		maxAge = 72
	}
	keep := opts.Keep
	if keep < 0 {
		keep = 50
	}
	cutoff := time.Now().Add(-time.Duration(maxAge) * time.Hour)
	res := GCResult{DryRun: opts.DryRun, StateDir: e.StateDir(), RemovedFiles: []string{}}
	if err := os.MkdirAll(e.StateDir(), 0o700); err != nil {
		return res, err
	}

	remove := func(path string) {
		res.RemovedFiles = append(res.RemovedFiles, path)
		if !opts.DryRun {
			_ = os.Remove(path)
		}
	}

	// Task JSON files.
	tasksDir := filepath.Join(e.StateDir(), "tasks")
	if entries, err := os.ReadDir(tasksDir); err == nil {
		type item struct {
			path  string
			mtime time.Time
		}
		var items []item
		active := map[string]bool{}
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			path := filepath.Join(tasksDir, ent.Name())
			info, err := ent.Info()
			if err != nil {
				continue
			}
			items = append(items, item{path: path, mtime: info.ModTime()})
			var st TaskState
			if ReadJSONFile(path, &st) && !isTerminalTaskStatus(st.Status) && PIDAlive(st.PID) {
				active[path] = true
			}
		}
		sort.Slice(items, func(i, j int) bool { return items[i].mtime.After(items[j].mtime) })
		for i, it := range items {
			if i < keep || it.mtime.After(cutoff) || active[it.path] {
				res.KeptTasks++
				continue
			}
			remove(it.path)
			res.RemovedTasks++
		}
	}

	// Batch JSON files.
	batchesDir := filepath.Join(e.StateDir(), "batches")
	if entries, err := os.ReadDir(batchesDir); err == nil {
		type item struct {
			path  string
			mtime time.Time
		}
		var items []item
		for _, ent := range entries {
			if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			info, err := ent.Info()
			if err != nil {
				continue
			}
			items = append(items, item{path: filepath.Join(batchesDir, ent.Name()), mtime: info.ModTime()})
		}
		sort.Slice(items, func(i, j int) bool { return items[i].mtime.After(items[j].mtime) })
		for i, it := range items {
			if i < keep || it.mtime.After(cutoff) {
				res.KeptBatches++
				continue
			}
			remove(it.path)
			res.RemovedBatches++
		}
	}

	// Old logs.
	logsDir := filepath.Join(e.StateDir(), "logs")
	if entries, err := os.ReadDir(logsDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				continue
			}
			info, err := ent.Info()
			if err != nil || info.ModTime().After(cutoff) {
				continue
			}
			remove(filepath.Join(logsDir, ent.Name()))
			res.RemovedLogs++
		}
	}
	return res, nil
}

func (r GCResult) String() string {
	mode := "applied"
	if r.DryRun {
		mode = "dry-run"
	}
	return fmt.Sprintf("gc %s: removed tasks=%d batches=%d logs=%d (kept tasks=%d batches=%d) dir=%s",
		mode, r.RemovedTasks, r.RemovedBatches, r.RemovedLogs, r.KeptTasks, r.KeptBatches, r.StateDir)
}
