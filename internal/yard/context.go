package yard

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// transcriptChunkSize is how many bytes LoadContextTokens reads per backward
// step when scanning a session transcript for its last usage record. A
// package-level var (not a const) so a test can shrink it to force the
// multi-chunk backward-scan path without a multi-megabyte fixture.
var transcriptChunkSize = 64 * 1024

// transcriptMaxScanBytes bounds how much of a transcript LoadContextTokens
// will read backward before giving up. Decision 5 calls this "slow-tick
// work, not per-frame" — a corrupt transcript, or one with no qualifying
// line anywhere, must not turn a bounded tail read into a full-file scan on
// every refresh.
const transcriptMaxScanBytes = 8 * 1024 * 1024

// transcriptEntry is the subset of a transcript line yard cares about.
// Other line shapes (type "user", "summary", ...) and other fields on an
// assistant line simply decode to their zero value rather than erroring.
type transcriptEntry struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

// LoadContextTokens returns the token occupancy of a session's context
// window, read from the last qualifying assistant usage record in its
// transcript. It degrades to nil on any failure: an unresolvable home
// directory, an empty cwd or sessionID, a missing/unreadable/empty
// transcript, or no qualifying record anywhere in the file. It never
// returns an error and never panics — this is decoration for a dashboard
// render, not something a refresh may block or fail over.
//
// Occupancy is reported as absolute tokens, not a percentage: the transcript
// records a model name (e.g. "claude-opus-5") with no marker for whether the
// session is running on an extended context window, so a denominator is not
// honestly derivable from the data available.
//
// transcriptPath's slug derivation is undocumented upstream and has already
// been wrong once (see its doc comment), so it is not trusted alone: when
// the derived project directory does not contain sessionID+".jsonl",
// LoadContextTokens falls back to searching every directory under
// ~/.claude/projects for that filename — the session id is unique, so a
// match there is authoritative regardless of how the slug was derived. The
// fallback runs only on a miss of the file itself; a transcript that exists
// at the derived path but carries no qualifying line returns nil without
// triggering the fallback, so a real "no figure yet" is never papered over
// by some other session's file.
func LoadContextTokens(cwd, sessionID string) *int {
	if cwd == "" || sessionID == "" {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}

	primary := transcriptPath(home, cwd, sessionID)
	if _, err := os.Stat(primary); err == nil {
		return scanTranscriptTail(primary)
	}

	projectsDir := filepath.Join(home, ".claude", "projects")
	matches, err := filepath.Glob(filepath.Join(projectsDir, "*"))
	if err != nil {
		return nil
	}
	for _, dir := range matches {
		candidate := filepath.Join(dir, sessionID+".jsonl")
		if _, err := os.Stat(candidate); err == nil {
			return scanTranscriptTail(candidate)
		}
	}
	return nil
}

// transcriptPath derives the path Claude Code writes a session's transcript
// to. slug is cwd with both '/' and '.' replaced by '-' — a worktree cwd like
// "repo.feat-x" has its dot collapsed the same as its slashes are. This rule
// is undocumented upstream (verified on disk: no directory under
// ~/.claude/projects contains a literal dot) and has already been got wrong
// once, so LoadContextTokens does not trust this derivation alone — see its
// fallback.
func transcriptPath(home, cwd, sessionID string) string {
	slug := strings.NewReplacer("/", "-", ".", "-").Replace(cwd)
	return filepath.Join(home, ".claude", "projects", slug, sessionID+".jsonl")
}

