package ui

import "strings"

// effectiveParent returns the id treeRows should nest r under, and whether
// that id came from inference rather than a real parent-child edge. A real
// Parent always wins — inference only ever fires when there is none, so it
// can never override or contest an actual edge.
//
// Inference reads the row's own dotted id: yard-tst.9 names yard-tst as its
// ancestor without any link existing anywhere. This mirrors bd's own
// behaviour — `bd dep add yard-tst.9 yard-tst` refuses with "already a child
// of yard-tst", inferring the hierarchy from the id string the same way. A
// bare id, or one with a dot in the wrong place ("started with a dot",
// "ended in one"), infers nothing.
func effectiveParent(r beadRow) (id string, inferred bool) {
	if r.Parent != "" {
		return r.Parent, false
	}
	i := strings.LastIndex(r.ID, ".")
	if i <= 0 || i == len(r.ID)-1 {
		return "", false
	}
	return r.ID[:i], true
}

// treeRows arranges rows into hierarchy order: every parent is immediately
// followed by its children, indented one level. A row whose parent is empty —
// or names a bead that is not in this set — sits at the root, which is what
// keeps a filtered or partial listing readable.
//
// Input order is the contract: ordering within a level belongs to the sort key,
// and sorting must never be allowed to flatten the hierarchy.
func treeRows(rows []beadRow) []beadRow {
	if len(rows) == 0 {
		return rows
	}

	index := make(map[string]int, len(rows))
	for i, r := range rows {
		if _, dup := index[r.ID]; !dup {
			index[r.ID] = i
		}
	}

	children := make(map[int][]int)
	// inferredAncestor holds the flagged id per row index rather than
	// writing into rows[i] directly. treeRows never owns the slice it is
	// handed — the caller may still hold a reference to it — so every field
	// this function sets belongs on the copy each row already gets below
	// (Depth included), never on the input in place.
	inferredAncestor := make(map[int]string)
	var roots []int
	for i, r := range rows {
		parent, inferred := effectiveParent(r)
		if parent != "" {
			if p, ok := index[parent]; ok && p != i {
				children[p] = append(children[p], i)
				continue
			}
			// The id implies an ancestor, but that ancestor has no row of
			// its own here — most often it is closed and LoadBeads excluded
			// it. A real Parent naming a missing bead stays silently at
			// root, as it always has; only an inferred one gets flagged, so
			// the render layer can say where it came from instead of
			// leaving it to read as an unrelated top-level row.
			if inferred {
				inferredAncestor[i] = parent
			}
		}
		roots = append(roots, i)
	}

	out := make([]beadRow, 0, len(rows))
	emitted := make([]bool, len(rows))

	var walk func(i, depth int)
	walk = func(i, depth int) {
		if emitted[i] {
			return
		}
		emitted[i] = true
		r := rows[i]
		r.Depth = depth
		r.InferredAncestor = inferredAncestor[i]
		out = append(out, r)
		for _, c := range children[i] {
			walk(c, depth+1)
		}
	}
	for _, i := range roots {
		walk(i, 0)
	}

	// A parent cycle leaves rows unreachable from every root. A malformed
	// tracker must cost the dashboard neither a row nor a hang, so whatever the
	// walk could not reach lands at the root in input order.
	for i := range rows {
		if !emitted[i] {
			r := rows[i]
			r.Depth = 0
			r.InferredAncestor = inferredAncestor[i]
			out = append(out, r)
		}
	}
	return out
}
