package yard

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"
)

// BranchKey is the metadata key that ties a bead to a lane. Beads carry the
// branch rather than the branch carrying beads: a branch holds many beads, so
// the many side owns the reference.
//
//	bd update <id> --set-metadata branch=feat/quote-email
//	bd list --metadata-field branch=feat/quote-email
const BranchKey = "branch"

// Bead is one issue from `bd list --json`.
type Bead struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Descriptio string   `json:"description"`
	Status     string   `json:"status"`
	Priority   int      `json:"priority"`
	IssueType  string   `json:"issue_type"`
	Assignee   string   `json:"assignee"`
	Parent     string   `json:"parent"`
	Labels     []string `json:"labels"`
	CreatedAt  string   `json:"created_at"`
	UpdatedAt  string   `json:"updated_at"`
	StartedAt  string   `json:"started_at"`

	DependencyCount int `json:"dependency_count"`
	DependentCount  int `json:"dependent_count"`
	CommentCount    int `json:"comment_count"`

	Dependencies []Dependency `json:"dependencies"`

	Metadata Metadata `json:"metadata"`
}

// Dependency is one entry from `bd list --json`'s per-bead dependencies
// array. It only decodes the two fields decision 7 needs to render a
// "blocked by" list — not metadata or timestamps, and not the dependent's own
// id, which bd list only ever gives as a count (DependentCount).
type Dependency struct {
	DependsOnID string `json:"depends_on_id"`
	Type        string `json:"type"`
}

// BlockedBy returns the ids of every bead this one is blocked by, in the
// order bd list returned them. Only "blocks" entries count: "parent-child" is
// already shown via Parent, and other relationship types (e.g. "related",
// "discovered-from") are not blockers.
func (b Bead) BlockedBy() []string {
	var ids []string
	for _, d := range b.Dependencies {
		if d.Type == "blocks" {
			ids = append(ids, d.DependsOnID)
		}
	}
	return ids
}

// Branch is the lane this bead is tagged onto, or "" if untagged.
func (b Bead) Branch() string { return b.Metadata[BranchKey] }

// Open reports whether the bead still represents outstanding work.
func (b Bead) Open() bool { return b.Status != "closed" }

// Metadata is bd's custom key/value bag. bd serialises it inconsistently —
// sometimes as a JSON object, sometimes as a string holding encoded JSON —
// so it needs a tolerant decoder rather than a plain map.
type Metadata map[string]string

func (m *Metadata) UnmarshalJSON(data []byte) error {
	*m = Metadata{}
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil
	}

	// Case 1: a JSON string holding encoded JSON.
	if trimmed[0] == '"' {
		var inner string
		if err := json.Unmarshal(data, &inner); err != nil {
			return err
		}
		inner = strings.TrimSpace(inner)
		if inner == "" || inner == "null" {
			return nil
		}
		data = []byte(inner)
	}

	// Case 2: a JSON object, whose values may be any scalar.
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil // malformed metadata is not worth failing a whole listing over
	}
	for k, v := range raw {
		if v == nil {
			continue
		}
		if s, ok := v.(string); ok {
			(*m)[k] = s
			continue
		}
		(*m)[k] = fmt.Sprintf("%v", v)
	}
	return nil
}

// LoadBeads lists beads from the beads database discovered at dir. Closed
// beads are excluded unless includeClosed is set — a lane's interesting
// content is its outstanding work.
func LoadBeads(dir string, includeClosed bool) ([]Bead, error) {
	// bd list excludes closed beads by default; --all opts them back in.
	// --limit 0 means unlimited (the default is a surprising 50).
	args := []string{"list", "--json", "--limit", "0"}
	if includeClosed {
		args = append(args, "--all")
	}
	cmd := exec.Command("bd", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("bd list: %w", err)
	}
	var beads []Bead
	if err := json.Unmarshal(out, &beads); err != nil {
		return nil, fmt.Errorf("decode bd output: %w", err)
	}
	return beads, nil
}
