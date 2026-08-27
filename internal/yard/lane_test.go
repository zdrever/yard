package yard

import (
	"encoding/json"
	"testing"
)

func TestParseWorktrees(t *testing.T) {
	const porcelain = `worktree /repo
HEAD 31b3fd7e8fa8d59507371cad2941238ac5cdb969
branch refs/heads/main

worktree /repo.feat-quote-email
HEAD 00003254e4f69a0d72b21e0cd7bd8766b583062e
branch refs/heads/feat/quote-email

worktree /repo.detached
HEAD aabbccddeeff00112233445566778899aabbccdd
detached
`
	got := parseWorktrees(porcelain)
	if len(got) != 3 {
		t.Fatalf("got %d worktrees, want 3", len(got))
	}
	if got[1].Branch != "feat/quote-email" {
		t.Errorf("branch = %q, want refs/heads/ stripped", got[1].Branch)
	}
	if !got[2].Detached {
		t.Error("third worktree should be detached")
	}
	if got[2].Branch != "" {
		t.Errorf("detached worktree should have no branch, got %q", got[2].Branch)
	}
}

// A sibling worktree is a string-prefix of its parent's path but not a path
// prefix. Getting this wrong silently files every session under the parent.
func TestContainsPathRespectsSegmentBoundaries(t *testing.T) {
	cases := []struct {
		dir, child string
		want       bool
	}{
		{"/repo", "/repo", true},
		{"/repo", "/repo/api", true},
		{"/repo", "/repo.feat-quote-email", false},
		{"/repo", "/repo.feat-quote-email/api", false},
		{"/repo/api", "/repo", false},
		{"", "/repo", false},
		{"/repo", "", false},
	}
	for _, c := range cases {
		if got := containsPath(c.dir, c.child); got != c.want {
			t.Errorf("containsPath(%q, %q) = %v, want %v", c.dir, c.child, got, c.want)
		}
	}
}

func TestSessionsAttachToInnermostWorktree(t *testing.T) {
	worktrees := []Worktree{
		{Path: "/repo", Branch: "main"},
		{Path: "/repo.feat-a", Branch: "feat/a"},
	}
	sessions := []Session{
		{PID: 1, Name: "at-root", CWD: "/repo"},
		{PID: 2, Name: "in-subdir", CWD: "/repo/api/src"},
		{PID: 3, Name: "sibling", CWD: "/repo.feat-a"},
		{PID: 4, Name: "elsewhere", CWD: "/somewhere/else"},
	}

	y := join("/repo", worktrees, sessions, nil)

	byBranch := map[string][]string{}
	for _, l := range y.Lanes {
		for _, s := range l.Sessions {
			byBranch[l.Branch] = append(byBranch[l.Branch], s.Name)
		}
	}
	if len(byBranch["main"]) != 2 {
		t.Errorf("main lane got %v, want at-root and in-subdir", byBranch["main"])
	}
	if len(byBranch["feat/a"]) != 1 || byBranch["feat/a"][0] != "sibling" {
		t.Errorf("feat/a lane got %v, want [sibling]", byBranch["feat/a"])
	}
	// A session outside the repo belongs to no lane and is not an orphan.
	if len(y.Orphans) != 0 {
		t.Errorf("orphans = %v, want none", y.Orphans)
	}
}

func TestBeadsJoinByBranchMetadata(t *testing.T) {
	worktrees := []Worktree{{Path: "/repo", Branch: "main"}, {Path: "/repo.feat-a", Branch: "feat/a"}}
	beads := []Bead{
		{ID: "b-1", Status: "open", Metadata: Metadata{"branch": "feat/a"}},
		{ID: "b-2", Status: "open", Metadata: Metadata{"branch": "feat/a"}},
		{ID: "b-3", Status: "open"},
		// Tagged onto a branch with no worktree — must resurface as backlog
		// rather than vanish from the dashboard entirely.
		{ID: "b-4", Status: "open", Metadata: Metadata{"branch": "feat/gone"}},
		// Empty string is how bd leaves a cleared tag; treat it as untagged.
		{ID: "b-5", Status: "open", Metadata: Metadata{"branch": ""}},
	}

	y := join("/repo", worktrees, nil, beads)

	var laneA *Lane
	for i := range y.Lanes {
		if y.Lanes[i].Branch == "feat/a" {
			laneA = &y.Lanes[i]
		}
	}
	if laneA == nil || len(laneA.Beads) != 2 {
		t.Fatalf("feat/a should carry 2 beads, got %+v", laneA)
	}

	untagged := map[string]bool{}
	for _, b := range y.Untagged {
		untagged[b.ID] = true
	}
	for _, want := range []string{"b-3", "b-4", "b-5"} {
		if !untagged[want] {
			t.Errorf("%s should be untagged backlog, got %v", want, untagged)
		}
	}
}

// bd serialises metadata as an object in some commands and as a string holding
// encoded JSON in others, so the decoder has to accept both.
func TestMetadataAcceptsObjectAndString(t *testing.T) {
	cases := []struct {
		name, input, want string
	}{
		{"object", `{"metadata":{"branch":"feat/a"}}`, "feat/a"},
		{"encoded string", `{"metadata":"{\"branch\":\"feat/a\"}"}`, "feat/a"},
		{"null", `{"metadata":null}`, ""},
		{"empty string", `{"metadata":""}`, ""},
		{"absent", `{}`, ""},
		{"non-string value", `{"metadata":{"branch":42}}`, "42"},
		{"malformed", `{"metadata":"not json"}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b Bead
			if err := json.Unmarshal([]byte(c.input), &b); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			if got := b.Branch(); got != c.want {
				t.Errorf("Branch() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestLaneStatusPrefersAttention(t *testing.T) {
	l := Lane{Sessions: []Session{
		{Name: "a", Status: "busy"},
		{Name: "b", Status: "idle", Attention: &Attention{Message: "needs you"}},
	}}
	if got := l.Status(); got != "attention" {
		t.Errorf("Status() = %q, want attention", got)
	}
	if p := l.Primary(); p == nil || p.Name != "b" {
		t.Errorf("Primary() should be the session needing attention, got %+v", p)
	}
}

func TestLaneStatusUnattended(t *testing.T) {
	if got := (Lane{}).Status(); got != "unattended" {
		t.Errorf("empty lane Status() = %q, want unattended", got)
	}
}

func TestSortLanesPutsUrgentFirst(t *testing.T) {
	lanes := []Lane{
		{Branch: "quiet"},
		{Branch: "idle-one", Sessions: []Session{{Status: "idle"}}},
		{Branch: "needy", Sessions: []Session{{Status: "idle", Attention: &Attention{}}}},
		{Branch: "working", Sessions: []Session{{Status: "busy"}}},
	}
	sortLanes(lanes)
	want := []string{"needy", "working", "idle-one", "quiet"}
	for i, w := range want {
		if lanes[i].Branch != w {
			t.Fatalf("order = %v, want %v", branches(lanes), want)
		}
	}
}

func branches(lanes []Lane) []string {
	out := make([]string, len(lanes))
	for i, l := range lanes {
		out[i] = l.Branch
	}
	return out
}
