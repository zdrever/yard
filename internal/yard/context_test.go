package yard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// assistantLine builds a real-shaped transcript line for an assistant event
// carrying usage. Pass all three usage fields as 0 to simulate a message
// with no meaningful usage (still emits a usage object, just all-zero).
func assistantLine(isSidechain bool, input, cacheCreate, cacheRead int) string {
	obj := map[string]any{
		"parentUuid":  nil,
		"isSidechain": isSidechain,
		"type":        "assistant",
		"uuid":        "11111111-1111-1111-1111-111111111111",
		"timestamp":   "2026-08-27T00:00:00.000Z",
		"message": map[string]any{
			"model": "claude-opus-5",
			"id":    "msg_01",
			"type":  "message",
			"role":  "assistant",
			"content": []any{
				map[string]any{"type": "text", "text": "hello"},
			},
			"usage": map[string]any{
				"input_tokens":                input,
				"cache_creation_input_tokens": cacheCreate,
				"cache_read_input_tokens":     cacheRead,
				"output_tokens":               42,
			},
		},
	}
	b, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return string(b)
}

// assistantLineNoUsage builds an assistant line with no usage object at all.
func assistantLineNoUsage() string {
	obj := map[string]any{
		"type":        "assistant",
		"isSidechain": false,
		"message": map[string]any{
			"model":   "claude-opus-5",
			"role":    "assistant",
			"content": []any{map[string]any{"type": "text", "text": "hi"}},
		},
	}
	b, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func userLine() string {
	obj := map[string]any{
		"type":        "user",
		"isSidechain": false,
		"message": map[string]any{
			"role":    "user",
			"content": "some user text that pads the file out a bit so lines have real width",
		},
	}
	b, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func writeTranscript(t *testing.T, path string, lines []string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	content := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write transcript: %v", err)
	}
}

// TestTranscriptPath is the regression guard for the dotted-worktree bug:
// every worktree cwd in this project's own workflow contains a literal dot
// (e.g. "yard.chore-makefile"), and Claude Code collapses that dot to '-'
// exactly like it does '/'. Do not "simplify" this assertion back to
// preserving the dot — that was the bug, and it shipped once already because
// this test asserted the wrong rule. See transcriptPath's doc comment.
func TestTranscriptPath(t *testing.T) {
	got := transcriptPath("/Users/zach", "/Users/zach/Code/personal/yard.chore-makefile", "abc-123")
	want := "/Users/zach/.claude/projects/-Users-zach-Code-personal-yard-chore-makefile/abc-123.jsonl"
	if got != want {
		t.Errorf("transcriptPath = %q, want %q", got, want)
	}
}

func TestScanTranscriptTailHappyPath(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	writeTranscript(t, path, []string{
		userLine(),
		assistantLine(false, 100, 200, 300),
	})

	got := scanTranscriptTail(path)
	if got == nil {
		t.Fatal("got nil, want a value")
	}
	if want := 600; *got != want {
		t.Errorf("got %d, want %d", *got, want)
	}
}

func TestScanTranscriptTailMultiChunk(t *testing.T) {
	orig := transcriptChunkSize
	transcriptChunkSize = 64
	defer func() { transcriptChunkSize = orig }()

	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	var lines []string
	// The qualifying line sits near the front of the file, well before the
	// tail chunk boundary, forcing several 64-byte backward reads before it
	// is reached.
	lines = append(lines, assistantLine(false, 10, 20, 30))
	for i := 0; i < 20; i++ {
		lines = append(lines, userLine())
	}
	writeTranscript(t, path, lines)

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Size() < int64(transcriptChunkSize)*3 {
		t.Fatalf("fixture too small (%d bytes) to force a multi-chunk scan with chunk size %d", info.Size(), transcriptChunkSize)
	}

	got := scanTranscriptTail(path)
	if got == nil {
		t.Fatal("got nil, want a value")
	}
	if want := 60; *got != want {
		t.Errorf("got %d, want %d", *got, want)
	}
}

func TestScanTranscriptTailTruncatedLastLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	lines := []string{
		assistantLine(false, 5, 5, 5),
		userLine(),
		`{"type":"assistant","message":{"usage":{"input_tok`, // truncated mid-write, no trailing newline
	}
	writeTranscript(t, path, lines)

	got := scanTranscriptTail(path)
	if got == nil {
		t.Fatal("got nil, want the earlier valid record to be found")
	}
	if want := 15; *got != want {
		t.Errorf("got %d, want %d", *got, want)
	}
}

