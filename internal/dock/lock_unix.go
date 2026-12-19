//go:build !windows

package dock

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var (
	ticketSeq     atomic.Uint64
	inProcLockMu  sync.Mutex
	inProcLockMap = map[string]*sync.Mutex{}
)

func stateDirMutex(stateDir string) *sync.Mutex {
	key := filepath.Clean(stateDir)
	inProcLockMu.Lock()
	defer inProcLockMu.Unlock()
	m, ok := inProcLockMap[key]
	if !ok {
		m = &sync.Mutex{}
		inProcLockMap[key] = m
	}
	return m
}

// PIDAlive checks whether a local OS process with pid is still alive.
func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return true
	}
	return errors.Is(err, syscall.EPERM)
}

// LockHoldEntry is appended to lock_hold.jsonl for lock latency diagnostics.
type LockHoldEntry struct {
	TS       float64 `json:"ts"`
	PID      int     `json:"pid"`
	Action   string  `json:"action"`
	Priority int     `json:"priority"`
	WaitSec  float64 `json:"wait_sec"`
	HoldSec  float64 `json:"hold_sec"`
}

// FairLockLease represents an acquired cross-process + in-process fair lock.
type FairLockLease struct {
	file       *os.File
	inProcMu   *sync.Mutex
	ticketPath string
	stateDir   string
	action     string
	priority   int
	acquiredAt time.Time
	waitSec    float64
	released   atomic.Bool
}

// Release frees the lock, cleans up the queue ticket, and appends lock hold metrics.
func (l *FairLockLease) Release() {
	if l == nil || !l.released.CompareAndSwap(false, true) {
		return
	}
	holdSec := time.Since(l.acquiredAt).Seconds()
	if holdSec < 0 {
		holdSec = 0
	}
	if l.ticketPath != "" {
		_ = os.Remove(l.ticketPath)
	}
	if l.file != nil {
		_ = syscall.Flock(int(l.file.Fd()), syscall.LOCK_UN)
		_ = l.file.Close()
	}
	if l.inProcMu != nil {
		l.inProcMu.Unlock()
	}
	recordLockHold(l.stateDir, l.action, l.priority, l.waitSec, holdSec)
}

var lockHoldLogMu sync.Mutex

const (
	lockHoldMaxBytes  = 256 << 10
	lockHoldKeepLines = 500
)

func recordLockHold(stateDir, action string, priority int, waitSec, holdSec float64) {
	path := filepath.Join(stateDir, "lock_hold.jsonl")
	_ = os.MkdirAll(stateDir, 0o700)
	entry := LockHoldEntry{
		TS:       float64(time.Now().UnixNano()) / 1e9,
		PID:      os.Getpid(),
		Action:   action,
		Priority: priority,
		WaitSec:  waitSec,
		HoldSec:  holdSec,
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	lockHoldLogMu.Lock()
	defer lockHoldLogMu.Unlock()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	st, serr := f.Stat()
	_ = f.Close()
	if serr == nil && st.Size() > lockHoldMaxBytes {
		trimJSONLLines(path, lockHoldKeepLines)
	}
}

func parseTicketPID(name string) int {
	if !strings.HasSuffix(name, ".ticket") {
		return 0
	}
	parts := strings.Split(strings.TrimSuffix(name, ".ticket"), "_")
	if len(parts) < 4 {
		return 0
	}
	pid, err := strconv.Atoi(parts[2])
	if err != nil {
		return 0
	}
	return pid
}

func listLiveTickets(queueDir string, now time.Time) []string {
	entries, err := os.ReadDir(queueDir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".ticket") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	live := make([]string, 0, len(names))
	for _, name := range names {
		full := filepath.Join(queueDir, name)
		pid := parseTicketPID(name)
		if pid > 0 && !PIDAlive(pid) {
			if st, err := os.Stat(full); err == nil {
				if now.Sub(st.ModTime()).Seconds() >= LockTicketGraceSec {
					_ = os.Remove(full)
					continue
				}
			}
		}
		live = append(live, name)
	}
	return live
}

// AcquireFairLock implements two-level priority + FCFS ticketing on top of dispatch.lock.
// waitDur == 0 performs a pure non-blocking attempt (fails immediately if busy or queue non-empty).
// waitDur < 0 waits until ctx is canceled.
func AcquireFairLock(ctx context.Context, stateDir, action string, priority int, waitDur time.Duration) (*FairLockLease, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	queueDir := filepath.Join(stateDir, "lock_queue")
	if err := os.MkdirAll(queueDir, 0o700); err != nil {
		return nil, false, err
	}
	lockPath := filepath.Join(stateDir, "dispatch.lock")
	mu := stateDirMutex(stateDir)

	// Pure non-blocking mode (e.g. background dismiss-backup-prompt)
	if waitDur == 0 {
		if len(listLiveTickets(queueDir, time.Now())) > 0 {
			return nil, false, nil
		}
		if !mu.TryLock() {
			return nil, false, nil
		}
		lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			mu.Unlock()
			return nil, false, err
		}
		if err := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			_ = lf.Close()
			mu.Unlock()
			if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
				return nil, false, nil
			}
			return nil, false, err
		}
		return &FairLockLease{
			file:       lf,
			inProcMu:   mu,
			stateDir:   stateDir,
			action:     action,
			priority:   priority,
			acquiredAt: time.Now(),
			waitSec:    0,
		}, true, nil
	}

	seq := ticketSeq.Add(1)
	enqueueAt := time.Now()
	ticketName := fmt.Sprintf("%02d_%019d_%d_%06d.ticket", priority, enqueueAt.UnixNano(), os.Getpid(), seq)
	ticketPath := filepath.Join(queueDir, ticketName)
	ticketBody := []byte(fmt.Sprintf("%d %s\n", os.Getpid(), action))
	if err := AtomicWriteFile(ticketPath, ticketBody, 0o600); err != nil {
		return nil, false, fmt.Errorf("写入锁队列票据失败：%w", err)
	}

	var deadline time.Time
	hasDeadline := waitDur > 0
	if hasDeadline {
		deadline = enqueueAt.Add(waitDur)
	}

	lf, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		_ = os.Remove(ticketPath)
		return nil, false, err
	}

	pollInterval := time.Duration(LockQueuePollSec * float64(time.Second))
	for {
		if ctx.Err() != nil {
			_ = lf.Close()
			_ = os.Remove(ticketPath)
			return nil, false, ctx.Err()
		}
		live := listLiveTickets(queueDir, time.Now())
		isHead := len(live) == 0 || live[0] == ticketName
		if isHead && mu.TryLock() {
			if ferr := syscall.Flock(int(lf.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); ferr == nil {
				now := time.Now()
				return &FairLockLease{
					file:       lf,
					inProcMu:   mu,
					ticketPath: ticketPath,
					stateDir:   stateDir,
					action:     action,
					priority:   priority,
					acquiredAt: now,
					waitSec:    now.Sub(enqueueAt).Seconds(),
				}, true, nil
			}
			mu.Unlock()
		}

		sleepFor := pollInterval
		if hasDeadline {
			rem := time.Until(deadline)
			if rem <= 0 {
				_ = lf.Close()
				_ = os.Remove(ticketPath)
				return nil, false, nil
			}
			if rem < sleepFor {
				sleepFor = rem
			}
		}

		timer := time.NewTimer(sleepFor)
		select {
		case <-ctx.Done():
			timer.Stop()
			_ = lf.Close()
			_ = os.Remove(ticketPath)
			return nil, false, ctx.Err()
		case <-timer.C:
		}
	}
}
