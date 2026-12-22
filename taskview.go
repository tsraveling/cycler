package main

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

// @region tasks:view -- THE TASK TREE IN THE STATUS SPACE

const (
	boxOpen    = "□"
	boxDone    = "■"
	boxPending = "▣"
	// columns per nesting level in the status space
	taskIndent = 2
	// the status tree reads as a column, not as a full-width block
	taskColMax = 60
	// columns an entry keeps for itself however deep it sits
	taskMinText = 8
	// the box glyphs are East Asian Ambiguous, so a row carrying one budgets a
	// spare column for terminals that draw them wide
	taskSlack = 1
	// what marks the ancestors a constrained form had to drop
	taskElide = "(...)"
)

// one line of the status tree. a collapsed run of completed items carries no
// glyph and no item behind it.
type taskEntry struct {
	level int
	glyph string
	label string
	style lipgloss.Style
	// on the chain from the root down to the current item
	chain bool
	done  bool
	// gray text set outside the entry's own style, used only by the
	// constrained forms
	prefix, suffix string
}

// the glyph and style an item reads in. pending is the file line awaiting a
// `t` confirmation, or -1.
func taskStyleOf(it mdItem, cur, onChain bool, pending int) (string, lipgloss.Style) {
	switch {
	case it.checked:
		return boxDone, taskDoneStyle
	case cur:
		if pending >= 0 && it.line == pending {
			return boxPending, taskCurStyle
		}
		return boxOpen, taskCurStyle
	case onChain:
		return boxOpen, taskChainStyle
	}
	return boxOpen, taskOpenStyle
}

// every checklist item from the root to the end of the file, styled by role
func (t *mdTree) entries(chain []int, pending int) []taskEntry {
	if len(chain) == 0 {
		return nil
	}
	onChain := make(map[int]bool, len(chain))
	for _, i := range chain {
		onChain[i] = true
	}
	cur := chain[len(chain)-1]

	root := chain[0]
	out := make([]taskEntry, 0, len(t.items)-root)
	for i := root; i < len(t.items); i++ {
		it := t.items[i]
		g, st := taskStyleOf(it, i == cur, onChain[i], pending)
		out = append(out, taskEntry{
			level: it.level, glyph: g, label: it.label, style: st,
			chain: onChain[i], done: it.checked,
		})
	}
	return out
}

func doneCount(n int) string {
	if n == 1 {
		return "(1 completed item)"
	}
	return fmt.Sprintf("(%d completed items)", n)
}

// replaces each run of completed off-chain items with a single count line at
// the run's own indent
func collapseDone(es []taskEntry) []taskEntry {
	out := make([]taskEntry, 0, len(es))
	for i := 0; i < len(es); {
		if !es[i].done || es[i].chain {
			out = append(out, es[i])
			i++
			continue
		}
		j := i
		for j < len(es) && es[j].done && !es[j].chain {
			j++
		}
		out = append(out, taskEntry{level: es[i].level, label: doneCount(j - i), style: taskDoneStyle, done: true})
		i = j
	}
	return out
}

// the indent an entry draws at, clamped so a deep item still has text to show
func (e taskEntry) pad(col int) int {
	return min(e.level*taskIndent, max(0, col-taskMinText))
}

func (e taskEntry) lead() string {
	if e.glyph == "" {
		return ""
	}
	return e.glyph + " "
}

// the spare column a glyph row reserves
func (e taskEntry) slack() int {
	if e.glyph == "" {
		return 0
	}
	return taskSlack
}

// the entry wrapped to col columns, continuations aligned to the text column
func (e taskEntry) lines(col int) []string {
	return wrapIndented(spaces(e.pad(col)), e.lead(), e.label, e.style, col-e.slack())
}

// the entry on one line, cut to fit. the constrained forms truncate rather
// than wrap, because a row spent on a wrap is a row of the tree lost.
//
// the label is never squeezed below the width truncWidth needs to mark its own
// cut: a deep entry sheds its indent, then its markers. below that the trailing
// … costs more than the room it was given and the row grows past col, which
// re-wraps the whole panel.
func (e taskEntry) line(col int) string {
	lead := e.lead()
	pre, suf, ind := e.prefix, e.suffix, e.pad(col)
	used := func() int {
		return ind + lipgloss.Width(pre) + lipgloss.Width(lead) + lipgloss.Width(suf) + e.slack()
	}
	room := func() bool { return col-used() >= ellipsisCols }
	if !room() {
		ind = 0
	}
	if !room() {
		suf = ""
	}
	if !room() {
		pre = ""
	}
	body := truncWidth(e.label, max(ellipsisCols, col-used()))
	return spaces(ind) + grayStyle.Render(pre) + e.style.Render(lead+body) + grayStyle.Render(suf)
}

