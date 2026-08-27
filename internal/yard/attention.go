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
		out[a.SessionID] = a
	}
	return out, nil
}