func TestScanTranscriptTailNoQualifyingLine(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	writeTranscript(t, path, []string{
		userLine(),
		userLine(),
		`{"type":"summary","summary":"a title"}`,
	})

	got := scanTranscriptTail(path)
	if got != nil {
		t.Errorf("got %d, want nil", *got)
	}
}

func TestScanTranscriptTailMissingFile(t *testing.T) {
	dir := t.TempDir()
	got := scanTranscriptTail(filepath.Join(dir, "does-not-exist.jsonl"))
	if got != nil {
		t.Errorf("got %d, want nil", *got)
	}
}

func TestScanTranscriptTailEmptyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.jsonl")
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatalf("write empty file: %v", err)
	}

	got := scanTranscriptTail(path)
	if got != nil {
		t.Errorf("got %d, want nil", *got)
	}
}

func TestLoadContextTokensEmptyCWDOrSessionID(t *testing.T) {
	cases := []struct {
		name      string
		cwd       string
		sessionID string
	}{
		{"empty cwd", "", "abc"},
		{"empty sessionID", "/Users/zach/Code/proj", ""},
		{"both empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := LoadContextTokens(tc.cwd, tc.sessionID)
			if got != nil {
				t.Errorf("got %d, want nil", *got)
			}
		})
	}
}

// TestLoadContextTokensEndToEnd resolves through a dotted worktree cwd — the
// real shape every worktree in this project's own workflow has — exercising
// the primary (non-fallback) path. The dot in "yard.chore-makefile" must be
// collapsed to '-' just like the slashes, matching transcriptPath.
func TestLoadContextTokensEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cwd := filepath.Join(tmp, "Code", "personal", "yard.chore-makefile")
	sessionID := "session-xyz"

	// The expected slug is spelled out by hand rather than built by calling
	// transcriptPath's own "/" and "." replacer: reusing that expression here
	// would make this test pass no matter what the collapsing rule became,
	// since "want" and "got" would move together. Do not "simplify" this back
	// to the replacer call — that is exactly the shape of test that let the
	// original dot bug ship green. tmp (from t.TempDir()) never contains a
	// literal dot, so only its slashes need folding here; the cwd suffix's
	// dot-to-dash collapse ("yard.chore-makefile" -> "yard-chore-makefile")
	// is written out literally, pinned the way TestTranscriptPath pins its
	// expected path.
	slug := strings.ReplaceAll(tmp, "/", "-") + "-Code-personal-yard-chore-makefile"
	path := filepath.Join(tmp, ".claude", "projects", slug, sessionID+".jsonl")

	writeTranscript(t, path, []string{
		userLine(),
		assistantLine(false, 1, 2, 3),
	})

	got := LoadContextTokens(cwd, sessionID)
	if got == nil {
		t.Fatal("got nil, want a value")
	}
	if want := 6; *got != want {
		t.Errorf("got %d, want %d", *got, want)
	}
}

// TestLoadContextTokensFallbackBySessionID covers the miss path: the
// transcript is filed under a project directory slug that does NOT match
// what transcriptPath derives from cwd (simulating an upstream slug rule
// yard's derivation still gets wrong in some other way), but LoadContextTokens
// finds it anyway by searching for the session id, since that id is unique.
func TestLoadContextTokensFallbackBySessionID(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cwd := filepath.Join(tmp, "Code", "personal", "yard.feat-mystery")
	sessionID := "session-fallback"

	// Filed under a slug the derivation would never produce, so the primary
	// path is guaranteed to miss.
	otherSlug := "some-other-unrelated-slug"
	path := filepath.Join(tmp, ".claude", "projects", otherSlug, sessionID+".jsonl")
	writeTranscript(t, path, []string{
		userLine(),
		assistantLine(false, 10, 20, 30),
	})

	got := LoadContextTokens(cwd, sessionID)
	if got == nil {
		t.Fatal("got nil, want the fallback to find the transcript by session id")
	}
	if want := 60; *got != want {
		t.Errorf("got %d, want %d", *got, want)
	}
}

