package localruntime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// RunState is persisted in <layout>/run/state.json so a daemon restart can
// recognize a running local agent without guessing.
type RunState struct {
	AgentID   string    `json:"agent_id"`
	PID       int       `json:"pid"`
	Started   time.Time `json:"started"`
	StartTick uint64    `json:"start_tick,omitempty"`
	Rootless  bool      `json:"rootless"`
}

// ReconcileResult describes one local agent found on disk.
type ReconcileResult struct {
	AgentID string `json:"agent_id"`
	PID     int    `json:"pid,omitempty"`
	Status  string `json:"status"` // running|stale|pid_reused|missing_state|invalid_state
	Detail  string `json:"detail,omitempty"`
}

func writeRunState(layout Layout, st RunState) error {
	if err := os.MkdirAll(layout.Run, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(layout.Run, "state.json"), append(b, '\n'), 0o600)
}

func removeRunState(layout Layout) {
	_ = os.Remove(filepath.Join(layout.Run, "state.json"))
}

func unixKillZero(pid int) error { return unix.Kill(pid, 0) }

// Reconcile scans root for local agents and reports their process state. It
// never signals or kills processes.
func Reconcile(root string) ([]ReconcileResult, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan local root: %w", err)
	}
	var out []ReconcileResult
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		layout := NewLayout(root, e.Name())
		res := ReconcileResult{AgentID: e.Name()}
		b, err := os.ReadFile(filepath.Join(layout.Run, "state.json"))
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			res.Status, res.Detail = "invalid_state", err.Error()
			out = append(out, res)
			continue
		}
		var st RunState
		if err := json.Unmarshal(b, &st); err != nil {
			res.Status, res.Detail = "invalid_state", err.Error()
			out = append(out, res)
			continue
		}
		res.PID = st.PID
		if st.PID <= 0 {
			res.Status = "invalid_state"
			out = append(out, res)
			continue
		}
		if err := unixKillZero(st.PID); err != nil {
			res.Status, res.Detail = "stale", "pid not running"
			out = append(out, res)
			continue
		}
		if st.StartTick > 0 {
			if cur, ok := procStartTick(st.PID); ok && cur != st.StartTick {
				res.Status, res.Detail = "pid_reused", "process start time changed"
				out = append(out, res)
				continue
			}
		}
		res.Status = "running"
		out = append(out, res)
	}
	return out, nil
}

func procStartTick(pid int) (uint64, bool) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, false
	}
	// Fields after the parenthesized command name start at field 3. Start
	// time is field 22, i.e. index 19 after the command.
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+2 >= len(s) {
		return 0, false
	}
	fields := strings.Fields(s[i+2:])
	if len(fields) < 20 {
		return 0, false
	}
	v, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}
