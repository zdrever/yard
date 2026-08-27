//go:build smoke

package term

import (
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestSmokeYardBinary drives the real yard binary on a pty and prints the
// frames it renders. Manual harness: go test -tags smoke ./internal/term/ -run Smoke -v
func TestSmokeYardBinary(t *testing.T) {
	// Swap to exec.Command("../../yard") to nest the real orchestrator; `cat`
	// keeps the default run fast and free.
	cmd := exec.Command("../../yard", "--term", "cat")
	cmd.Dir = "."
	term, err := New(cmd, 100, 28)
	if err != nil {
		t.Fatalf("start yard: %v", err)
	}
	defer term.Close()

	frame := func(label string) {
		t.Logf("\n===== %s =====\n%s\n", label, strings.TrimRight(term.Render(), " \n"))
	}

	time.Sleep(2500 * time.Millisecond)
	frame("lanes tab")

	_ = term.Send([]byte("2"))
	time.Sleep(1200 * time.Millisecond)
	frame("beads tab")

	_ = term.Send([]byte("3"))
	time.Sleep(1500 * time.Millisecond)
	_ = term.Send([]byte("embedded terminal works\r"))
	time.Sleep(1200 * time.Millisecond)
	frame("terminal tab (nested child)")

	_ = term.Send([]byte{0x0f}) // ctrl+o releases focus
	time.Sleep(400 * time.Millisecond)
	_ = term.Send([]byte("q"))
}
