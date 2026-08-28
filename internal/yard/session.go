package yard

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"syscall"
	"time"
)

// Session is one Claude Code process, as published by the CLI into
// ~/.claude/sessions/<pid>.json. The registry is written by Claude Code itself
// and refreshed within seconds, so yard never has to scrape a terminal.
type Session struct {
	PID             int    `json:"pid"`
	SessionID       string `json:"sessionId"`
	CWD             string `json:"cwd"`
	StartedAt       int64  `json:"startedAt"`
	Version         string `json:"version"`
	Kind            string `json:"kind"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	UpdatedAt       int64  `json:"updatedAt"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
	SocketPath      string `json:"messagingSocketPath"`

	// Attention is populated from the attention drop directory, not the
	// registry. The registry's Status only distinguishes idle/busy/shell and
	// cannot tell us a session is parked waiting on a human.
	Attention *Attention `json:"-"`
}

// StatusAge is how long the session has been sitting in its current status.
func (s Session) StatusAge() time.Duration {
	if s.StatusUpdatedAt == 0 {
		return 0
	}
	return time.Since(time.UnixMilli(s.StatusUpdatedAt))
}

// Live reports whether the process behind this registry entry still exists.
// Claude Code does not always clean up on a hard kill, so a stale file can
// outlive its process and would otherwise show as a phantom lane occupant.
func (s Session) Live() bool {
	if s.PID <= 0 {
		return false
	}
	proc, err := os.FindProcess(s.PID)
	if err != nil {
		return false
	}
	// On Unix FindProcess always succeeds; signal 0 is the actual liveness
	// probe. EPERM means the process exists but we may not signal it, which
	// still answers the question we are asking — only ESRCH means it is gone.
	err = proc.Signal(syscall.Signal(0))
	return err == nil || errors.Is(err, syscall.EPERM)
}

// SessionsDir is where the Claude Code CLI publishes its session registry.
func SessionsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "sessions")
}

// LoadSessions reads every live session from the registry. Stale entries whose
// process has exited are dropped, and attention files left behind by dead
// sessions are pruned while we are here — a hard-killed session never fires
// the hook that would have cleared its own. Entries are returned
// newest-status-first.
func LoadSessions() ([]Session, error) {
	dir := SessionsDir()
	if dir == "" {
		return nil, nil
	}
	entries, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}

	attention, _ := LoadAttention()

	// live and dead partition the registry's session ids by whether the pid
	// behind each still exists; pruneAttention routes on the difference. A
	// restarted session can appear on both sides under one id — its old
	// registry file names a dead pid — and live wins.
	live := make(map[string]bool)
	dead := make(map[string]bool)
	registryIntact := true

	var out []Session
	for _, path := range entries {
		raw, err := os.ReadFile(path)
		if err != nil {
			registryIntact = false
			continue // a session exiting mid-scan is normal, not an error
		}
		var s Session
		if err := json.Unmarshal(raw, &s); err != nil {
			registryIntact = false
			continue
		}
		if !s.Live() {
			if s.SessionID != "" {
				dead[s.SessionID] = true
			}
			continue
		}
		if s.SessionID != "" {
			live[s.SessionID] = true
		}
		if a, ok := attention[s.SessionID]; ok {
			s.Attention = &a
		}
		out = append(out, s)
	}

	pruneAttention(attention, live, dead, registryIntact)

	sort.Slice(out, func(i, j int) bool {
		return out[i].StatusUpdatedAt > out[j].StatusUpdatedAt
	})
	return out, nil
}
