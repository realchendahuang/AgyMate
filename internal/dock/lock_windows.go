//go:build windows

package dock

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

var (
	winLockMu  sync.Mutex
	winLockMap = map[string]*sync.Mutex{}
)

func stateDirMutex(stateDir string) *sync.Mutex {
	key := filepath.Clean(stateDir)
	winLockMu.Lock()
	defer winLockMu.Unlock()
	m, ok := winLockMap[key]
	if !ok {
		m = &sync.Mutex{}
		winLockMap[key] = m
	}
	return m
}

// PIDAlive checks whether pid matches the current process on Windows (best-effort stub).
func PIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return pid == os.Getpid()
}

// FairLockLease represents an acquired in-process lock on Windows.
type FairLockLease struct {
	mu       *sync.Mutex
	released atomic.Bool
}

// Release releases the lock.
func (l *FairLockLease) Release() {
	if l == nil || !l.released.CompareAndSwap(false, true) {
		return
	}
	if l.mu != nil {
		l.mu.Unlock()
	}
}

// AcquireFairLock acquires an in-process mutex on Windows so cross-platform builds remain Pure Go.
func AcquireFairLock(ctx context.Context, stateDir, _ string, _ int, waitDur time.Duration) (*FairLockLease, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	mu := stateDirMutex(stateDir)
	if waitDur == 0 {
		if !mu.TryLock() {
			return nil, false, nil
		}
		return &FairLockLease{mu: mu}, true, nil
	}
	var deadline time.Time
	hasDeadline := waitDur > 0
	if hasDeadline {
		deadline = time.Now().Add(waitDur)
	}
	for {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if mu.TryLock() {
			return &FairLockLease{mu: mu}, true, nil
		}
		if hasDeadline && time.Now().After(deadline) {
			return nil, false, nil
		}
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, false, ctx.Err()
		case <-timer.C:
		}
	}
}
