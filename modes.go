package main

import (
	"slices"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/charmbracelet/lipgloss"
)

// @region modes:switch -- LIVE MODE, CREATE, DELETE

// the separator between modes in the config breadcrumb
const modeSep = " │ "

// the live mode's name, or empty while DEFAULT is live. nothing is drawn for
// DEFAULT, so that view stays exactly as it was before modes existed.
func (m model) modeName() string {
	i := m.c.activeIndex()
	if i == 0 {
		return ""
	}
	return m.c.Modes[i].Name
}

// the right-hand tail of a head row: the live mode, then the date. the name is
// cut to the columns it is given and dropped outright when the date leaves it
// none, so the tail never outgrows its budget.
func modeTail(name, date string, room int) string {
	cost := lipgloss.Width(date)
	if date != "" && name != "" {
		cost += 2
	}
	label := ""
	if w := room - cost; name != "" && w > 0 {
		label = maroonStyle.Render(truncWidth(name, min(w, maxNameLen)))
	}
	switch {
	case label == "":
		return date
	case date == "":
		return label
	}
	return label + "  " + date
}

// an item is under way, so a switch would throw work away and has to be asked
// about first
func (m model) modeSwitchNeedsPrompt() bool {
	return m.s.Current != "" && m.s.Timer != timerIdle
}

// makes mode idx live and enters its start state. the cycle position of the
// mode being left is not kept: coming back lands on its first item again.
func (m *model) switchMode(idx int) tea.Cmd {
	if idx < 0 || idx >= len(m.c.Modes) || idx == m.c.activeIndex() {
		return nil
	}
	// the item that was holding a block open is about to be abandoned, so the
	// block has to be let go exactly as completing the item would let it go
	m.releaseHeld()
	m.s.logModeBreak()
	m.c.ActiveMode = m.c.Modes[idx].ID
	m.c.save()
	m.s.CycleDone = nil
	m.s.Passed = nil
	m.s.setCurrent(m.c, m.s.firstEligible(m.c))
	m.carry = 0
	m.s.save()
	m.checkPhase()
	return m.sourcesCmd()
}

// appends a mode and returns its index
func (c *config) addMode(name string) int {
	c.Modes = append(c.Modes, mode{ID: newID(), Name: name})
	return len(c.Modes) - 1
}

// drops mode idx and its items. DEFAULT is not removable, and the live mode
// falling away hands the session back to DEFAULT.
func (m *model) deleteMode(idx int) tea.Cmd {
	if !m.c.editableMode(idx) {
		return nil
	}
	wasLive := idx == m.c.activeIndex()
	if wasLive {
		m.releaseHeld()
		m.s.logModeBreak()
	}
	m.c.Modes = append(m.c.Modes[:idx], m.c.Modes[idx+1:]...)
	if wasLive {
		m.c.ActiveMode = defaultModeID
		m.s.CycleDone = nil
		m.s.Passed = nil
		m.s.setCurrent(m.c, m.s.firstEligible(m.c))
		m.carry = 0
	}
	m.c.save()
	m.s.save()
	if wasLive {
		m.checkPhase()
	}
	return m.sourcesCmd()
}

// @region modes:view -- CONFIG BREADCRUMB

// the mode strip under the config tab line. cursor is the mode being edited;
// the live one is flagged separately, because the two can differ.
func (m model) modeCrumbs(cursor int) []crumb {
	live := m.c.activeIndex()
	cs := make([]crumb, 0, len(m.c.Modes))
	for i, md := range m.c.Modes {
		name := truncWidth(md.Name, maxNameLen)
		style := grayStyle
		switch {
		case i == cursor:
			style = maroonStyle
		case i == live:
			name = "● " + name
		}
		cs = append(cs, crumb{name, style})
	}
	return cs
}

func (m model) modeRow(cursor, width int) string {
	cs := m.modeCrumbs(cursor)
	return renderCrumbs(cs, cursor, width, modeSep)
}

// right-aligns tail after body, within cw columns
func tailRow(body, tail string, cw int) string {
	if tail == "" {
		return body
	}
	return body + spaces(max(0, cw-lipgloss.Width(body)-lipgloss.Width(tail))) + tail
}

// the counter's mode-switch separator
const modeBreakGlyph = "│"

// the items the config screen is editing, which are the live mode's only
// while the two cursors agree
func (m model) selItems() []item { return m.c.modeItems(m.modeSel) }

// is the config cursor on the mode the day is running
func (m model) editingLive() bool { return m.modeSel == m.c.activeIndex() }

// the item with this id inside the mode the config screen is editing
func (m *model) editedItem(id string) *item {
	items := m.selItems()
	for i := range items {
		if items[i].ID == id {
			return &items[i]
		}
	}
	return nil
}

// splices the mode keys into a config keymap at `at`
func (m model) withModeKeys(keys []string, at int) []string {
	add := modeNewHelp
	if len(m.c.Modes) > 1 {
		add = modeFullHelp
	}
	return slices.Insert(slices.Clone(keys), clamp(at, 0, len(keys)), add...)
}
