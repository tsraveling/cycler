package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
)

// a prompt and the held-block warning outrank the tree, and a write error must
// not be able to hide either of them
func TestFlashNeverHidesAPrompt(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 26
	m.flash("boom")

	m = send(m, "s")
	if m.prompt == nil {
		t.Fatal("want the skip prompt")
	}
	out := stripANSI(m.View())
	if !strings.Contains(out, "Skip item? y/n") {
		t.Fatalf("the prompt is hidden behind the flash:\n%s", out)
	}
}

func TestStaleTaskConfirmIsDropped(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)

	m = send(m, "t")
	if m.tp == nil {
		t.Fatal("want a pending confirm")
	}
	// the source it was raised against is no longer the one on screen
	m.tp.srcID = "gone"
	m = send(m, "y")
	if m.tp != nil {
		t.Error("the stale confirm should have been dropped")
	}
	if got := readFile(t, path); got != twoDeep {
		t.Fatalf("a confirm nobody could see wrote to the file: %q", got)
	}
}

func TestStaleTaskConfirmIsDroppedOnPoll(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m = send(m, "t")
	m.tp.srcID = "gone"
	m = runClock(m, int(pollEvery.Seconds())+1)
	if m.tp != nil {
		t.Error("the poll should drop a confirm whose source has gone")
	}
}

func TestWriteIsAtomicAndLeavesNoTemp(t *testing.T) {
	setup(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "todo.md")
	body := "- [ ] p\n  - [ ] E\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := editTaskFile(path, 1, "E", func(tr *mdTree, i int) { tr.set(i, true) }); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, path); got != "- [ ] p\n  - [x] E\n" {
		t.Fatalf("got %q", got)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 {
		names := []string{}
		for _, e := range ents {
			names = append(names, e.Name())
		}
		t.Fatalf("a temp file was left behind: %v", names)
	}
}

func TestWriteFollowsASymlink(t *testing.T) {
	setup(t)
	dir := t.TempDir()
	real := filepath.Join(dir, "real.md")
	link := filepath.Join(dir, "link.md")
	if err := os.WriteFile(real, []byte("- [ ] a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := editTaskFile(link, 0, "a", func(tr *mdTree, i int) { tr.set(i, true) }); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, real); got != "- [x] a\n" {
		t.Fatalf("the target was not written: %q", got)
	}
	fi, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced by a regular file")
	}
}

// an item open under a parent that was checked off is still the task the
// status line names, so the tree has to start there too
func TestChainFallsBackUnderACheckedParent(t *testing.T) {
	setup(t)
	body := "- [x] Parent\n  - [ ] Child\n"

	if got := strings.Join(chainLabels(body), "/"); got != "Child" {
		t.Fatalf("chain: got %q, want Child", got)
	}
	if r := parseMarkdownTodo(body); r.text != "Child" {
		t.Fatalf("status line says %q", r.text)
	}

	m, path := withTaskFile(t, body)
	m.w, m.h = 80, 26
	if _, tree, ok := m.taskSource(); !ok || !tree.hasOpen() {
		t.Fatal("the task keys should be offered")
	}
	if keys := strings.Join(m.cyclerKeys(), " "); !strings.Contains(keys, "t complete") {
		t.Fatalf("t should be offered, got %q", keys)
	}
	m = send(m, "t", "y")
	if got := readFile(t, path); got != "- [x] Parent\n  - [x] Child\n" {
		t.Fatalf("got %q", got)
	}
}

// deep indentation on the narrowest supported panel must not push a row past
// the width renderPanel expects, which would re-wrap and blow the height
func TestRowsStayInsideTheNarrowestPanel(t *testing.T) {
	setup(t)
	body := "- [ ] a\n    - [ ] b\n        - [ ] c\n            - [ ] d\n" +
		"                - [ ] e\n                    - [ ] f\n" +
		"                        - [ ] " + strings.Repeat("long ", 12) + "\n"
	m, _ := withTaskFile(t, body)
	m.w, m.h = minCols, 24
	cw := contentWidth(m.w)

	// narrow enough that the deepest indents have to be clamped
	for _, col := range []int{cw, 20, 14, 10} {
		for _, r := range taskRows(parseTree(body), -1, col, 12) {
			if w := lipgloss.Width(r); w > col {
				t.Fatalf("status row is %d wide, column allows %d: %q", w, col, stripANSI(r))
			}
		}
	}

	m = send(m, "T")
	for _, r := range m.ts.rows(cw, 12) {
		if w := lipgloss.Width(r); w > cw {
			t.Fatalf("task screen row is %d wide, panel allows %d: %q", w, cw, stripANSI(r))
		}
	}

	// and the assembled panels keep the height the terminal gave them
	for _, v := range []string{m.taskScreenView(), send(m, "esc").View()} {
		if n := strings.Count(v, "\n") + 1; n != m.h {
			t.Errorf("panel is %d rows, want %d", n, m.h)
		}
	}
}

