package ui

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
	var roots []int
	for i, r := range rows {
		if r.Parent != "" {
			if p, ok := index[r.Parent]; ok && p != i {
				children[p] = append(children[p], i)
				continue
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
			out = append(out, r)
		}
	}
	return out
}
