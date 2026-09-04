package yard

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// The whole point of MarshalJSON on Session is an asymmetry: attention goes
// out on serialization but must never come back in on deserialization, or a
// registry file with a stray "attention" key could impersonate a real
// signal. Round-trip through both directions and check each half.
func TestSessionMarshalJSONIsAsymmetric(t *testing.T) {
	s := Session{
		PID:       123,
		SessionID: "s-1",
		CWD:       "/repo",
		Status:    "idle",
		Attention: &Attention{SessionID: "s-1", CWD: "/repo", Message: "needs you", At: 42},
	}

	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}

	// Out: the object appears, with just message and at.
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	att, ok := decoded["attention"].(map[string]any)
	if !ok {
		t.Fatalf("marshaled output has no attention object: %s", raw)
	}
	if att["message"] != "needs you" {
		t.Errorf("attention.message = %v, want %q", att["message"], "needs you")
	}
	if att["at"] != float64(42) {
		t.Errorf("attention.at = %v, want 42", att["at"])
	}
	if _, ok := att["sessionId"]; ok {
		t.Errorf("attention.sessionId should not appear, it duplicates the parent session: %s", raw)
	}
	if _, ok := att["cwd"]; ok {
		t.Errorf("attention.cwd should not appear, it duplicates the parent session: %s", raw)
	}

	// In: unmarshalling that same JSON must not repopulate Attention. This is
	// the constraint that makes a plain `json:"attention"` tag wrong — a
	// registry file happens to carry the same key today, and it must not be
	// read back in as a real signal.
	var roundTripped Session
	if err := json.Unmarshal(raw, &roundTripped); err != nil {
		t.Fatal(err)
	}
	if roundTripped.Attention != nil {
		t.Errorf("unmarshal must not repopulate Attention from JSON, got %+v", roundTripped.Attention)
	}
}

func TestSessionMarshalJSONOmitsAttentionWhenNil(t *testing.T) {
	s := Session{PID: 1, SessionID: "s-1"}

	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}

	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["attention"]; ok {
		t.Errorf("attention should be omitted entirely when nil, got %s", raw)
	}
}

// jobId is registry data, not a signal that could be impersonated (contrast
// Attention's "-" tag), so a plain tag parsing it in on unmarshal is correct.
// This unmarshals literal registry-shaped JSON — not a marshaled Session —
// because the point is to prove the tag matches the key the CLI actually
// publishes.
func TestSessionUnmarshalReadsJobIDForBackgroundSessions(t *testing.T) {
	raw := `{"pid":92546,"sessionId":"1d62f07b-cd2f-4b84-8a32-d0e4878da330","cwd":"/repo","kind":"bg","name":"deliver yard lanes","agent":"conductor","jobId":"1d62f07b","status":"busy"}`

	var s Session
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	if s.Kind != "bg" {
		t.Errorf("Kind = %q, want %q", s.Kind, "bg")
	}
	if s.JobID != "1d62f07b" {
		t.Errorf("JobID = %q, want %q", s.JobID, "1d62f07b")
	}
}

// An interactive registry entry publishes no jobId key at all. Unmarshalling
// it must leave JobID empty rather than erroring or defaulting to something
// derived from SessionID.
func TestSessionUnmarshalLeavesJobIDEmptyForInteractiveSessions(t *testing.T) {
	raw := `{"pid":123,"sessionId":"sess-interactive","cwd":"/repo","kind":"interactive","status":"idle"}`

	var s Session
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		t.Fatal(err)
	}
	if s.JobID != "" {
		t.Errorf("JobID = %q, want empty for an interactive session", s.JobID)
	}
}

// JobID marshals out under the CLI's own key so a --json consumer can reach
// the same attach path yard's UI does, and is omitted entirely when empty —
// the same omitempty contract ContextTokens uses, so an interactive session
// does not read as "has a job id, it's just blank".
func TestSessionMarshalJSONCarriesJobID(t *testing.T) {
	s := Session{PID: 1, SessionID: "s-1", Kind: "bg", JobID: "job-1"}

	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["jobId"] != "job-1" {
		t.Errorf("jobId = %v, want %q: %s", decoded["jobId"], "job-1", raw)
	}

	empty := Session{PID: 1, SessionID: "s-1"}
	raw, err = json.Marshal(empty)
	if err != nil {
		t.Fatal(err)
	}
	decoded = nil
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, ok := decoded["jobId"]; ok {
		t.Errorf("jobId should be omitted entirely when empty, got %s", raw)
	}
}

// The transcript tail scan has left LoadSessions: occupancy is handed in from
// the slow tick instead. The second half is the load-bearing one — a real
// transcript sits on disk where LoadContextTokens would find it, and
// LoadSessions(nil) must still report no figure.
func TestLoadSessionsTakesContextTokensAndDoesNotScan(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	cwd := filepath.Join(home, "Code", "repo")
	writeSessionCWD(t, "s-ctx", cwd)
	writeTranscript(t, transcriptPath(home, cwd, "s-ctx"), []string{
		userLine(),
		assistantLine(false, 1, 2, 3),
	})
	// The premise: that transcript really is findable, so the nil case below
	// is proving the scan is gone rather than that the fixture was wrong.
	if got := LoadContextTokens(cwd, "s-ctx"); got == nil || *got != 6 {
		t.Fatalf("fixture transcript should read as 6 tokens, got %v", got)
	}

	n := 4242
	sessions, err := LoadSessions(map[string]*int{"s-ctx": &n})
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %+v, want just s-ctx", sessions)
	}
	if got := sessions[0].ContextTokens; got == nil || *got != n {
		t.Errorf("ContextTokens = %v, want the supplied %d", got, n)
	}

	sessions, err = LoadSessions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 {
		t.Fatalf("sessions = %+v, want just s-ctx", sessions)
	}
	if got := sessions[0].ContextTokens; got != nil {
		t.Errorf("ContextTokens = %d with no map supplied; LoadSessions must not scan", *got)
	}
}