// scanTranscriptTail reads path backward in transcriptChunkSize chunks,
// looking for the last line whose usage record qualifies (see
// parseQualifyingLine). It stops at the first hit — since the scan runs
// backward, that is the last qualifying event in the file — or once
// transcriptMaxScanBytes have been read, or at byte 0 of the file, whichever
// comes first.
func scanTranscriptTail(path string) *int {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil
	}
	size := info.Size()
	if size <= 0 {
		return nil
	}

	// The scan never needs more than the last `limit` bytes of the file, so
	// allocate that once, up front, and fill it backward in place: each
	// chunk read lands directly at its final position via ReadAt, with no
	// append and no re-copying of bytes already read. buf[i] corresponds to
	// file byte bufStart+i, once filled.
	limit := size
	if limit > transcriptMaxScanBytes {
		limit = transcriptMaxScanBytes
	}
	buf := make([]byte, limit)
	bufStart := size - limit // file offset of buf[0]
	atFileStart := bufStart == 0

	var filled int64  // buf[limit-filled:] holds real data, read from file [size-filled, size)
	boundary := limit // right edge (exclusive) of the next line to test; always a validated boundary

	for {
		leftEdge := limit - filled
		idx := int64(-1)
		if rel := bytes.LastIndexByte(buf[leftEdge:boundary], '\n'); rel != -1 {
			idx = leftEdge + int64(rel)
		}

		if idx == -1 && filled < limit {
			// The leading edge of the filled region is a partial line
			// straddling a chunk boundary, not byte 0 of the file (or of
			// the scan budget). Read further back into the same buffer,
			// rather than testing it.
			step := int64(transcriptChunkSize)
			if step <= 0 {
				step = 64 * 1024
			}
			if step > limit-filled {
				step = limit - filled
			}
			newFilled := filled + step
			readStart := bufStart + leftEdge - step
			n, err := f.ReadAt(buf[limit-newFilled:limit-filled], readStart)
			if err != nil && err != io.EOF {
				return nil
			}
			if int64(n) != step {
				// A short read here means the file changed size out from
				// under us (e.g. truncated) between Stat and this read.
				// Treat it like any other failure: give up, no figure.
				return nil
			}
			filled = newFilled
			continue
		}

		if idx == -1 && !atFileStart {
			// Filled the entire scan budget without finding a newline and
			// without reaching byte 0 of the file: give up rather than
			// read past transcriptMaxScanBytes.
			return nil
		}

		lineStart := leftEdge
		if idx != -1 {
			lineStart = idx + 1
		}
		line := buf[lineStart:boundary]
		if n, ok := parseQualifyingLine(line); ok {
			return &n
		}
		if idx == -1 {
			// bufStart+leftEdge == 0 here: that was the first line in the
			// file and there is nothing earlier left to look at.
			return nil
		}
		boundary = idx
	}
}

// parseQualifyingLine reports the summed input-side token usage of line if
// it is a qualifying assistant transcript event: top-level type "assistant",
// isSidechain absent or false, and a usage block with a nonzero sum.
//
// isSidechain filtering matters because a subagent (Task-tool) invocation
// writes its own assistant turns into the same transcript file marked
// isSidechain:true — a different, much smaller context window than the main
// session's. Counting one of those as "the session's" occupancy would
// understate real usage.
//
// A usage block that is absent or all-zero is indistinguishable from one
// that simply didn't decode, so it is treated as not qualifying rather than
// as a legitimate 0-token reading. Malformed JSON does not qualify either —
// the caller keeps scanning backward past it.
func parseQualifyingLine(line []byte) (int, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return 0, false
	}
	var entry transcriptEntry
	if err := json.Unmarshal(line, &entry); err != nil {
		return 0, false
	}
	if entry.Type != "assistant" || entry.IsSidechain {
		return 0, false
	}
	u := entry.Message.Usage
	total := u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
	if total == 0 {
		return 0, false
	}
	return total, true
}

// contextMap scans each session's transcript and returns occupancy keyed by
// session id. A session with no derivable figure is simply absent — a map
// lookup miss yields the same nil LoadContextTokens would have returned, so
// the absence needs no separate encoding.
func contextMap(sessions []Session) map[string]*int {
	out := make(map[string]*int, len(sessions))
	for _, s := range sessions {
		if tokens := LoadContextTokens(s.CWD, s.SessionID); tokens != nil {
			out[s.SessionID] = tokens
		}
	}
	return out
}

// scanContextTokens fills ContextTokens on sessions in place, from a fresh
// scan. The one-shot paths use it: they have no slow tick to ride, and
// `yard --json` documents sessions[].contextTokens, so the scan still has to
// happen — it just happens after the sessions are enumerated rather than
// inside the enumeration.
func scanContextTokens(sessions []Session) {
	tokens := contextMap(sessions)
	for i := range sessions {
		sessions[i].ContextTokens = tokens[sessions[i].SessionID]
	}
}