// the glyphs lipgloss budgets at one column but a CJK-width terminal draws at
// two. lipgloss.Width cannot see that, so the worst case is measured by hand.
func wideWidth(s string) int {
	n := lipgloss.Width(s)
	for _, g := range []string{boxOpen, boxDone, boxPending, "▶", "…"} {
		n += strings.Count(stripANSI(s), g)
	}
	return n
}

func TestRowsFitAWideGlyphTerminal(t *testing.T) {
	setup(t)
	// unbroken runs, because wrapText splits those at exactly the budget. a
	// label that happens to break early never tests the reserved column.
	body := "- [ ] " + strings.Repeat("x", 120) + "\n" +
		"    - [ ] " + strings.Repeat("y", 120) + "\n" +
		"        - [ ] " + strings.Repeat("z", 120) + "\n"

	for _, col := range []int{60, 40, 26, 20, 14} {
		for _, r := range taskRows(parseTree(body), -1, col, 12) {
			if w := wideWidth(r); w > col {
				t.Errorf("status row needs %d columns of %d on a wide terminal: %q",
					w, col, stripANSI(r))
			}
		}
	}

	m, _ := withTaskFile(t, body)
	for _, cols := range []int{minCols, 50, 90} {
		m.w, m.h = cols, 24
		m = send(m, "T")
		cw := contentWidth(m.w)
		for _, r := range m.ts.rows(cw, 20) {
			if w := wideWidth(r); w > cw {
				t.Errorf("task screen row needs %d columns of %d on a wide terminal: %q",
					w, cw, stripANSI(r))
			}
		}
		m = send(m, "esc")
	}
}

// held and done are states that outlast the few seconds a write error is on
// screen, so neither may swallow it
func TestFlashShowsUnderHeldAndDone(t *testing.T) {
	setup(t)
	for _, c := range []struct {
		name  string
		apply func(*model)
	}{
		{"done", func(m *model) { m.s.Timer = timerDone }},
		{"held", func(m *model) { m.s.Held = "some-block" }},
	} {
		m, _ := withTaskFile(t, twoDeep)
		m.w, m.h = 80, 26
		c.apply(&m)
		m.flash("boom")
		if out := stripANSI(m.View()); !strings.Contains(out, "boom") {
			t.Errorf("%s swallowed the write error:\n%s", c.name, out)
		}
	}
}

// the tree bolds the item `t` writes, so it must never name a different one
// than the status line does
func TestTreeAndStatusLineAgree(t *testing.T) {
	bodies := []string{
		"- [ ] p\n  - [ ] E\n",
		"- [x] A\n  - [ ] A1\n- [ ] B\n",
		"- [x] A\n  - [ ] A1\n",
		"- [x] all\n- [x] done\n",
		"# H\n\nprose\n\n- [x] a\n    - [ ] deep\n- [ ] later\n",
		"```\n- [ ] fenced\n```\n- [ ] real\n",
	}
	for _, body := range bodies {
		want := parseMarkdownTodo(body)
		got := chainLabels(body)
		switch {
		case want.kind == srcEmpty:
			if len(got) != 0 {
				t.Errorf("%q: status line says nothing is open, tree says %q", body, got)
			}
		case len(got) == 0:
			t.Errorf("%q: status line says %q, tree says nothing is open", body, want.text)
		case got[0] != want.text:
			t.Errorf("%q: status line says %q, tree roots on %q", body, want.text, got[0])
		}
	}
}

