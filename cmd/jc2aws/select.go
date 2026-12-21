package main

import (
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
)

// ---------------------------------------------------------------------------
// selectModel - a filterable selection list
// ---------------------------------------------------------------------------

// Geometry constants for the select component.
const (
	// selectChromeRows is the number of rows View spends on everything that is
	// not an item: label, filter line, two separators, the counter row, and a
	// blank plus the hint line.
	selectChromeRows = 7

	// selectMinRows keeps the list usable on a terminal too short for the chrome.
	selectMinRows = 3

	// selectMaxColumns caps the fan-out: past three columns the eye-scan cost of
	// column-major order outweighs the density.
	selectMaxColumns = 3

	// selectMinCellWidth is the narrowest an item cell may be.
	selectMinCellWidth = 12

	// selectColGap separates adjacent item columns.
	selectColGap = 2

	// selectScrollGutter is reserved for the scrollbar whether or not it is
	// drawn, so the columns never shift when scrolling starts.
	selectScrollGutter = 2

	// detailsMinWidth derives from detailLabelStyle.Width(16) plus a space and
	// enough room for a value to be worth reading.
	detailsMinWidth = 34

	// detailsMaxWidth stops the details pane from dominating a very wide window.
	detailsMaxWidth = 52

	// listMinWidth is the narrowest list pane worth keeping a details pane beside.
	listMinWidth = 24

	// paneGap separates the list pane from the details pane: a space, a
	// vertical rule, and a space.
	paneGap = 3

	// detailRowsMax caps the stacked details block on narrow terminals.
	detailRowsMax = 10

	// Fallbacks for a model that has not been given a size yet.
	defaultSelectWidth  = 76
	defaultSelectHeight = 20
)

// detailPair is an ordered key-value pair for the item information panel.
type detailPair struct {
	key   string
	value string
}

type selectItem struct {
	name        string
	description string
	details     []detailPair
}

type selectModel struct {
	label    string
	items    []selectItem
	filtered []int

	// cursor is an index into filtered. It is never a (row, col) pair and never
	// an index into a per-column sub-slice: the grid is only a rendering
	// projection, so chosen can be derived from it directly.
	cursor int

	// offset is the index into filtered of the first visible item. It is always
	// a multiple of the current layout's scroll unit.
	offset int
	filter string
	chosen int // -1 until chosen

	// width and height are the usable text area of the content pane, net of
	// padding and any banner.
	width  int
	height int
}

// identityIndices returns [0, 1, ..., n-1].
func identityIndices(n int) []int {
	indices := make([]int, n)
	for i := range indices {
		indices[i] = i
	}

	return indices
}

func newSelectModel(label string, items []selectItem) selectModel {
	return selectModel{
		label:    label,
		items:    items,
		filtered: identityIndices(len(items)),
		cursor:   0,
		chosen:   -1,
	}
}

// WithSize returns a copy of the model laid out for the given usable text area.
// Width and height exclude the surrounding pane padding and any banner rows.
func (m selectModel) WithSize(width, height int) selectModel {
	m.width = width
	m.height = height

	return m.clampScroll()
}

// Size returns the usable text area the model was last given.
func (m selectModel) Size() (width, height int) {
	return m.width, m.height
}

// ---------------------------------------------------------------------------
// Update
// ---------------------------------------------------------------------------

func (m selectModel) Init() tea.Cmd { return nil }

func (m selectModel) Update(msg tea.Msg) (selectModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		l := m.layout()
		n := len(m.filtered)

		switch msg.String() {
		case "up":
			if m.cursor > 0 {
				m.cursor--
			}
		case "down":
			if m.cursor < n-1 {
				m.cursor++
			}
		case "left":
			// Every column to the left is full by construction.
			if m.cursor >= l.rows {
				m.cursor -= l.rows
			}
		case "right":
			// True exactly when at least one item exists in a later column. The
			// min then lands on the target cell, or on the bottom of a short
			// last column.
			if n > 0 && m.cursor/l.rows < (n-1)/l.rows {
				m.cursor = min(m.cursor+l.rows, n-1)
			}
		case "home":
			m.cursor = 0
		case "end":
			m.cursor = max(0, n-1)
		case "pgup":
			m.cursor = max(m.cursor-l.capacity, 0)
		case "pgdown":
			m.cursor = min(m.cursor+l.capacity, max(0, n-1))
		case "enter":
			if n > 0 {
				m.chosen = m.filtered[m.cursor]
			}
		case "backspace":
			if len(m.filter) > 0 {
				m.filter = m.filter[:len(m.filter)-1]
				m = m.applyFilter()
			}
		default:
			// Any single printable character extends the filter. This is why no
			// bare letter or digit can ever become a navigation binding: h/j/k/l,
			// g/G, q, / and space are permanently unavailable here. Named keys
			// (up, pgdown, ...) carry no text and so are safe. Text is read
			// instead of String() because String() spells space as "space".
			if utf8.RuneCountInString(msg.Text) == 1 {
				m.filter += msg.Text
				m = m.applyFilter()
			}
		}
	}

	return m.clampScroll(), nil
}

func (m selectModel) applyFilter() selectModel {
	if m.filter == "" {
		m.filtered = identityIndices(len(m.items))
	} else {
		var filtered []int
		needle := strings.ToLower(m.filter)
		for i, item := range m.items {
			if strings.Contains(strings.ToLower(item.name), needle) {
				filtered = append(filtered, i)
			}
		}

		m.filtered = filtered
	}

	if m.cursor >= len(m.filtered) {
		m.cursor = max(0, len(m.filtered)-1)
	}

	// A new filter always shows its results from the top.
	m.offset = 0

	return m.clampScroll()
}

func (m selectModel) Selected() (selectItem, bool) {
	if m.chosen < 0 || m.chosen >= len(m.items) {
		return selectItem{}, false
	}

	return m.items[m.chosen], true
}
