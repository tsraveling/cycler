package main

import "strings"

// @region tasks:screen-view -- THE FULL-FILE VIEW

// columns the cursor marker reserves on every row
const taskGutter = 2

var taskScreenHelp = []string{"j/k move", "space/enter toggle", "esc back", "q quit"}

// one file line as display rows. a checklist item reads in the task styles at
// the indentation the file gave it; a heading takes its level's color; anything
// else is body text.
func (ts *taskScreen) lineRows(ln, idx, cur int, onChain map[int]bool, col int) []string {
	raw := ts.t.lines[ln]
	if idx >= 0 {
		it := ts.t.items[idx]
		g, st := taskStyleOf(it, idx == cur, onChain[idx], -1)
		return wrapIndented(spaces(it.indent), g+" ", it.label, st, col)
	}
	body := strings.TrimLeft(raw, " \t")
	ind := spaces(indentWidth(raw[:len(raw)-len(body)]))
	if lvl := headingLevel(body); lvl > 0 {
		return wrapIndented(ind, "", body, headingStyle(lvl), col)
	}
	return wrapIndented(ind, "", body, grayStyle, col)
}

// every file line as a display row, with the item each row belongs to
func (ts *taskScreen) display(cw int) ([]string, []int) {
	col := max(1, cw-taskGutter)
	chain := ts.t.chain()
	onChain := make(map[int]bool, len(chain))
	for _, i := range chain {
		onChain[i] = true
	}
	cur := -1
	if len(chain) > 0 {
		cur = chain[len(chain)-1]
	}

	lines := make([]string, 0, len(ts.t.lines))
	owner := make([]int, 0, len(ts.t.lines))
	next := 0
	for ln := range ts.t.lines {
		idx := -1
		if next < len(ts.t.items) && ts.t.items[next].line == ln {
			idx, next = next, next+1
		}
		for i, r := range ts.lineRows(ln, idx, cur, onChain, col) {
			mark := spaces(taskGutter)
			if idx == ts.cur && i == 0 {
				mark = greenStyle.Bold(true).Render("▶ ")
			}
			lines = append(lines, mark+r)
			owner = append(owner, idx)
		}
	}
	return lines, owner
}

// the window of rows the panel shows, centered on the cursor once the file
// outgrows it
func (ts *taskScreen) rows(cw, rows int) []string {
	lines, owner := ts.display(cw)
	if len(lines) <= rows {
		return lines
	}
	at := 0
	for i, o := range owner {
		if o == ts.cur {
			at = i
			break
		}
	}
	start := clamp(at-rows/2, 0, len(lines)-rows)
	return lines[start : start+rows]
}

func (m model) taskScreenView() string {
	w, h := m.w, m.h
	cw, ch := contentWidth(w), contentHeight(h)
	ts := m.ts
	if ts == nil {
		return renderPanel(nil, w, h, green)
	}

	help := fixedHelp(taskScreenHelp, cw)
	switch {
	case ts.prompt != nil:
		help = []string{promptStyle.Render(truncWidth(ts.prompt.prompt+" y/n", cw))}
	case m.fl != nil:
		help = []string{redStyle.Render(truncWidth(m.fl.text, cw))}
	}

	rows := max(1, ch-len(help)-1)
	body := ts.rows(cw, rows)
	if len(ts.t.items) == 0 && len(body) == 0 {
		body = []string{grayStyle.Render("Nothing in this file.")}
	}

	out := make([]string, ch)
	copy(out, body)
	placeHelp(out, help, 0)
	return renderPanel(out, w, h, green)
}

// the status block for a source: the task tree when the source is a markdown
// file with something open, otherwise the plain status line
func (m model) statusRows(id string, cw, w, rows int) []string {
	if out := m.flashRows(cw, rows); out != nil {
		return out
	}
	r := m.src[id]
	if out := taskRows(r.tree, m.pendingLine(id), cw, rows); len(out) > 0 {
		return out
	}
	return sourceRows(r.line(), cw, w, rows)
}

// a write error, centered, in place of whatever the status would have said
func (m model) flashRows(cw, rows int) []string {
	if m.fl == nil || rows < 1 {
		return nil
	}
	return []string{center(redStyle.Render(truncWidth(m.fl.text, cw)), cw)}
}

// a markdown source fills the status space rather than the four rows a plain
// status line is capped at
func (m model) statusCap(id string) int {
	if r := m.src[id]; r.tree != nil && r.tree.hasOpen() {
		return contentHeight(m.h)
	}
	return srcMainRows + srcSubRows
}

// the helpline while a `t` confirmation is open
func taskConfirmHelp(cw int) []string {
	return []string{promptStyle.Render(truncWidth("y confirm   n cancel", cw))}
}