// wraps body under a fixed lead, aligning every continuation past it
func wrapIndented(ind, lead, body string, st lipgloss.Style, col int) []string {
	hang := lipgloss.Width(ind) + lipgloss.Width(lead)
	parts := wrapText(body, max(1, col-hang))
	out := make([]string, 0, len(parts))
	for i, p := range parts {
		if i == 0 {
			out = append(out, ind+st.Render(lead+p))
			continue
		}
		out = append(out, spaces(hang)+st.Render(p))
	}
	return out
}

// the rendered lines when every entry fits
func fitEntries(es []taskEntry, col, rows int) ([]string, bool) {
	out := make([]string, 0, rows)
	for _, e := range es {
		out = append(out, e.lines(col)...)
		if len(out) > rows {
			return nil, false
		}
	}
	return out, true
}

// drops entries from the bottom until the rest fits, never cutting a chain line
func fitTrim(es []taskEntry, col, rows int) ([]string, bool) {
	es = append([]taskEntry(nil), es...)
	for {
		if out, ok := fitEntries(es, col, rows); ok {
			return out, true
		}
		d := -1
		for i := len(es) - 1; i >= 0; i-- {
			if !es[i].chain {
				d = i
				break
			}
		}
		if d < 0 {
			return nil, false
		}
		es = append(es[:d], es[d+1:]...)
	}
}

func onlyChain(es []taskEntry) []taskEntry {
	out := make([]taskEntry, 0, len(es))
	for _, e := range es {
		if e.chain {
			out = append(out, e)
		}
	}
	return out
}

// the root, a gray marker standing in for the ancestors that were dropped, and
// the deepest chain lines that fit. each keeps its true indent, so the depth of
// the current item still reads.
func chainTail(ce []taskEntry, col, rows int) []string {
	if rows < 2 || len(ce) < 2 {
		return nil
	}
	keep := min(rows-1, len(ce)-1)
	root := ce[0]
	if keep < len(ce)-1 {
		root.suffix = " " + taskElide
	}
	out := make([]string, 0, keep+1)
	out = append(out, root.line(col))
	for _, e := range ce[len(ce)-keep:] {
		out = append(out, e.line(col))
	}
	return out
}

// the last row the tree can be reduced to: the current item, which is the one
// `t` would check off, behind a marker for everything above it
func chainLone(ce []taskEntry, col int) string {
	e := ce[len(ce)-1]
	if len(ce) > 1 {
		e.prefix = taskElide + " "
		e.level = 0
	}
	return e.line(col)
}

// pads the block so its column sits centered in the panel
func placeTask(lines []string, cw, col int) []string {
	pad := spaces(max(0, (cw-col)/2))
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = pad + l
	}
	return out
}

// the task tree for the status space: as much of the file as fits, in file
// order, with the chain from the root down to the current item always on
// screen. pending is the file line awaiting a `t` confirmation, or -1.
func taskRows(t *mdTree, pending, cw, rows int) []string {
	if t == nil || rows < 1 {
		return nil
	}
	chain := t.chain()
	if len(chain) == 0 {
		return nil
	}
	col := max(taskMinText, min(cw, taskColMax))
	full := t.entries(chain, pending)
	collapsed := collapseDone(full)

	for _, es := range [][]taskEntry{full, collapsed} {
		if out, ok := fitEntries(es, col, rows); ok {
			return placeTask(out, cw, col)
		}
	}
	if out, ok := fitTrim(collapsed, col, rows); ok {
		return placeTask(out, cw, col)
	}

	ce := onlyChain(full)
	if out, ok := fitEntries(ce, col, rows); ok {
		return placeTask(out, cw, col)
	}
	if out := chainTail(ce, col, rows); len(out) > 0 {
		return placeTask(out, cw, col)
	}
	return placeTask([]string{chainLone(ce, col)}, cw, col)
}