// a pending confirm has to show the item it asks about, whatever else wants
// the status space
func TestPendingConfirmOutranksTheFlash(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 26
	m.flash("boom")

	m = send(m, "t")
	if m.tp == nil {
		t.Fatal("want a pending confirm")
	}
	out := stripANSI(m.View())
	if !strings.Contains(out, boxPending+" E") {
		t.Fatalf("the pending item is hidden behind the flash:\n%s", out)
	}
	if !strings.Contains(out, "y/t confirm") {
		t.Fatalf("the helpline is missing:\n%s", out)
	}
	if strings.Contains(out, "boom") {
		t.Errorf("the flash should yield to the confirm")
	}
}

// the helpline may only ask for a confirm on the source that actually draws it
func TestConfirmHelplineFollowsTheSource(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 26
	m = send(m, "t")

	// the confirm belongs to another source now
	m.tp.srcID = "some-other-source"
	out := stripANSI(m.View())
	if strings.Contains(out, "y/t confirm") {
		t.Fatalf("the helpline asks for a confirm this screen does not draw:\n%s", out)
	}
	if !strings.Contains(out, boxOpen+" E") {
		t.Fatalf("the tree should render plainly:\n%s", out)
	}
}

// a temp file needs a writable directory; a plain write did not. a file that
// worked before must keep working.
func TestWriteFallsBackInAReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	setup(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "todo.md")
	if err := os.WriteFile(path, []byte("- [ ] a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })

	if _, err := os.CreateTemp(dir, "probe*"); err == nil {
		t.Skip("this filesystem allows temp files in a read-only directory")
	}
	if err := editTaskFile(path, 0, "a", func(tr *mdTree, i int) { tr.set(i, true) }); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got := readFile(t, path); got != "- [x] a\n" {
		t.Fatalf("got %q", got)
	}
}

// a file nested n deep, with the shallow ancestors checked off, so the chain
// roots deep and the constrained forms have to render a deep root
func deepBodyWithCheckedAncestors(checked, open int) string {
	var b strings.Builder
	lvl := 0
	for i := 0; i < checked; i++ {
		b.WriteString(strings.Repeat("  ", lvl) + "- [x] ancestor\n")
		lvl++
	}
	for i := 0; i < open; i++ {
		b.WriteString(strings.Repeat("  ", lvl) + "- [ ] " + strings.Repeat("w", 40) + "\n")
		lvl++
	}
	return b.String()
}

// no shape of file and no column width may produce a row wider than the column,
// because renderPanel re-wraps anything that overflows and blows the height
func TestNoRowEverOverflowsItsColumn(t *testing.T) {
	bodies := []string{
		ladderBody,
		deepBody,
		deepBodyWithCheckedAncestors(8, 8),
		deepBodyWithCheckedAncestors(0, 16),
		deepBodyWithCheckedAncestors(12, 2),
		"- [ ] " + strings.Repeat("x", 200) + "\n",
		"- [x] a\n  - [ ] " + strings.Repeat("y", 200) + "\n",
	}
	for bi, body := range bodies {
		tree := parseTree(body)
		for col := taskMinText; col <= 70; col++ {
			for rows := 1; rows <= 8; rows++ {
				for _, r := range taskRows(tree, -1, col, rows) {
					if w := wideWidth(r); w > col {
						t.Fatalf("body %d, col %d, rows %d: row needs %d columns: %q",
							bi, col, rows, w, stripANSI(r))
					}
				}
			}
		}
	}
}

// the file can move under an open confirm. if the item it names stops being
// the current one, the confirm has to go with it.
func TestConfirmDroppedWhenTheTreeReRoots(t *testing.T) {
	setup(t)
	m, path := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 26

	m = send(m, "t")
	if m.tp == nil {
		t.Fatal("want a pending confirm")
	}
	// something else checks that item off and adds another
	if err := os.WriteFile(path, []byte("- [ ] p\n  - [x] A\n  - [x] E\n  - [ ] F\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m.refreshSources()
	m.dropStaleTaskConfirm()

	if m.tp != nil {
		t.Fatal("the confirm should have been dropped")
	}
	out := stripANSI(m.View())
	if strings.Contains(out, "y/t confirm") {
		t.Fatalf("the helpline still asks for an answer:\n%s", out)
	}
	if strings.Contains(out, boxPending) {
		t.Fatalf("a pending glyph with no confirm behind it:\n%s", out)
	}
}

// a confirm left open overnight must not pin the day to yesterday
func TestRolloverIsNotBlockedByAConfirm(t *testing.T) {
	setClock := setup(t)
	m, _ := withTaskFile(t, twoDeep)

	m = send(m, "t")
	if m.tp == nil {
		t.Fatal("setup: want a pending confirm")
	}
	// the poll reads the tick's own time, so the tick has to carry the new day
	next := testNow.AddDate(0, 0, 1)
	setClock(next)
	m.lastTick = next.Add(-time.Second)
	m.lastPoll = next.Add(-pollEvery - time.Second)
	upd, _ := m.Update(tickMsg(next))
	m = upd.(model)

	if m.s.Date != logicalDate(next) {
		t.Fatalf("the day should have rolled, got %q", m.s.Date)
	}
	if m.tp != nil {
		t.Error("the confirm should not survive the rollover")
	}
}

// a confirm belonging to another source must not take this screen's status
// space, its helpline, or the room its timer art needs
func TestForeignConfirmDoesNotTakeTheCyclerStatus(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 26
	m = send(m, "t")
	m.tp.srcID = "some-other-source"

	// a held block hands the status space to the plain status line, tree or no
	m.s.Held = "a-block"
	if out := stripANSI(m.View()); strings.Contains(out, boxOpen) {
		t.Errorf("the tree held the status space under a foreign confirm:\n%s", out)
	}
	m.s.Held = ""

	// and so does a write error
	m.flash("boom")
	out := stripANSI(m.View())
	if !strings.Contains(out, "boom") {
		t.Errorf("the write error was displaced by a foreign confirm:\n%s", out)
	}
	if strings.Contains(out, "y/t confirm") {
		t.Errorf("the helpline asks about a confirm this screen does not draw:\n%s", out)
	}
}

// a process killed between the create and the rename leaves the temp behind,
// so its name has to be one a syncing notes directory ignores. the rename
// consumes it on every path a test can reach, so the name is asserted directly.
func TestTempFileIsHidden(t *testing.T) {
	got := tempPattern("/Users/someone/notes/DECK.md")
	if !strings.HasPrefix(got, ".") {
		t.Errorf("temp name %q is not hidden", got)
	}
	if !strings.Contains(got, "DECK.md") || !strings.HasSuffix(got, ".tmp*") {
		t.Errorf("temp name %q should still say what it belongs to", got)
	}

	// and a write still leaves nothing behind
	setup(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "DECK.md")
	if err := os.WriteFile(path, []byte("- [ ] a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := editTaskFile(path, 0, "a", func(tr *mdTree, i int) { tr.set(i, true) }); err != nil {
		t.Fatal(err)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 1 || ents[0].Name() != "DECK.md" {
		t.Errorf("the directory should hold only the file: %v", ents)
	}
}

// a rename needs only a writable directory, so a file the user deliberately
// made read-only has to be refused explicitly
func TestWriteRefusesAReadOnlyFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	setup(t)
	body := "- [ ] a\n"
	path := taskFile(t, body)
	if err := os.Chmod(path, 0o444); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(path, 0o644) })

	err := editTaskFile(path, 0, "a", func(tr *mdTree, i int) { tr.set(i, true) })
	if err == nil {
		t.Fatal("a read-only file should not be overwritten")
	}
	if got := readFile(t, path); got != body {
		t.Fatalf("the file was modified anyway: %q", got)
	}

	// and the user sees why
	m, _ := withTaskFile(t, body)
	m.w, m.h = 80, 26
	m.reportWrite(err)
	if out := stripANSI(m.View()); !strings.Contains(out, flashWrite) {
		t.Errorf("no write error on screen:\n%s", out)
	}
}

// the helpline and the status space must never show two different prompts.
// nothing can set both today, but the views no longer rely on that.
func TestPromptOutranksAPendingConfirmInBothPlaces(t *testing.T) {
	setup(t)
	m, _ := withTaskFile(t, twoDeep)
	m.w, m.h = 80, 26

	m = send(m, "t")
	if m.tp == nil {
		t.Fatal("setup: want a pending confirm")
	}
	// force the state the views must survive
	m.prompt = newConfirm(confirmSkip, "Skip item?")

	out := stripANSI(m.View())
	if !strings.Contains(out, "Skip item? y/n") {
		t.Fatalf("the prompt is not on screen:\n%s", out)
	}
	if strings.Contains(out, "y/t confirm") {
		t.Fatalf("the helpline labels the other prompt:\n%s", out)
	}
}
