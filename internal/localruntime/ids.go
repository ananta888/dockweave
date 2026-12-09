package localruntime

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/unix"
)

// Allocation is one agent's local identity.
type Allocation struct {
	UID int `json:"uid"`
	GID int `json:"gid"`
}

type idFile struct {
	Start int                   `json:"start"`
	End   int                   `json:"end"`
	IDs   map[string]Allocation `json:"ids"`
}

// IDAllocator hands out stable, collision-free UID/GID pairs per agent and
// persists them as JSON. It is safe for concurrent use within one process and
// uses an exclusive file lock across processes.
type IDAllocator struct {
	path  string
	start int
	end   int
	mu    sync.Mutex
}

// OpenIDAllocator opens (or creates) an allocator at path. start/end are
// inclusive; pass 0 for the defaults (200000..299999).
func OpenIDAllocator(path string, start, end int) (*IDAllocator, error) {
	if start == 0 && end == 0 {
		start, end = DefaultUIDRangeStart, DefaultUIDRangeEnd
	}
	if start <= 0 || end < start {
		return nil, fmt.Errorf("invalid uid range %d..%d", start, end)
	}
	if start < 1000 {
		return nil, fmt.Errorf("uid range must stay above system uids (start=%d)", start)
	}
	a := &IDAllocator{path: path, start: start, end: end}
	if err := a.withLock(func(f *idFile) error { return nil }); err != nil {
		return nil, err
	}
	return a, nil
}

// Allocate returns the agent's identity, creating it if needed. Idempotent.
func (a *IDAllocator) Allocate(agentID string) (Allocation, error) {
	if agentID == "" {
		return Allocation{}, errors.New("agent id is required")
	}
	var out Allocation
	err := a.withLock(func(f *idFile) error {
		if cur, ok := f.IDs[agentID]; ok {
			out = cur
			return nil
		}
		used := make(map[int]bool, len(f.IDs))
		for _, v := range f.IDs {
			used[v.UID] = true
		}
		for id := f.Start; id <= f.End; id++ {
			if used[id] {
				continue
			}
			out = Allocation{UID: id, GID: id}
			f.IDs[agentID] = out
			return nil
		}
		return fmt.Errorf("uid range %d..%d exhausted", f.Start, f.End)
	})
	return out, err
}

// Release frees the agent's identity. Unknown agents are a no-op.
func (a *IDAllocator) Release(agentID string) error {
	return a.withLock(func(f *idFile) error {
		delete(f.IDs, agentID)
		return nil
	})
}

// Lookup returns the agent's identity without allocating.
func (a *IDAllocator) Lookup(agentID string) (Allocation, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := a.read()
	if err != nil {
		return Allocation{}, false
	}
	v, ok := f.IDs[agentID]
	return v, ok
}

// Snapshot returns a copy of all allocations (for status/audit).
func (a *IDAllocator) Snapshot() (map[string]Allocation, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, err := a.read()
	if err != nil {
		return nil, err
	}
	out := make(map[string]Allocation, len(f.IDs))
	for k, v := range f.IDs {
		out[k] = v
	}
	return out, nil
}

// withLock serializes access across processes and applies fn to the loaded
// state, persisting it when fn succeeds.
func (a *IDAllocator) withLock(fn func(*idFile) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return fmt.Errorf("create allocator dir: %w", err)
	}
	lock, err := os.OpenFile(a.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open allocator lock: %w", err)
	}
	defer lock.Close()
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX); err != nil {
		return fmt.Errorf("lock allocator: %w", err)
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN) //nolint:errcheck

	f, err := a.readLocked()
	if err != nil {
		return err
	}
	if err := fn(f); err != nil {
		return err
	}
	return a.writeLocked(f)
}

func (a *IDAllocator) read() (*idFile, error) {
	f, err := a.readLocked()
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (a *IDAllocator) readLocked() (*idFile, error) {
	b, err := os.ReadFile(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return &idFile{Start: a.start, End: a.end, IDs: map[string]Allocation{}}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read allocator: %w", err)
	}
	var f idFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("parse allocator: %w", err)
	}
	if f.IDs == nil {
		f.IDs = map[string]Allocation{}
	}
	if f.Start == 0 {
		f.Start, f.End = a.start, a.end
	}
	return &f, nil
}

func (a *IDAllocator) writeLocked(f *idFile) error {
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(a.path), "."+filepath.Base(a.path)+".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, a.path)
}
