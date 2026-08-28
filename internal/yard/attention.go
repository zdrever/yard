package yard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Attention is a signal that a session is blocked waiting on a human. The
// session registry cannot express this — its Status is only idle/busy/shell,
// and a session parked on a permission prompt reads the same as one that has
// finished its work. A Notification hook drops a file here instead; see
// hooks/attention.sh.
type Attention struct {
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	Message   string `json:"message"`
	At        int64  `json:"at"` // unix millis

	// path is the file this record was read from, kept so pruneAttention can
	// remove the file itself rather than guess its name from the session id.
	path string
}

func (a Attention) Age() time.Duration {
	if a.At == 0 {
		return 0
	}
	return time.Since(time.UnixMilli(a.At))
}

// AttentionDir is where the Notification hook drops its files. Cleared by the
// matching Stop/UserPromptSubmit hook once the human has responded.
func AttentionDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "attention")
}

// LoadAttention reads all outstanding attention signals, keyed by session id.
func LoadAttention() (map[string]Attention, error) {
	dir := AttentionDir()
	if dir == "" {
		return nil, nil
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	out := make(map[string]Attention, len(paths))
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var a Attention
		if err := json.Unmarshal(raw, &a); err != nil {
			continue
		}
		if a.SessionID == "" {
			// Fall back to the filename, which the hook names by session id.
			a.SessionID = filepath.Base(path[:len(path)-len(".json")])
		}
		a.path = path
		out[a.SessionID] = a
	}
	return out, nil
}

// attentionGrace is how long an attention file with no registry entry at all
// may linger before pruneAttention concludes its session is gone rather than
// not yet scanned. Generous on purpose: a wrong prune silences a real flag,
// while a kept stray costs nothing — LoadSessions ignores it anyway.
const attentionGrace = time.Hour

// pruneAttention removes attention files that no session will ever clear. The
// clear side of the contract in hooks/attention.sh rides the Stop and
// UserPromptSubmit hooks, so a session killed hard fires neither and its file
// stays behind forever.
//
// An entry goes when the registry pins its session to a pid that is dead, or
// when it has no registry entry and is older than attentionGrace — a session
// can only raise attention after Claude Code has registered it, so on an old
// file "no entry" means the registry was cleaned without the Stop hook firing.
// A live session's entry is never touched, whatever its age.
//
// registryIntact reports that every registry file was read and parsed. When it
// is false, "no entry" may mean an unreadable entry rather than a dead session,
// so the age-based prune stands down for the scan; confirmed-dead pids parsed
// fine and are still swept.
//
// This is the one write in yard, and it stays inside yard's own drop
// directory: the files removed are exactly the ones LoadSessions already
// ignores, so nothing the dashboard shows can change.
func pruneAttention(attention map[string]Attention, live, dead map[string]bool, registryIntact bool) {
	for id, a := range attention {
		if live[id] || a.path == "" {
			continue
		}
		if !dead[id] && (!registryIntact || a.Age() < attentionGrace) {
			continue
		}
		os.Remove(a.path)
		delete(attention, id)
	}
}
