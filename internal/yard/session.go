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
	PID       int    `json:"pid"`
	SessionID string `json:"sessionId"`
	CWD       string `json:"cwd"`
	StartedAt int64  `json:"startedAt"`
	Version   string `json:"version"`
	Kind      string `json:"kind"`
	// JobID is only published for a bg session (Kind == "bg") -- it is the
	// id claude attach takes. A bg session refuses claude --resume
	// <sessionId> outright ("Use claude agents to find and attach to it, or
	// add --fork-session to branch off a copy"), so this is the only handle
	// by which a background crew can be reopened. It is CLI-published data
	// and must be read verbatim from this field, never derived from
	// SessionID: in today's registry jobId happens to equal SessionID's
	// first eight characters, but that is an accident of the current
	// implementation, not a contract, and deriving it would silently break
	// the moment that coincidence stops holding.
	JobID           string `json:"jobId,omitempty"`
	Name            string `json:"name"`
	Status          string `json:"status"`
	UpdatedAt       int64  `json:"updatedAt"`
	StatusUpdatedAt int64  `json:"statusUpdatedAt"`
	SocketPath      string `json:"messagingSocketPath"`

	// Attention is populated from the attention drop directory, not the
	// registry. The registry's Status only distinguishes idle/busy/shell and
	// cannot tell us a session is parked waiting on a human.
	//
	// The tag stays "-" on purpose: it stops a registry file being unmarshalled
	// straight into this field, which would let a stray "attention" key in
	// ~/.claude/sessions/*.json impersonate a real signal. MarshalJSON below
	// serializes it on the way out regardless — the asymmetry is deliberate,
	// see its comment.
	Attention *Attention `json:"-"`

	// ContextTokens is the token occupancy of the session's context window, read
	// from the last assistant message's usage in its transcript. It is an
	// absolute count, not a percentage — see context.go's doc comment for why a
	// percentage cannot be honestly computed. Nil means no figure could be
	// derived: no transcript, an unreadable or empty file, or no assistant
	// message carrying usage.
	ContextTokens *int `json:"contextTokens,omitempty"`
}

// sessionAttention is the --json shape of an outstanding attention signal. It
// carries only what agents/yard.md documents and the plain renderer already
// uses (the message, plus when it was raised) — SessionID and CWD are on the
// parent Session already, and path is unexported so it never marshals.
type sessionAttention struct {
	Message string `json:"message"`
	At      int64  `json:"at"`
}

// MarshalJSON serializes Attention onto the session even though its own tag
// is "-". The two directions are not symmetric on purpose: a registry file
// must never populate Attention on unmarshal (see the field comment), but
// the --json dashboard output must carry it, or agents/yard.md's documented
// contract — "sessions[].attention is the field that means a human is
// blocked" — points at a field that never appears. A type alias avoids
// recursing back into this method.
func (s Session) MarshalJSON() ([]byte, error) {
	type alias Session
	out := struct {
		alias
		Attention *sessionAttention `json:"attention,omitempty"`
	}{alias: alias(s)}
	if s.Attention != nil {
		out.Attention = &sessionAttention{Message: s.Attention.Message, At: s.Attention.At}
	}
	return json.Marshal(out)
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
//
// contextTokens supplies context-window occupancy keyed by session id, rather
// than being read here: the transcript tail scan is bounded at
// transcriptMaxScanBytes per session, which is slow-tick work and must not be
// paid on every fast tick. It is gathered once on the slow tick (see
// contextMap) and handed in. A nil map yields no figures at all, which is what
// the first paint shows before the first snapshot lands.
func LoadSessions(contextTokens map[string]*int) ([]Session, error) {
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
		s.ContextTokens = contextTokens[s.SessionID]
		out = append(out, s)
	}

	pruneAttention(attention, live, dead, registryIntact)

	sort.Slice(out, func(i, j int) bool {
		return out[i].StatusUpdatedAt > out[j].StatusUpdatedAt
	})
	return out, nil
}
