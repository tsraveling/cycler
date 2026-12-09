package main

import (
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// @region config:update -- ITEM LIST CONTROLS

// below this terminal width the detail pane is dropped
const detailMinCols = 60

func (m *model) openConfig() tea.Cmd {
	m.prompt = nil
	m.ext = nil
	m.modeSel = m.c.activeIndex()
	m.sel = max(0, m.c.indexOf(m.s.Current))
	m.selBlock = clamp(m.selBlock, 0, max(0, len(m.c.Blocks)-1))
	m.tab = tabCycler
	m.scr = scrConfig
	return m.sourcesCmd()
}

func (m *model) leaveConfig() tea.Cmd {
	m.s.reconcile(m.c)
	m.s.save()
	m.scr = m.homeScreen()
	m.rebase()
	return m.sourcesCmd()
}

func (m model) updateConfig(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.tab == tabBlocks {
		return m.updateBlocks(msg)
	}
	if m.prompt != nil {
		kind, idx := m.prompt.kind, m.prompt.idx
		res := m.prompt.handle(msg)
		m.prompt = nil
		if res != confirmYes {
			return m, nil
		}
		if kind == confirmModeDelete {
			cmd := m.deleteMode(idx)
			m.modeSel, m.sel = 0, 0
			return m, cmd
		}
		m.deleteSelected()
		return m, nil
	}

	n := len(m.selItems())
	switch msg.String() {
	case "a":
		m.insertAt = n
		return m, m.openForm(-1)
	case "tab":
		m.tab = tabBlocks
		return m, nil
	case "esc":
		cmd := m.leaveConfig()
		return m, cmd
	case "?":
		m.toggleHelp()
		return m, nil
	case "M":
		m.modeSel = m.c.nextMode(m.modeSel)
		m.sel = 0
		return m, m.sourcesCmd()
	case "N":
		return m, m.openModeForm(-1)
	case "E":
		if m.c.editableMode(m.modeSel) {
			return m, m.openModeForm(m.modeSel)
		}
		return m, nil
	case "D":
		if m.c.editableMode(m.modeSel) {
			m.prompt = newIdxConfirm(confirmModeDelete, "Delete mode? y/n", m.modeSel)
		}
		return m, nil
	}
	if n == 0 {
		return m, nil
	}

	switch msg.String() {
	case "e", "enter":
		return m, m.openForm(m.sel)
	case "o":
		m.insertAt = m.sel + 1
		return m, m.openForm(-1)
	case "up", "k":
		m.sel = max(0, m.sel-1)
	case "down", "j":
		m.sel = min(n-1, m.sel+1)
	case "shift+up", "K":
		m.moveSelected(-1)
	case "shift+down", "J":
		m.moveSelected(1)
	case "d":
		m.prompt = newConfirm(confirmDelete, "Delete? y/n")
	}
	return m, nil
}

func (m *model) moveSelected(dir int) {
	items := m.selItems()
	to := m.sel + dir
	if to < 0 || to >= len(items) {
		return
	}
	items[m.sel], items[to] = items[to], items[m.sel]
	m.sel = to
	m.c.save()
}

// a delete in a parked mode must leave the running cycle untouched, so the
// day only hears about it when the cursor is on the live mode
func (m *model) deleteSelected() {
	items := m.selItems()
	i := m.sel
	if i < 0 || i >= len(items) {
		return
	}
	id := items[i].ID
	live := m.editingLive()
	m.c.setModeItems(m.modeSel, append(items[:i], items[i+1:]...))
	if live {
		if id == m.s.Current {
			m.s.handOff(m.c)
			m.carry = 0
		}
		m.s.reconcile(m.c)
		m.s.save()
	}
	m.c.save()
	m.sel = clamp(m.sel, 0, max(0, len(m.selItems())-1))
}

// @region config:view -- LIST + DETAIL PANE

func (m model) configView() string {
	if m.tab == tabBlocks {
		return m.blockListView()
	}
	w, h := m.w, m.h
	cw, ch := contentWidth(w), contentHeight(h)
	head := []string{m.tabHeader()}
	if len(m.c.Modes) > 1 {
		head = append(head, m.modeRow(m.modeSel, cw))
	}
	head = append(head, "")

	// the helpline is settled before the empty list takes its early exit,
	// because a mode can be deleted from an empty list and its prompt has to
	// reach the screen either way
	empty := len(m.selItems()) == 0
	var help []string
	if empty {
		help = fixedHelp(m.withModeKeys(configEmptyHelp, len(configEmptyHelp)-1), cw)
	} else {
		help = toggledHelp(m.withModeKeys(configHelp, 6), m.c.HelpFull, cw)
	}
	if m.prompt != nil {
		help = []string{promptStyle.Render(m.prompt.prompt)}
	}
	if empty {
		body := []string{center(grayStyle.Render("No items yet."), cw)}
		return renderPanel(stackContent(head, body, help, ch), w, h, orange)
	}

	rows := max(1, ch-len(head)-1-len(help)-1)
	showDetail := w >= detailMinCols
	listW := cw
	if showDetail {
		listW = min(maxNameLen+4, cw/2)
	}

	left := m.listRows(listW, rows)
	var right []string
	if showDetail {
		right = m.detailRows(cw-listW-2, rows)
	}

	lines := append([]string{}, head...)
	for r := 0; r < max(len(left), len(right)); r++ {
		l := ""
		if r < len(left) {
			l = left[r]
		}
		if r < len(right) {
			l += spaces(listW-lipgloss.Width(l)+2) + right[r]
		}
		lines = append(lines, l)
	}

	out := make([]string, ch)
	copy(out, lines)
	placeHelp(out, help, len(head))
	return renderPanel(out, w, h, orange)
}

// the item list, windowed around the selection when it outgrows the panel
func (m model) listRows(w, rows int) []string {
	items := m.selItems()
	n := len(items)
	start := 0
	if n > rows {
		start = clamp(m.sel-rows/2, 0, n-rows)
	}
	end := min(n, start+rows)

	out := make([]string, 0, end-start)
	for i := start; i < end; i++ {
		it := items[i]
		name := truncWidth(it.Name, w-3)
		switch {
		case i == m.sel:
			out = append(out, orangeStyle.Bold(true).Render("▶ "+name))
		case !m.s.eligible(it):
			out = append(out, grayStyle.Render("  "+name))
		default:
			out = append(out, textStyle.Render("  "+name))
		}
	}
	return out
}

func (m model) detailRows(w, rows int) []string {
	if w < 8 {
		return nil
	}
	items := m.selItems()
	if m.sel < 0 || m.sel >= len(items) {
		return nil
	}
	it := items[m.sel]
	const labelW = 8
	vw := max(1, w-labelW)
	row := func(label, val string, style lipgloss.Style) string {
		return grayStyle.Render(label+spaces(labelW-len(label))) + style.Render(truncWidth(val, vw))
	}

	limit, limitStyle := it.limitLabel(), grayStyle
	if it.TimesPerDay > 0 {
		limit = fmt.Sprintf("%s (%d used)", limit, m.s.countToday(it.ID))
		limitStyle = textStyle
	}
	daysStyle := textStyle
	if len(it.ActiveDays) == 0 {
		daysStyle = grayStyle
	}

	out := []string{
		row("Name", it.Name, boldStyle),
		row("Timer", fmtTime(it.Seconds), textStyle),
		row("Per day", limit, limitStyle),
	}
	if it.StartLoop > 0 {
		out = append(out, row("Starts", fmt.Sprintf("loop %d", it.StartLoop), textStyle))
	}
	out = append(out,
		row("Active", it.daysLabel(), daysStyle),
		row("Source", it.Source.label(), textStyle),
	)
	r := m.src[it.ID]
	for _, l := range wrapCapped(r.text, vw, max(1, rows-len(out))) {
		out = append(out, spaces(labelW)+r.style().Render(l))
	}
	return out
}
