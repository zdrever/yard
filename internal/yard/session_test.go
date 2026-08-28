package yard

import (
	"encoding/json"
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
