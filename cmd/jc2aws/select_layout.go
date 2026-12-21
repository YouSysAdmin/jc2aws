package main

import "github.com/charmbracelet/lipgloss"

// ---------------------------------------------------------------------------
// Geometry
// ---------------------------------------------------------------------------

// selectLayout is the derived geometry of the select panes for the current size
// and filtered item set. It is recomputed on demand and never stored, because it
// depends on the filter, which changes on every keystroke.
type selectLayout struct {
	rows         int // item rows per column
	cols         int // number of item columns
	cellWidth    int // width of one item cell, including the 2-cell cursor prefix
	capacity     int // rows*cols: items visible at once
	scrollUnit   int // items scrolled per step: a whole column, or 1 when single-column
	listWidth    int // width of the list pane
	detailsWidth int // width of the details pane, 0 when it does not fit
	detailRows   int // rows reserved for a details block below the list, 0 when the pane is used
}

// gridPos returns the on-screen position of a window-relative index in a
// column-major grid filled top-to-bottom then left-to-right.
func gridPos(index, rows int) (row, col int) {
	if rows < 1 {
		rows = 1
	}

	return index % rows, index / rows
}

// gridIndex returns the window-relative index at the given column-major position.
func gridIndex(row, col, rows int) int {
	if rows < 1 {
		rows = 1
	}

	return col*rows + row
}

// columnCount returns how many columns n items need at the given column height.
func columnCount(n, rows int) int {
	if n <= 0 {
		return 0
	}

	if rows < 1 {
		rows = 1
	}

	return (n + rows - 1) / rows
}

// alignDown rounds v down to a multiple of unit.
func alignDown(v, unit int) int {
	if unit <= 1 {
		return v
	}

	return (v / unit) * unit
}

// alignUp rounds v up to a multiple of unit.
func alignUp(v, unit int) int {
	if unit <= 1 {
		return v
	}

	return ((v + unit - 1) / unit) * unit
}

// hasDetails reports whether any item carries information worth a details pane.
func (m selectModel) hasDetails() bool {
	for _, it := range m.items {
		if it.description != "" || len(it.details) > 0 {
			return true
		}
	}

	return false
}

// detailRowsReserve returns a stable height for the stacked details block: the
// worst case across every item, so the list height never depends on which item
// happens to be highlighted.
func (m selectModel) detailRowsReserve() int {
	worst := 0
	for _, it := range m.items {
		n := len(it.details)
		if it.description != "" {
			n++
		}

		worst = max(worst, n)
	}

	if worst == 0 {
		return 0
	}

	return min(worst+2, detailRowsMax) // +2 for the blank line and the rule
}

// layout derives the pane geometry for the current size and filtered set.
func (m selectModel) layout() selectLayout {
	w, h := m.width, m.height
	if w <= 0 {
		w = defaultSelectWidth
	}

	if h <= 0 {
		h = defaultSelectHeight
	}

	n := len(m.filtered)

	detailsWidth, detailRows := 0, 0
	if m.hasDetails() {
		d := min(max(w/3, detailsMinWidth), detailsMaxWidth)
		if w-d-paneGap >= listMinWidth {
			detailsWidth = d
		} else {
			detailRows = m.detailRowsReserve()
		}
	}

	listWidth := w
	if detailsWidth > 0 {
		listWidth = w - detailsWidth - paneGap
	}

	rows := max(h-selectChromeRows-detailRows, selectMinRows)

	// Measured across every item, not just the visible ones: deriving it from
	// the filter would make the column width - and with it the details pane's
	// position - jump around as the user types.
	longest := 0
	for _, it := range m.items {
		longest = max(longest, lipgloss.Width(it.name))
	}

	inner := max(listWidth-selectScrollGutter, selectMinCellWidth)
	cell := min(max(longest+2, selectMinCellWidth), inner) // +2 for the cursor prefix

	maxCols := min(max(1, (inner+selectColGap)/(cell+selectColGap)), selectMaxColumns)
	cols := min(max(columnCount(n, rows), 1), maxCols)
	if n > 0 {
		// Never taller than the chosen column count actually requires.
		rows = min(rows, max(1, columnCount(n, cols)))
	}

	unit := 1
	if cols > 1 {
		unit = rows
	}

	return selectLayout{
		rows:         rows,
		cols:         cols,
		cellWidth:    cell,
		capacity:     rows * cols,
		scrollUnit:   unit,
		listWidth:    listWidth,
		detailsWidth: detailsWidth,
		detailRows:   detailRows,
	}
}

// clampScroll keeps the cursor in range and the visible window aligned around it.
// It is the single place those invariants are established.
func (m selectModel) clampScroll() selectModel {
	n := len(m.filtered)
	if n == 0 {
		m.cursor = 0
		m.offset = 0

		return m
	}

	m.cursor = min(max(m.cursor, 0), n-1)

	l := m.layout()
	unit := l.scrollUnit
	maxOffset := alignUp(max(0, n-l.capacity), unit)

	m.offset = alignDown(min(max(m.offset, 0), maxOffset), unit)
	if m.cursor < m.offset {
		m.offset = alignDown(m.cursor, unit)
	}

	if m.cursor >= m.offset+l.capacity {
		m.offset = alignUp(m.cursor-l.capacity+1, unit)
	}

	m.offset = min(max(m.offset, 0), maxOffset)

	return m
}