// TestLoadContextTokensNoFallbackWhenPrimaryExistsButEmpty asserts the
// narrower reading of "the fallback runs only on a miss": a miss of the
// file, not a miss of a qualifying usage line. When the derived path exists
// but carries no qualifying record, the result must be nil — even though a
// different session's transcript elsewhere would otherwise satisfy the
// glob-by-session-id fallback (it does not, here, because the ids differ,
// but the point under test is that the primary hit short-circuits the
// fallback entirely rather than falling through past an unqualifying file).
func TestLoadContextTokensNoFallbackWhenPrimaryExistsButEmpty(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cwd := filepath.Join(tmp, "Code", "personal", "yard.feat-empty")
	sessionID := "session-empty"
	slug := strings.NewReplacer("/", "-", ".", "-").Replace(cwd)

	// The derived (primary) path exists but has no qualifying line.
	primaryPath := filepath.Join(tmp, ".claude", "projects", slug, sessionID+".jsonl")
	writeTranscript(t, primaryPath, []string{
		userLine(),
		assistantLine(false, 0, 0, 0),
	})

	// A decoy transcript filed under the SAME session id but a different
	// project directory, carrying a large qualifying figure. If the fallback
	// incorrectly fired here, it would find this file and return its figure.
	decoyPath := filepath.Join(tmp, ".claude", "projects", "decoy-unrelated-slug", sessionID+".jsonl")
	writeTranscript(t, decoyPath, []string{
		assistantLine(false, 9000, 9000, 9000),
	})

	got := LoadContextTokens(cwd, sessionID)
	if got != nil {
		t.Errorf("got %d, want nil (fallback must not fire when the primary transcript exists)", *got)
	}
}

// TestLoadContextTokensNoTranscriptAnywhere covers the case where neither
// the primary path nor any fallback candidate exists.
func TestLoadContextTokensNoTranscriptAnywhere(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)

	cwd := filepath.Join(tmp, "Code", "personal", "yard.feat-nowhere")
	sessionID := "session-nowhere"

	got := LoadContextTokens(cwd, sessionID)
	if got != nil {
		t.Errorf("got %d, want nil", *got)
	}
}

func TestScanTranscriptTailSkipsSidechain(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	writeTranscript(t, path, []string{
		assistantLine(false, 7, 8, 9), // the main session's own last usage
		userLine(),
		assistantLine(true, 1000, 1000, 1000), // a subagent turn, much larger, must be skipped
	})

	got := scanTranscriptTail(path)
	if got == nil {
		t.Fatal("got nil, want the earlier non-sidechain record to be found")
	}
	if want := 24; *got != want {
		t.Errorf("got %d, want %d (the non-sidechain record, not the sidechain one)", *got, want)
	}
}

func TestScanTranscriptTailAllZeroUsageGuard(t *testing.T) {
	t.Run("falls back to an earlier valid record", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "session.jsonl")
		writeTranscript(t, path, []string{
			assistantLine(false, 4, 5, 6),
			assistantLine(false, 0, 0, 0), // present but all-zero usage
			assistantLineNoUsage(),        // usage absent entirely
		})

		got := scanTranscriptTail(path)
		if got == nil {
			t.Fatal("got nil, want the earlier valid record to be found")
		}
		if want := 15; *got != want {
			t.Errorf("got %d, want %d", *got, want)
		}
	})

	t.Run("not found when nothing else qualifies", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "session.jsonl")
		writeTranscript(t, path, []string{
			userLine(),
			assistantLine(false, 0, 0, 0),
			assistantLineNoUsage(),
		})

		got := scanTranscriptTail(path)
		if got != nil {
			t.Errorf("got %d, want nil", *got)
		}
	})
}
