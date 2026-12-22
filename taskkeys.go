package main

import (
	"errors"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// @region tasks:keys -- t CONFIRM, T SCREEN, WRITE ERRORS

// a write error, shown in place of the status for a few seconds
type flashNote struct {
	text string
	at   time.Time
}

const (
	flashStale  = "File changed on disk — not written"
	flashWrite  = "Could not write file"
	flashUnread = "Could not read file"
)

func (m *model) flash(text string) { m.fl = &flashNote{text: text, at: nowFn()} }

// turns a write result into a message, or clears the last one
func (m *model) reportWrite(err error) {
	switch {
	case errors.Is(err, errStale):
		m.flash(flashStale)
	case err != nil:
		m.flash(flashWrite)
	default:
		m.fl = nil
	}
}

// the item `t` would check off, held between the keypress and the answer. the
// label travels with it so the write can refuse a line the file has rewritten.
type taskPending struct {
	srcID string
	path  string
	line  int
	label string
}

// the markdown source the task keys act on: the cycler's current item, or the
// standard block that is running. only a source that parsed to a real file.
func (m model) taskSource() (string, *mdTree, bool) {
	id := ""
	switch {
	case m.blocksOff(), m.inCyclerBlock():
		id = m.s.Current
	default:
		if ph, b, _ := m.phase(); ph == phaseBlock && b.Type != blkCycler {
			id = b.ID
		}
	}
	if id == "" {
		return "", nil, false
	}
	r := m.src[id]
	if r.tree == nil || r.tree.path == "" {
		return "", nil, false
	}
	return id, r.tree, true
}

// drops a confirm that nothing on screen still stands for: its source has left
// the screen, or the file moved under it and the item it names is no longer the
// current one. either way the `▣` would be absent while the helpline still asks
// for an answer.
func (m *model) dropStaleTaskConfirm() {
	if m.tp == nil {
		return
	}
	id, t, ok := m.taskSource()
	if !ok || id != m.tp.srcID {
		m.tp = nil
		return
	}
	chain := t.chain()
	if len(chain) == 0 {
		m.tp = nil
		return
	}
	if it := t.items[chain[len(chain)-1]]; it.line != m.tp.line || it.label != m.tp.label {
		m.tp = nil
	}
}

// the file line awaiting confirmation on this source, or -1
func (m model) pendingLine(id string) int {
	if m.tp == nil || m.tp.srcID != id {
		return -1
	}
	return m.tp.line
}

// raises the confirm against the current item, which is the one the tree draws
// in bold. a file with nothing open has nothing to complete.
func (m model) startTaskConfirm() (tea.Model, tea.Cmd) {
	id, t, ok := m.taskSource()
	if !ok {
		return m, nil
	}
	chain := t.chain()
	if len(chain) == 0 {
		return m, nil
	}
	it := t.items[chain[len(chain)-1]]
	m.tp = &taskPending{srcID: id, path: t.path, line: it.line, label: it.label}
	return m, nil
}

// y or a second t writes, every other key cancels
func (m model) answerTaskConfirm(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	tp := m.tp
	m.tp = nil
	switch msg.String() {
	case "y", "t":
	default:
		return m, nil
	}
	m.reportWrite(editTaskFile(tp.path, tp.line, tp.label, func(t *mdTree, i int) { t.set(i, true) }))
	return m, m.sourcesCmd()
}

// opens the whole file, against the path it had at the keypress. the screen
// holds that path, so a block or mode turning over under it changes nothing.
func (m model) openTaskScreen(t *mdTree) (tea.Model, tea.Cmd) {
	ts := loadTaskScreen(t.path)
	if ts == nil {
		m.flash(flashUnread)
		return m, nil
	}
	m.ts = ts
	m.scr = scrTasks
	return m, nil
}

// the task keys on the main screen. they stand aside for an open prompt or
// extend control, which a keypress is already about to answer.
func (m model) taskKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	if m.prompt != nil || m.ext != nil {
		return m, nil, false
	}
	switch msg.String() {
	case "t":
		if _, t, ok := m.taskSource(); ok && t.hasOpen() {
			mm, cmd := m.startTaskConfirm()
			return mm, cmd, true
		}
	case "T":
		if _, t, ok := m.taskSource(); ok {
			mm, cmd := m.openTaskScreen(t)
			return mm, cmd, true
		}
	}
	return m, nil, false
}

// @region tasks:screen -- THE WHOLE FILE

type taskScreen struct {
	path string
	t    *mdTree
	// index into t.items
	cur int
	// the complete-with-subtasks confirm, and the item it was raised against
	prompt *confirm
	at     int
}

func loadTaskScreen(path string) *taskScreen {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	t := parseTree(string(data))
	t.path = path
	ts := &taskScreen{path: path, t: t}
	// land on the item `t` would have acted on, so T and t agree
	if chain := t.chain(); len(chain) > 0 {
		ts.cur = chain[len(chain)-1]
	}
	return ts
}

func (m model) updateTasks(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	ts := m.ts
	if ts == nil {
		m.scr = m.homeScreen()
		return m, nil
	}
	if ts.prompt != nil {
		res, at := ts.prompt.handle(msg), ts.at
		ts.prompt = nil
		if res == confirmYes {
			m.editTask(at, func(t *mdTree, i int) { t.setAll(i, true) })
		}
		return m, nil
	}

	n := len(ts.t.items)
	switch msg.String() {
	case "q":
		return m.quit()
	case "esc":
		m.ts = nil
		m.scr = scrCycler
		return m, m.sourcesCmd()
	case "up", "k":
		ts.cur = max(0, ts.cur-1)
	case "down", "j":
		ts.cur = min(max(0, n-1), ts.cur+1)
	case " ", "enter":
		if n == 0 {
			break
		}
		it := ts.t.items[ts.cur]
		if !it.checked {
			if open := ts.t.openDescendants(ts.cur); open > 0 {
				ts.at = ts.cur
				ts.prompt = newConfirm(confirmCompleteSubs, subtaskPrompt(open))
				break
			}
		}
		want := !it.checked
		m.editTask(ts.cur, func(t *mdTree, i int) { t.set(i, want) })
	}
	return m, nil
}

// writes one edit through the stale guard, then reads the file again so the
// screen shows what is actually on disk
func (m *model) editTask(i int, fn func(*mdTree, int)) {
	ts := m.ts
	if ts == nil || i < 0 || i >= len(ts.t.items) {
		return
	}
	it := ts.t.items[i]
	m.reportWrite(editTaskFile(ts.path, it.line, it.label, fn))
	next := loadTaskScreen(ts.path)
	if next == nil {
		m.flash(flashUnread)
		return
	}
	next.cur = clamp(ts.cur, 0, max(0, len(next.t.items)-1))
	m.ts = next
}
