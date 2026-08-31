package yard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fakeHome points $HOME at a temp dir so the loaders read a hermetic
// ~/.claude, and returns the attention directory within it. The directory
// comes from AttentionDir itself so the test cannot drift from the layout
// production code actually reads.
func fakeHome(t *testing.T) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	dir := AttentionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func writeAttention(t *testing.T, dir, sessionID string, at time.Time) string {
	t.Helper()
	path := filepath.Join(dir, sessionID+".json")
	a := Attention{SessionID: sessionID, Message: "needs you", At: at.UnixMilli()}
	raw, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeSession(t *testing.T, sessionID string, pid int) {
	t.Helper()
	dir := SessionsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(Session{PID: pid, SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, sessionID+".json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

// deadPID is far above any real pid on macOS or Linux, so signalling it
// reliably answers ESRCH.
const deadPID = 1 << 30

func TestPruneAttention(t *testing.T) {
	dir := fakeHome(t)
	now := time.Now()
	old := now.Add(-2 * attentionGrace)

	kept := map[string]string{
		"s-live":          writeAttention(t, dir, "s-live", old),          // live, however old
		"s-unknown-young": writeAttention(t, dir, "s-unknown-young", now), // registry may not have caught up
	}
	pruned := map[string]string{
		"s-dead":        writeAttention(t, dir, "s-dead", now), // pid confirmed gone, age irrelevant
		"s-unknown-old": writeAttention(t, dir, "s-unknown-old", old),
	}

	attention, err := LoadAttention()
	if err != nil {
		t.Fatal(err)
	}
	pruneAttention(attention,
		map[string]bool{"s-live": true},
		map[string]bool{"s-dead": true},
		true)

	for id, path := range kept {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s should have survived the prune: %v", id, err)
		}
		if _, ok := attention[id]; !ok {
			t.Errorf("%s should still be in the map", id)
		}
	}
	for id, path := range pruned {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s should have been pruned, stat err = %v", id, err)
		}
		if _, ok := attention[id]; ok {
			t.Errorf("%s should have been dropped from the map", id)
		}
	}
}

// A restarted session leaves an old registry file with a dead pid alongside
// its live one, under the same session id. Live must win or the restart
// prunes its own flag.
func TestPruneAttentionLiveBeatsDead(t *testing.T) {
	dir := fakeHome(t)
	path := writeAttention(t, dir, "s-1", time.Now())

	attention, err := LoadAttention()
	if err != nil {
		t.Fatal(err)
	}
	pruneAttention(attention, map[string]bool{"s-1": true}, map[string]bool{"s-1": true}, true)

	if _, err := os.Stat(path); err != nil {
		t.Errorf("attention for a live session must survive: %v", err)
	}
}

func TestLoadSessionsPrunesStaleAttention(t *testing.T) {
	dir := fakeHome(t)
	now := time.Now()
	old := now.Add(-2 * attentionGrace)

	writeSession(t, "s-live", os.Getpid())
	writeSession(t, "s-dead", deadPID)

	liveFile := writeAttention(t, dir, "s-live", now)
	deadFile := writeAttention(t, dir, "s-dead", now)
	strayFile := writeAttention(t, dir, "s-stray", old)

	sessions, err := LoadSessions(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 1 || sessions[0].SessionID != "s-live" {
		t.Fatalf("sessions = %+v, want just s-live", sessions)
	}
	if sessions[0].Attention == nil {
		t.Error("the live session should carry its attention flag")
	}
	if _, err := os.Stat(liveFile); err != nil {
		t.Errorf("live session's attention file must survive: %v", err)
	}
	for _, path := range []string{deadFile, strayFile} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s should have been pruned, stat err = %v", filepath.Base(path), err)
		}
	}
}

// A registry file that cannot be parsed means "no registry entry" is no longer
// trustworthy: the unreadable entry could be a live session. The age-based
// prune must stand down for the scan, while confirmed-dead pids still go.
func TestUnreadableRegistrySuppressesAgePrune(t *testing.T) {
	dir := fakeHome(t)
	old := time.Now().Add(-2 * attentionGrace)

	writeSession(t, "s-dead", deadPID)
	if err := os.MkdirAll(SessionsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(SessionsDir(), "garbage.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}

	strayFile := writeAttention(t, dir, "s-stray", old)
	deadFile := writeAttention(t, dir, "s-dead", old)

	if _, err := LoadSessions(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(strayFile); err != nil {
		t.Errorf("stray must survive while the registry is unreadable: %v", err)
	}
	if _, err := os.Stat(deadFile); !os.IsNotExist(err) {
		t.Errorf("a confirmed-dead pid should still be pruned, stat err = %v", err)
	}
}
